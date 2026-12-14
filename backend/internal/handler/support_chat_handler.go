package handler

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	ratelimit "github.com/Wei-Shaw/sub2api/internal/middleware"
	ippkg "github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

type supportLimiter interface {
	Allow(context.Context, string, int, time.Duration) (ratelimit.AllowResult, error)
}
type SupportHandler struct {
	store     *service.SupportService
	limiter   supportLimiter
	uploads   chan struct{}
	downloads chan struct{}
}

func NewSupportHandler(store *service.SupportService, rdb *redis.Client) *SupportHandler {
	return &SupportHandler{store: store, limiter: ratelimit.NewRateLimiter(rdb), uploads: make(chan struct{}, 2), downloads: make(chan struct{}, 4)}
}
func supportUser(c *gin.Context, admin bool) (owner, sender int64, ok bool) {
	s, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || s.UserID <= 0 {
		response.Unauthorized(c, "请先登录")
		return 0, 0, false
	}
	sender = s.UserID
	owner = sender
	if admin {
		var err error
		owner, err = strconv.ParseInt(c.Param("user"), 10, 64)
		if err != nil || owner <= 0 {
			response.NotFound(c, "客服会话不存在")
			return 0, 0, false
		}
	}
	return owner, sender, true
}
func supportCursor(c *gin.Context, key string) (int64, bool) {
	raw := c.Query(key)
	if raw == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		response.BadRequest(c, "无效的消息游标")
		return 0, false
	}
	return n, true
}
func (h *SupportHandler) Messages(admin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		owner, _, ok := supportUser(c, admin)
		if !ok {
			return
		}
		before, ok := supportCursor(c, "before")
		if !ok {
			return
		}
		after, ok := supportCursor(c, "after")
		if !ok {
			return
		}
		if before > 0 && after > 0 {
			response.BadRequest(c, "不能同时指定前后游标")
			return
		}
		p, err := h.store.Messages(c.Request.Context(), owner, before, after, admin)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		response.Success(c, p)
	}
}
func (h *SupportHandler) Inbox(c *gin.Context) {
	if _, _, ok := supportUser(c, false); !ok {
		return
	}
	offset, ok := supportCursor(c, "offset")
	if !ok {
		return
	}
	if offset > 1000000 {
		response.BadRequest(c, "页码超出范围")
		return
	}
	p, err := h.store.Inbox(c.Request.Context(), int(offset))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, p)
}

func (h *SupportHandler) Presence(c *gin.Context) {
	owner, _, ok := supportUser(c, true)
	if !ok {
		return
	}
	online, err := h.store.CustomerOnline(c.Request.Context(), owner)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	response.Success(c, gin.H{"online": online})
}

func (h *SupportHandler) Unread(admin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		owner, _, ok := supportUser(c, false)
		if !ok {
			return
		}
		n, err := h.store.Unread(c.Request.Context(), owner, admin)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		if !admin && c.Query("heartbeat") == "1" {
			h.store.TouchPresence(c.Request.Context(), owner)
		}
		c.Header("Cache-Control", "private, no-store")
		response.Success(c, n)
	}
}
func (h *SupportHandler) Read(admin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		owner, _, ok := supportUser(c, admin)
		if !ok {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
		var req struct {
			Through int64 `json:"through"`
		}
		if c.ShouldBindJSON(&req) != nil || req.Through <= 0 {
			response.BadRequest(c, "无效的已读消息编号")
			return
		}
		if err := h.store.MarkRead(c.Request.Context(), owner, req.Through, admin); err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, gin.H{"read": true})
	}
}
func (h *SupportHandler) allow(c *gin.Context, key string, limit int, window time.Duration) bool {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	r, err := h.limiter.Allow(ctx, "support:"+key, limit, window)
	// Writes fail closed when Redis is unavailable, including for administrators.
	if err != nil {
		response.Error(c, 503, "客服暂时不可用，请稍后重试")
		return false
	}
	if !r.Allowed {
		c.Header("Retry-After", strconv.Itoa(max(1, int(r.RetryAfter.Seconds()))))
		response.Error(c, 429, "发送过于频繁，请稍后再试")
		return false
	}
	return true
}
func (h *SupportHandler) allowSend(c *gin.Context, sender int64, admin, imageUpload bool) bool {
	minute, day := 20, 300
	if admin {
		minute, day = 120, 3000
	}
	user := strconv.FormatInt(sender, 10)
	if !h.allow(c, "send:"+user, minute, time.Minute) || !h.allow(c, "daily:"+user, day, 24*time.Hour) || !h.allow(c, "send:global", 600, time.Minute) {
		return false
	}
	if !imageUpload {
		return true
	}
	minute, day = 3, 20
	if admin {
		minute, day = 10, 200
	}
	ip := ippkg.GetSecurityClientIP(c, false)
	if ip == "" {
		ip = c.ClientIP()
	}
	if addr, err := netip.ParseAddr(ip); err == nil && addr.Is6() {
		prefix, _ := addr.Prefix(64)
		ip = prefix.String()
	}
	ipKey := fmt.Sprintf("%x", sha256.Sum256([]byte(ip)))
	return h.allow(c, "image:"+user, minute, time.Minute) && h.allow(c, "image:daily:"+user, day, 24*time.Hour) && h.allow(c, "image:ip:"+ipKey, 30, time.Minute) && h.allow(c, "image:global", 60, time.Minute) && h.allow(c, "image:global:daily", 1000, 24*time.Hour)
}

type supportSendRequest struct {
	RequestID string `json:"request_id"`
	Text      string `json:"text"`
}

// Streaming multipart parsing never invokes ParseMultipartForm or spools files
// into the system temp directory. The cap applies even without Content-Length.
func parseSupportUpload(c *gin.Context) (supportSendRequest, *service.SupportImage, error) {
	var req supportSendRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, service.SupportMaxImageBytes+32768)
	reader, err := c.Request.MultipartReader()
	if err != nil {
		return req, nil, service.ErrSupportInvalid
	}
	seen := map[string]bool{}
	var data []byte
	for parts := 0; ; parts++ {
		part, e := reader.NextPart()
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			return req, nil, service.ErrSupportInvalid
		}
		name := part.FormName()
		if parts >= 3 || seen[name] {
			return req, nil, service.ErrSupportInvalid
		}
		seen[name] = true
		limit := int64(16384)
		if name == "image" {
			limit = service.SupportMaxImageBytes
		} else if name == "request_id" {
			limit = 64
		} else if name != "text" {
			return req, nil, service.ErrSupportInvalid
		}
		value, e := io.ReadAll(io.LimitReader(part, limit+1))
		if e != nil || int64(len(value)) > limit {
			return req, nil, service.ErrSupportInvalid
		}
		part.Close()
		switch name {
		case "request_id":
			req.RequestID = string(value)
		case "text":
			req.Text = string(value)
		case "image":
			data = value
		}
	}
	img, err := service.ParseSupportImage(data)
	return req, img, err
}
func (h *SupportHandler) Send(admin, imageUpload bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		owner, sender, ok := supportUser(c, admin)
		if !ok {
			return
		}
		if !h.allowSend(c, sender, admin, imageUpload) {
			return
		}
		var req supportSendRequest
		var img *service.SupportImage
		var err error
		if imageUpload {
			select {
			case h.uploads <- struct{}{}:
				defer func() { <-h.uploads }()
			default:
				c.Header("Retry-After", "5")
				response.Error(c, 429, "图片正在处理，请稍后重试")
				return
			}
			// Bound slow uploads where supported by the HTTP server.
			controller := http.NewResponseController(c.Writer)
			_ = controller.SetReadDeadline(time.Now().Add(20 * time.Second))
			defer controller.SetReadDeadline(time.Time{})
			req, img, err = parseSupportUpload(c)
		} else {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32768)
			err = c.ShouldBindJSON(&req)
		}
		if err != nil {
			response.ErrorFrom(c, service.ErrSupportInvalid)
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
		defer cancel()
		m, err := h.store.Send(ctx, owner, sender, admin, req.RequestID, req.Text, img)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		// Send validates the authenticated sender on retries as well as new messages.
		if admin && m.FromAdmin {
			m.AdminSender = &service.SupportAdminSender{ID: sender, Email: c.GetString(middleware.ContextKeyAuthEmail)}
		}
		c.Header("Cache-Control", "private, no-store")
		response.Success(c, m)
	}
}
func (h *SupportHandler) Image(admin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		owner, _, ok := supportUser(c, false)
		if !ok {
			return
		}
		if !h.allow(c, "download:"+strconv.FormatInt(owner, 10), 120, time.Minute) {
			return
		}
		select {
		case h.downloads <- struct{}{}:
			defer func() { <-h.downloads }()
		default:
			response.Error(c, 429, "图片正在加载，请稍后重试")
			return
		}
		data, mime, err := h.store.Image(c.Request.Context(), owner, admin, c.Param("id"))
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
		c.Data(http.StatusOK, mime, data)
	}
}

package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type DrawingHandler struct {
	store    *service.DrawingService
	keys     *service.APIKeyService
	resolver *service.CompositeRouteResolver
	gateway  http.Handler
	slots    chan struct{}
	settings *service.SettingService
}

func NewDrawingHandler(store *service.DrawingService, keys *service.APIKeyService, resolver *service.CompositeRouteResolver, settings *service.SettingService) *DrawingHandler {
	return &DrawingHandler{store: store, keys: keys, resolver: resolver, slots: make(chan struct{}, 4), settings: settings}
}
func (h *DrawingHandler) RequireEnabled(c *gin.Context) {
	enabled, err := h.store.Enabled(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		c.Abort()
		return
	}
	if !enabled {
		response.ErrorFrom(c, service.ErrDrawingDisabled)
		c.Abort()
		return
	}
	c.Next()
}
func (h *DrawingHandler) SetGateway(gateway http.Handler) { h.gateway = gateway }
func drawingUser(c *gin.Context) (int64, bool) {
	s, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
	}
	return s.UserID, ok
}
func drawingID(c *gin.Context) (string, bool) {
	id := c.Param("id")
	if _, err := uuid.Parse(id); err != nil {
		response.NotFound(c, "记录不存在")
		return "", false
	}
	return id, true
}
func drawingOffset(c *gin.Context) int {
	n, _ := strconv.Atoi(c.Query("offset"))
	return max(0, min(n, 1000000))
}
func (h *DrawingHandler) Conversations(c *gin.Context) {
	user, ok := drawingUser(c)
	if !ok {
		return
	}
	if c.Request.Method == http.MethodPost {
		v, err := h.store.CreateConversation(c.Request.Context(), user)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Created(c, v)
		return
	}
	v, err := h.store.Conversations(c.Request.Context(), user, drawingOffset(c))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, v)
}
func (h *DrawingHandler) DeleteConversation(c *gin.Context) {
	user, ok := drawingUser(c)
	if !ok {
		return
	}
	id, ok := drawingID(c)
	if !ok {
		return
	}
	if err := h.store.DeleteConversation(c.Request.Context(), user, id); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"deleted": true})
}
func (h *DrawingHandler) Messages(c *gin.Context) {
	user, ok := drawingUser(c)
	if !ok {
		return
	}
	id, ok := drawingID(c)
	if !ok {
		return
	}
	before, _ := strconv.ParseInt(c.Query("before"), 10, 64)
	v, err := h.store.Messages(c.Request.Context(), user, id, before)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, v)
}
func (h *DrawingHandler) Usage(c *gin.Context) {
	user, ok := drawingUser(c)
	if !ok {
		return
	}
	v, err := h.store.Usage(c.Request.Context(), user)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, v)
}
func (h *DrawingHandler) Gallery(c *gin.Context) {
	user, ok := drawingUser(c)
	if !ok {
		return
	}
	v, err := h.store.Gallery(c.Request.Context(), user, c.Query("kind"), drawingOffset(c))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, v)
}
func (h *DrawingHandler) DeleteAssets(c *gin.Context) {
	user, ok := drawingUser(c)
	if !ok {
		return
	}
	var req struct {
		IDs []string `json:"ids"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16384)
	if c.ShouldBindJSON(&req) != nil {
		response.BadRequest(c, "请选择图片")
		return
	}
	if err := h.store.DeleteAssets(c.Request.Context(), user, req.IDs); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"deleted": len(req.IDs)})
}
func (h *DrawingHandler) Asset(c *gin.Context) {
	user, ok := drawingUser(c)
	if !ok {
		return
	}
	id, ok := drawingID(c)
	if !ok {
		return
	}
	if c.Query("variant") == "thumbnail" {
		data, err := h.store.Thumbnail(c.Request.Context(), user, id)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(http.StatusOK, "image/jpeg", data)
		return
	}
	path, mime, err := h.store.Asset(c.Request.Context(), user, id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("Content-Type", mime)
	c.Header("X-Content-Type-Options", "nosniff")
	c.File(path)
}
func (h *DrawingHandler) Settings(c *gin.Context) {
	if c.Request.Method == http.MethodPut {
		var req struct {
			Quota   int64 `json:"storage_mb"`
			Enabled *bool `json:"enabled"`
		}
		if c.ShouldBindJSON(&req) != nil || req.Quota < 1 || req.Quota > 102400 {
			response.BadRequest(c, "容量必须为 1–102400 MB")
			return
		}
		if err := h.settings.SetDrawingSettings(c.Request.Context(), req.Quota, req.Enabled); err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, req)
		return
	}
	quota, err := h.store.QuotaMB(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	enabled, err := h.store.Enabled(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"storage_mb": quota, "enabled": enabled})
}
func (h *DrawingHandler) key(c *gin.Context, user, id int64) (*service.APIKey, error) {
	key, err := h.keys.GetByID(c.Request.Context(), id)
	if err != nil {
		return nil, err
	}
	if key.UserID != user {
		return nil, service.ErrDrawingNotFound
	}
	if !key.IsActive() || key.IsExpired() || key.IsQuotaExhausted() {
		return nil, fmt.Errorf("所选密钥已停用、过期或额度不足")
	}
	if key.Group == nil || !service.GroupAllowsImageGeneration(key.Group) {
		return nil, fmt.Errorf("所选密钥未开启生图权限")
	}
	switch key.Group.Platform {
	case service.PlatformOpenAI, service.PlatformGrok, service.PlatformGemini, service.PlatformComposite:
	default:
		return nil, fmt.Errorf("所选密钥的通道暂不支持绘图")
	}
	return key, nil
}

type drawingModel struct {
	ID            string   `json:"id"`
	Protocol      string   `json:"protocol"`
	Ratios        []string `json:"ratios"`
	Resolutions   []string `json:"resolutions"`
	Quality       bool     `json:"quality"`
	LegacySize    bool     `json:"legacy_size"`
	OutputFormats []string `json:"output_formats"`
	Backgrounds   []string `json:"backgrounds"`
}

func drawingCapabilities(id, platform, target string) (drawingModel, bool) {
	lower := strings.ToLower(target)
	known := service.IsGPTImageGenerationModel(lower) || (strings.HasPrefix(lower, "gemini-") && (strings.HasSuffix(lower, "-image") || strings.Contains(lower, "-image-"))) || lower == "grok-imagine" || lower == "grok-imagine-edit" || strings.HasPrefix(lower, "grok-imagine-image")
	if !known {
		return drawingModel{}, false
	}
	m := drawingModel{ID: id, Protocol: drawingProtocol(platform, target), Ratios: []string{"1:1", "3:2", "2:3", "7:4", "4:7", "auto", "custom"}, Resolutions: []string{"1K", "2K", "4K"}, Quality: true}
	m.OutputFormats = []string{}
	m.Backgrounds = []string{}
	if m.Protocol == "images" && service.IsGPTImageGenerationModel(lower) {
		m.OutputFormats = []string{"png", "jpeg", "webp"}
		m.Backgrounds = []string{"auto", "opaque", "transparent"}
	}
	if m.Protocol != "images" {
		m.Quality = false
		m.Ratios = []string{"1:1", "3:2", "2:3", "auto"}
	}
	if m.Protocol == "grok" {
		m.Resolutions = []string{"1K", "2K"}
	}
	if strings.HasPrefix(lower, "gpt-image-1") {
		m.LegacySize = true
		m.Resolutions = []string{"1K"}
		m.Ratios = []string{"1:1", "3:2", "2:3", "auto"}
	}
	if strings.HasPrefix(lower, "gemini-2.5-") {
		m.Resolutions = []string{"1K"}
	}
	return m, true
}

func drawingProtocol(platform, model string) string {
	lower := strings.ToLower(model)
	if platform == service.PlatformGemini {
		return "gemini"
	}
	if platform == service.PlatformGrok {
		return "grok"
	}
	if platform == service.PlatformComposite && strings.Contains(lower, "gemini") {
		return "gemini"
	}
	return "images"
}
func (h *DrawingHandler) models(ctx context.Context, key *service.APIKey, source *http.Request) ([]drawingModel, error) {
	raw, err := h.call(ctx, key, source, http.MethodGet, "/v1/models", "", nil, 2<<20)
	if err != nil {
		return nil, err
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err = json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	out := []drawingModel{}
	seen := map[string]bool{}
	for _, m := range body.Data {
		if seen[m.ID] {
			continue
		}
		platform, target := key.Group.Platform, m.ID
		if platform == service.PlatformComposite && h.resolver != nil {
			decision, e := h.resolver.Resolve(ctx, key.Group.ID, m.ID, service.CompositeRouteEndpointImages)
			if e != nil {
				return nil, e
			}
			if decision.Matched {
				platform, target = decision.TargetPlatform, decision.UpstreamModel
			}
		}
		candidate, known := drawingCapabilities(m.ID, platform, target)
		if !known {
			continue
		}
		seen[m.ID] = true
		out = append(out, candidate)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}
func (h *DrawingHandler) Models(c *gin.Context) {
	user, ok := drawingUser(c)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(c.Query("api_key_id"), 10, 64)
	key, err := h.key(c, user, id)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	v, err := h.models(c.Request.Context(), key, c.Request)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, v)
}
func (h *DrawingHandler) Submit(c *gin.Context) {
	user, ok := drawingUser(c)
	if !ok {
		return
	}
	if err := h.store.CheckDrawingDisk(c.Request.Context()); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 42<<20)
	if err := c.Request.ParseMultipartForm(1 << 20); err != nil {
		response.BadRequest(c, "上传内容无效或超过 40 MB")
		return
	}
	defer c.Request.MultipartForm.RemoveAll()
	var req service.DrawingRequest
	if err := json.Unmarshal([]byte(c.PostForm("request")), &req); err != nil {
		response.BadRequest(c, "无效的绘图请求")
		return
	}
	if err := req.Validate(); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	key, err := h.key(c, user, req.APIKeyID)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	models, err := h.models(c.Request.Context(), key, c.Request)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	var model drawingModel
	for _, m := range models {
		if req.Options.Model == "auto" || m.ID == req.Options.Model {
			if req.Options.Model == "auto" && validateDrawingModel(m, req) != nil {
				continue
			}
			model = m
			break
		}
	}
	if model.ID == "" {
		response.BadRequest(c, "所选密钥没有可用的生图模型")
		return
	}
	// Capability checks happen before admission, billing, or upload persistence.
	if err = validateDrawingModel(model, req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	files := c.Request.MultipartForm.File["images"]
	if len(files) > 4 || (req.Mode == "edit" && len(files) == 0) || (req.Mode == "generate" && len(files) > 0) {
		response.BadRequest(c, "图像编辑需要上传 1–4 张本地图片")
		return
	}
	refs := []service.DrawingImage{}
	for _, file := range files {
		f, e := file.Open()
		if e != nil {
			response.BadRequest(c, "读取上传图片失败")
			return
		}
		data, e := io.ReadAll(io.LimitReader(f, service.DrawingMaxUploadBytes+1))
		f.Close()
		if e != nil {
			response.BadRequest(c, "读取上传图片失败")
			return
		}
		img, e := service.ParseDrawingImage(data, service.DrawingMaxUploadBytes)
		if e != nil {
			response.BadRequest(c, e.Error())
			return
		}
		refs = append(refs, img)
	}
	history, err := h.store.Messages(c.Request.Context(), user, req.ConversationID, 0)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	select {
	case h.slots <- struct{}{}:
	default:
		response.Error(c, 429, "绘图任务繁忙，请稍后重试")
		return
	}
	created, err := h.store.Reserve(c.Request.Context(), user, req, model.ID, refs)
	if err != nil {
		<-h.slots
		response.ErrorFrom(c, err)
		return
	}
	if !created {
		<-h.slots
		response.Accepted(c, gin.H{"id": req.ID})
		return
	}
	source := c.Request.Clone(context.Background())
	source.Body = nil
	source.MultipartForm = nil
	prompt := drawingPrompt(history, req.Prompt)
	go h.run(user, req, model, key, source, prompt, refs)
	response.Accepted(c, gin.H{"id": req.ID})
}
func validateDrawingModel(m drawingModel, r service.DrawingRequest) error {
	if !slices.Contains(m.Ratios, r.Options.Ratio) {
		return fmt.Errorf("所选模型不支持此比例，请选择可用比例")
	}
	if !slices.Contains(m.Resolutions, r.Options.Resolution) {
		return fmt.Errorf("所选模型不支持此分辨率，请选择可用分辨率")
	}
	if !m.Quality && r.Options.Quality != "auto" {
		return fmt.Errorf("所选模型不支持独立质量参数，请将质量设为 Auto")
	}
	if r.Options.OutputFormat != "" && !slices.Contains(m.OutputFormats, r.Options.OutputFormat) {
		return fmt.Errorf("所选模型不支持此输出格式，请使用默认格式")
	}
	if r.Options.Background != "" && !slices.Contains(m.Backgrounds, r.Options.Background) {
		return fmt.Errorf("所选模型不支持此背景设置，请使用默认背景")
	}
	return nil
}
func drawingPrompt(history []service.DrawingMessage, current string) string {
	prompts := []string{}
	budget := 0
	for i := len(history) - 1; i >= 0 && len(prompts) < 10; i-- {
		m := history[i]
		if m.Status != "completed" {
			continue
		}
		if budget+len(m.Request.Prompt) > 24000 {
			break
		}
		prompts = append(prompts, m.Request.Prompt)
		budget += len(m.Request.Prompt)
	}
	if len(prompts) == 0 {
		return current
	}
	var b strings.Builder
	b.WriteString("Previous requests in this image conversation (context only):\n")
	for i := len(prompts) - 1; i >= 0; i-- {
		b.WriteString(prompts[i])
		b.WriteString("\n\n")
	}
	b.WriteString("Create the image for the latest request:\n")
	b.WriteString(current)
	return b.String()
}
func (h *DrawingHandler) run(user int64, r service.DrawingRequest, m drawingModel, key *service.APIKey, source *http.Request, prompt string, refs []service.DrawingImage) {
	defer func() { <-h.slots }()
	ctx, cancel := context.WithTimeout(h.store.ExecutionContext(), 30*time.Minute)
	defer cancel()
	fail := func(message string) {
		cleanup, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = h.store.Fail(cleanup, user, r.ID, message)
	}
	defer func() {
		if recover() != nil {
			fail("生成过程中发生错误，请重试")
		}
	}()
	rounds := 1
	if m.Protocol == "gemini" {
		rounds = r.Options.Count
	}
	images := []service.DrawingImage{}
	finish := func(message string) {
		if len(images) > 0 {
			saveCtx, done := context.WithTimeout(context.Background(), 30*time.Second)
			defer done()
			if err := h.store.Complete(saveCtx, user, r, m.ID, images); err == nil {
				return
			}
		}
		fail(message)
	}
	for i := 0; i < rounds && len(images) < r.Options.Count; i++ {
		path, mime, body, err := drawingPayload(r, m, prompt, refs)
		if err != nil {
			finish(err.Error())
			return
		}
		raw, err := h.call(ctx, key, source, http.MethodPost, path, mime, body, 112<<20)
		if err != nil {
			finish(err.Error())
			return
		}
		result, err := service.DecodeDrawingResults(ctx, raw, r.Options.Count-len(images))
		images = append(images, result...)
		if err != nil {
			finish(err.Error())
			return
		}
	}
	if err := h.store.Complete(ctx, user, r, m.ID, images); err != nil {
		fail("图片保存失败：" + err.Error())
	}
}
func drawingPayload(r service.DrawingRequest, m drawingModel, prompt string, refs []service.DrawingImage) (string, string, []byte, error) {
	o := r.Options
	w, height := o.Dimensions()
	if m.LegacySize {
		switch o.Ratio {
		case "3:2":
			w, height = 1536, 1024
		case "2:3":
			w, height = 1024, 1536
		default:
			w, height = 1024, 1024
		}
	}
	ratio := o.Ratio
	if ratio == "custom" {
		ratio = fmt.Sprintf("%d:%d", o.CustomWidth, o.CustomHeight)
	}
	if ratio == "auto" {
		ratio = "1:1"
		if len(refs) > 0 {
			w0, h0 := refs[0].Width, refs[0].Height
			if m.LegacySize {
				switch {
				case w0 > h0:
					w, height = 1536, 1024
				case w0 < h0:
					w, height = 1024, 1536
				}
			} else {
				scale := float64(max(w, height)) / float64(max(w0, h0))
				w = max(16, int(mathRound16(float64(w0)*scale)))
				height = max(16, int(mathRound16(float64(h0)*scale)))
			}
		}
	}
	if m.Protocol == "gemini" {
		parts := []any{map[string]any{"text": prompt}}
		for _, ref := range refs {
			parts = append(parts, map[string]any{"inlineData": map[string]any{"mimeType": ref.ContentType, "data": base64.StdEncoding.EncodeToString(ref.Data)}})
		}
		imageConfig := map[string]any{"imageSize": o.Resolution}
		if o.Ratio != "auto" {
			imageConfig["aspectRatio"] = ratio
		}
		body, err := json.Marshal(map[string]any{"contents": []any{map[string]any{"role": "user", "parts": parts}}, "generationConfig": map[string]any{"responseModalities": []string{"TEXT", "IMAGE"}, "imageConfig": imageConfig}})
		return "/v1beta/models/" + url.PathEscape(m.ID) + ":generateContent", "application/json", body, err
	}
	path := "/v1/images/generations"
	if r.Mode == "edit" {
		path = "/v1/images/edits"
	}
	// GPT Image returns base64 by default and does not accept response_format.
	// Keep this aligned with the existing API-key account image test request.
	fields := map[string]any{"model": m.ID, "prompt": prompt, "n": o.Count, "size": fmt.Sprintf("%dx%d", w, height), "quality": o.Quality}
	if o.OutputFormat != "" && slices.Contains(m.OutputFormats, o.OutputFormat) {
		fields["output_format"] = o.OutputFormat
	}
	if o.Background != "" && slices.Contains(m.Backgrounds, o.Background) {
		fields["background"] = o.Background
	}
	if o.Ratio == "auto" && len(refs) == 0 {
		fields["size"] = fmt.Sprintf("%dx%d", w, height)
	}
	if m.Protocol == "grok" {
		delete(fields, "quality")
		fields["response_format"] = "b64_json"
		fields["resolution"] = strings.ToLower(o.Resolution)
		if o.Ratio != "auto" {
			fields["aspect_ratio"] = ratio
		}
		if len(refs) > 0 {
			imgs := []any{}
			for _, ref := range refs {
				imgs = append(imgs, map[string]any{"url": "data:" + ref.ContentType + ";base64," + base64.StdEncoding.EncodeToString(ref.Data), "type": "image_url"})
			}
			if len(imgs) == 1 {
				fields["image"] = imgs[0]
			} else {
				fields["images"] = imgs
			}
		}
	}
	if r.Mode != "edit" || m.Protocol == "grok" {
		body, err := json.Marshal(fields)
		return path, "application/json", body, err
	}
	var b bytes.Buffer
	writer := multipart.NewWriter(&b)
	for k, v := range fields {
		if err := writer.WriteField(k, fmt.Sprint(v)); err != nil {
			return "", "", nil, err
		}
	}
	for i, ref := range refs {
		header := make(textproto.MIMEHeader)
		header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="image[]"; filename="reference-%d"`, i))
		header.Set("Content-Type", ref.ContentType)
		part, err := writer.CreatePart(header)
		if err != nil {
			return "", "", nil, err
		}
		if _, err = part.Write(ref.Data); err != nil {
			return "", "", nil, err
		}
	}
	err := writer.Close()
	return path, writer.FormDataContentType(), b.Bytes(), err
}
func mathRound16(n float64) int { return int(n/16+0.5) * 16 }

// Requests re-enter the actual gateway router, retaining the original client IP.
// This preserves API-key IP restrictions, model allowlists, rate limits and billing.
// The destination is a fixed internal route, never a user-provided URL.
func (h *DrawingHandler) call(ctx context.Context, key *service.APIKey, source *http.Request, method, path, mime string, body []byte, limit int64) ([]byte, error) {
	if h.gateway == nil {
		return nil, errors.New("绘图服务尚未就绪")
	}
	req, err := http.NewRequestWithContext(ctx, method, path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.RemoteAddr = source.RemoteAddr
	req.Host = source.Host
	for _, name := range []string{"X-Forwarded-For", "X-Real-IP", "CF-Connecting-IP", "Accept-Language"} {
		if v := source.Header.Get(name); v != "" {
			req.Header.Set(name, v)
		}
	}
	req.Header.Set("Authorization", "Bearer "+key.Key)
	req.Header.Set("Content-Type", mime)
	recorder := &drawingResponse{header: make(http.Header), limit: limit, status: 200}
	h.gateway.ServeHTTP(recorder, req)
	if recorder.overflow {
		return nil, errors.New("上游图片响应超过大小限制")
	}
	if recorder.status >= 400 {
		var payload struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(recorder.body.Bytes(), &payload)
		message := payload.Error.Message
		if message == "" {
			message = payload.Message
		}
		if message == "" {
			message = fmt.Sprintf("生图接口返回错误（%d）", recorder.status)
		}
		return nil, errors.New(message)
	}
	return recorder.body.Bytes(), nil
}

type drawingResponse struct {
	header            http.Header
	body              bytes.Buffer
	limit             int64
	status            int
	written, overflow bool
}

func (w *drawingResponse) Header() http.Header { return w.header }
func (w *drawingResponse) WriteHeader(status int) {
	if !w.written {
		w.status = status
		w.written = true
	}
}
func (w *drawingResponse) Write(p []byte) (int, error) {
	w.written = true
	if int64(w.body.Len()+len(p)) > w.limit {
		w.overflow = true
		return 0, errors.New("drawing response too large")
	}
	return w.body.Write(p)
}
func (w *drawingResponse) Flush() {}

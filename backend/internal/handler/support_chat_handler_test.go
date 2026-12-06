package handler

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	ratelimit "github.com/Wei-Shaw/sub2api/internal/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type supportLimitStub struct {
	allow bool
	err   error
}

func (s supportLimitStub) Allow(context.Context, string, int, time.Duration) (ratelimit.AllowResult, error) {
	return ratelimit.AllowResult{Allowed: s.allow, RetryAfter: time.Minute}, s.err
}

type supportUnreadableBody struct{ t *testing.T }

func (b supportUnreadableBody) Read([]byte) (int, error) {
	b.t.Fatal("rejected request body was read")
	return 0, io.EOF
}
func (b supportUnreadableBody) Close() error { return nil }
func supportTestRouter(h *SupportHandler, authenticated, imageUpload bool) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	if authenticated {
		r.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7}) })
	}
	r.POST("/send", h.Send(false, imageUpload))
	return r
}
func TestSupportSendRejectsBeforeReadingBody(t *testing.T) {
	for _, tc := range []struct {
		name        string
		auth, allow bool
		err         error
		status      int
	}{{"unauthenticated", false, true, nil, 401}, {"rate limited", true, false, nil, 429}, {"redis failure", true, false, errors.New("offline"), 503}} {
		t.Run(tc.name, func(t *testing.T) {
			h := &SupportHandler{limiter: supportLimitStub{tc.allow, tc.err}}
			r := supportTestRouter(h, tc.auth, true)
			w := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/send", supportUnreadableBody{t})
			r.ServeHTTP(w, req)
			require.Equal(t, tc.status, w.Code)
		})
	}
}
func TestSupportUploadConcurrencyRejectsBeforeReadingBody(t *testing.T) {
	h := &SupportHandler{limiter: supportLimitStub{allow: true}, uploads: make(chan struct{}, 1)}
	h.uploads <- struct{}{}
	w := httptest.NewRecorder()
	supportTestRouter(h, true, true).ServeHTTP(w, httptest.NewRequest("POST", "/send", supportUnreadableBody{t}))
	require.Equal(t, 429, w.Code)
}
func supportMultipart(t *testing.T, data []byte, extraFile bool) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	require.NoError(t, w.WriteField("request_id", "00000000-0000-0000-0000-000000000001"))
	f, e := w.CreateFormFile("image", "pretend.jpg")
	require.NoError(t, e)
	_, e = f.Write(data)
	require.NoError(t, e)
	if extraFile {
		f, e = w.CreateFormFile("image", "second.png")
		require.NoError(t, e)
		_, e = f.Write(data)
		require.NoError(t, e)
	}
	require.NoError(t, w.Close())
	return body.Bytes(), w.FormDataContentType()
}
func TestSupportMultipartRejectsOversizeFakeImagesAndMultipleFiles(t *testing.T) {
	var pngData bytes.Buffer
	require.NoError(t, png.Encode(&pngData, image.NewNRGBA(image.Rect(0, 0, 2, 2))))
	for _, tc := range []struct {
		name  string
		data  []byte
		extra bool
	}{{"oversize", make([]byte, service.SupportMaxImageBytes+1), false}, {"fake image", []byte("<svg/>"), false}, {"multiple files", pngData.Bytes(), true}} {
		t.Run(tc.name, func(t *testing.T) {
			body, contentType := supportMultipart(t, tc.data, tc.extra)
			h := &SupportHandler{limiter: supportLimitStub{allow: true}, uploads: make(chan struct{}, 2)}
			req := httptest.NewRequest("POST", "/send", bytes.NewReader(body))
			req.ContentLength = -1
			req.Header.Set("Content-Type", contentType)
			w := httptest.NewRecorder()
			supportTestRouter(h, true, true).ServeHTTP(w, req)
			require.Equal(t, 400, w.Code)
			require.Empty(t, h.uploads)
		})
	}
}
func TestSupportUploadRedisRateLimitSharedAcrossInstances(t *testing.T) {
	rdb := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: rdb.Addr()})
	defer client.Close()
	h1, h2 := NewSupportHandler(nil, client), NewSupportHandler(nil, client)
	for i := 0; i < 4; i++ {
		h := h1
		if i%2 == 1 {
			h = h2
		}
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/send", bytes.NewBufferString("invalid multipart"))
		supportTestRouter(h, true, true).ServeHTTP(w, req)
		if i < 3 {
			require.Equal(t, 400, w.Code)
		} else {
			require.Equal(t, 429, w.Code)
		}
	}
	rdb.FastForward(time.Minute)
	w := httptest.NewRecorder()
	supportTestRouter(h1, true, true).ServeHTTP(w, httptest.NewRequest("POST", "/send", bytes.NewBufferString("invalid multipart")))
	require.Equal(t, 400, w.Code)
}

func TestSupportMultipartAcceptsActualImageAndDoesNotSpool(t *testing.T) {
	var imageData bytes.Buffer
	require.NoError(t, png.Encode(&imageData, image.NewNRGBA(image.Rect(0, 0, 2, 2))))
	body, contentType := supportMultipart(t, imageData.Bytes(), false)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/send", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", contentType)
	req, img, err := parseSupportUpload(c)
	require.NoError(t, err)
	require.Equal(t, "00000000-0000-0000-0000-000000000001", req.RequestID)
	require.Equal(t, "image/png", img.ContentType)
	require.Equal(t, imageData.Bytes(), img.Data)
	require.Empty(t, c.Request.MultipartForm.File)
}
func TestSupportJSONCannotBypassUploadEndpoint(t *testing.T) {
	h := &SupportHandler{limiter: supportLimitStub{allow: true}}
	body := bytes.NewBufferString(`{"text":"` + string(bytes.Repeat([]byte("a"), 40000)) + `"}`)
	req := httptest.NewRequest("POST", "/send", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	supportTestRouter(h, true, false).ServeHTTP(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code)
}

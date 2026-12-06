//go:build unit

package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type messageAllowlistRepo struct {
	service.SettingRepository
	raw    string
	writes int
}

func (r *messageAllowlistRepo) GetValue(context.Context, string) (string, error) {
	if r.raw == "" {
		return "", service.ErrSettingNotFound
	}
	return r.raw, nil
}

func (r *messageAllowlistRepo) Set(_ context.Context, _ string, value string) error {
	r.raw = value
	r.writes++
	return nil
}

func TestUpstreamErrorMessageSettingsAPI(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &messageAllowlistRepo{}
	svc := service.NewUpstreamErrorMessageService(repo, nil, nil)
	t.Cleanup(func() { _, _ = svc.Save(context.Background(), nil) })
	h := NewErrorPassthroughHandler(nil, svc)
	router := gin.New()
	group := router.Group("/admin/error-passthrough-rules")
	group.GET("/message-allowlist", h.GetMessageAllowlist)
	group.PUT("/message-allowlist", h.SaveMessageAllowlist)
	// Static policy routes must coexist with the existing numeric rule route.
	group.GET("/:id", h.GetByID)
	request := func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/admin/error-passthrough-rules/message-allowlist", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	for _, body := range []string{`{}`, `{"messages":null}`, `{"messages":"错误"}`, `{"messages":[123]}`, `{"messages":["错误\n第二行"]}`} {
		rec := request(http.MethodPut, body)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	require.Zero(t, repo.writes, "malformed requests cannot clear the whitelist")
	message := "当前请求因上游 CYB 被拒绝"
	rec := request(http.MethodPut, `{"messages":["`+message+`"]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, message, service.SanitizeUpstreamErrorMessageForClient(message))
	rec = request(http.MethodGet, "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, message, gjson.Get(rec.Body.String(), "data.messages.0").String())
	rec = request(http.MethodPut, `{"messages":[]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "[]", gjson.Get(rec.Body.String(), "data.messages").Raw)
	require.Equal(t, "Upstream request failed", service.SanitizeUpstreamErrorMessageForClient(message))
}

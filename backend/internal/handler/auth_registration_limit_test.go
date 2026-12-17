package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRegistrationIPLimitHTTPResponse(t *testing.T) {
	handler, client := newOAuthPendingFlowTestHandlerWithDependencies(t, oauthPendingFlowTestHandlerOptions{
		userRepoOptions: oauthPendingFlowUserRepoOptions{registrationIPError: service.ErrRegistrationIPLimit},
	})
	t.Cleanup(func() { _ = client.Close() })
	router := gin.New()
	router.POST("/auth/register", handler.Register)
	router.POST("/auth/send-verify-code", handler.SendVerifyCode)
	for _, path := range []string{"/auth/register", "/auth/send-verify-code"} {
		for _, tc := range []struct {
			email  string
			code   int
			reason string
		}{
			{"blocked@sub.example.com", http.StatusBadRequest, "EMAIL_BLOCKED"},
			{"new@mailbox.com", http.StatusTooManyRequests, "REGISTRATION_IP_LIMIT"},
		} {
			body := strings.NewReader(`{"email":"` + tc.email + `","password":"Password123"}`)
			req := httptest.NewRequest(http.MethodPost, path, body)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, tc.code, rec.Code, "%s %s", path, rec.Body.String())
			require.Equal(t, tc.reason, decodeJSONBody(t, rec)["reason"])
		}
	}
	require.Zero(t, client.User.Query().CountX(t.Context()))
}

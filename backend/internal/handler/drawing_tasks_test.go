package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDrawingTasksRequiresAuthenticationAndValidFilters(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		query         string
		authenticated bool
		status        int
	}{
		{"", false, http.StatusUnauthorized},
		{"?status=unknown", true, http.StatusBadRequest},
		{"?before=-1", true, http.StatusBadRequest},
		{"?before=bad", true, http.StatusBadRequest},
		{"?before=99999999999999999999999999999", true, http.StatusBadRequest},
	} {
		r := gin.New()
		if tc.authenticated {
			r.Use(func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
				c.Next()
			})
		}
		// A nil store proves rejected requests never reach data access.
		h := &DrawingHandler{}
		r.GET("/drawing/tasks", h.Tasks)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/drawing/tasks"+tc.query, nil))
		require.Equal(t, tc.status, w.Code)
	}
}

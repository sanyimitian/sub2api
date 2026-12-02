package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type drawingSwitchRepo struct {
	service.SettingRepository
	enabled string
}

func (r *drawingSwitchRepo) GetValue(context.Context, string) (string, error) { return r.enabled, nil }

func TestDrawingDisabledGuardBlocksAllWorkspaceRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	mock.ExpectQuery("SELECT id FROM drawing_file_deletions").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	repo := &drawingSwitchRepo{enabled: "false"}
	cfg := &config.Config{}
	cfg.Pricing.DataDir = t.TempDir()
	s := service.NewDrawingService(db, repo, cfg)
	defer func() { s.Stop(); require.NoError(t, mock.ExpectationsWereMet()); db.Close() }()
	require.Eventually(t, func() bool { return mock.ExpectationsWereMet() == nil }, time.Second, time.Millisecond)
	h := &DrawingHandler{store: s}
	r := gin.New()
	r.Use(h.RequireEnabled)
	called := false
	r.Any("/drawing/*path", func(c *gin.Context) { called = true; c.Status(http.StatusNoContent) })
	for _, path := range []string{"/drawing/generate", "/drawing/gallery", "/drawing/assets/id", "/drawing/conversations", "/drawing/tasks"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, nil))
		require.Equal(t, http.StatusForbidden, w.Code)
		require.Contains(t, w.Body.String(), "DRAWING_DISABLED")
		require.False(t, called)
	}
	repo.enabled = "true"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/drawing/gallery", nil))
	require.Equal(t, http.StatusNoContent, w.Code)
	require.True(t, called)
}

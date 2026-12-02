package handler

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestDrawingRunSavesSuccessfulImagesFromPartiallyBrokenResponse(t *testing.T) {
	for _, protocol := range []string{"images", "gemini"} {
		t.Run(protocol, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			mock.ExpectQuery("SELECT id FROM drawing_file_deletions").WillReturnRows(sqlmock.NewRows([]string{"id"}))
			cfg := &config.Config{}
			cfg.Pricing.DataDir = t.TempDir()
			store := service.NewDrawingService(db, &drawingSwitchRepo{enabled: "true"}, cfg)
			defer func() { store.Stop(); require.NoError(t, mock.ExpectationsWereMet()); db.Close() }()
			require.Eventually(t, func() bool { return mock.ExpectationsWereMet() == nil }, time.Second, time.Millisecond)
			var pngBytes bytes.Buffer
			require.NoError(t, png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 3, 2))))
			raw, err := json.Marshal(map[string]any{"data": []any{
				map[string]string{"b64_json": "invalid!"},
				map[string]string{"b64_json": base64.StdEncoding.EncodeToString(pngBytes.Bytes())},
			}})
			require.NoError(t, err)
			r := service.DrawingRequest{ID: "request", Prompt: "test", Mode: "generate", Options: service.DrawingOptions{Ratio: "1:1", Resolution: "1K", Count: 2}}
			m, _ := drawingCapabilities("gpt-image-2.6", "openai", "gpt-image-2.6")
			expectedImages := 1
			warning := "部分图片生成失败，已保存成功的图片"
			if protocol == "gemini" {
				m.Protocol = protocol
				part := map[string]any{"inlineData": map[string]string{"data": base64.StdEncoding.EncodeToString(pngBytes.Bytes())}}
				raw, err = json.Marshal(map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"parts": []any{part, part}}}}})
				require.NoError(t, err)
				expectedImages, warning = 2, ""
			}
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT id FROM users").WithArgs(int64(1)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
			mock.ExpectQuery("SELECT reserved_bytes").WithArgs(r.ID, int64(1)).WillReturnRows(sqlmock.NewRows([]string{"bytes"}).AddRow(40 << 20))
			for i := 0; i < expectedImages; i++ {
				mock.ExpectExec("INSERT INTO drawing_assets").WillReturnResult(sqlmock.NewResult(0, 1))
			}
			mock.ExpectExec("UPDATE drawing_messages SET status='completed'").WithArgs(r.ID, int64(1), warning).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			calls := 0
			h := &DrawingHandler{store: store, slots: make(chan struct{}, 1), gateway: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; _, _ = w.Write(raw) })}
			h.slots <- struct{}{}
			h.run(1, r, m, &service.APIKey{}, httptest.NewRequest(http.MethodPost, "/", nil), r.Prompt, nil)
			require.Empty(t, h.slots)
			require.Equal(t, 1, calls, "do not bill another round after the requested count is reached")
			files, err := os.ReadDir(filepath.Join(cfg.Pricing.DataDir, "drawing"))
			require.NoError(t, err)
			require.Len(t, files, expectedImages)
			data, err := os.ReadFile(filepath.Join(cfg.Pricing.DataDir, "drawing", files[0].Name()))
			require.NoError(t, err)
			require.Equal(t, pngBytes.Bytes(), data)
		})
	}
}

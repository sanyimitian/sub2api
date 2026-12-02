package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type drawingWorkflowKeys struct {
	service.APIKeyRepository
	key *service.APIKey
}

func (r *drawingWorkflowKeys) GetByID(context.Context, int64) (*service.APIKey, error) {
	return r.key, nil
}

type drawingWorkflowSettings struct{ service.SettingRepository }

func (*drawingWorkflowSettings) GetValue(context.Context, string) (string, error) {
	return "", service.ErrSettingNotFound
}

// Exercise the public multipart handler through admission, async completion,
// persisted image bytes, authorized download, and cross-user denial.
func TestDrawingSubmitWorkflow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, mode := range []string{"generate", "edit"} {
		t.Run(mode, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			mock.ExpectQuery("SELECT id FROM drawing_file_deletions").WillReturnRows(sqlmock.NewRows([]string{"id"}))
			cfg := &config.Config{}
			cfg.Pricing.DataDir = t.TempDir()
			store := service.NewDrawingService(db, &drawingWorkflowSettings{}, cfg)
			defer func() { store.Stop(); require.NoError(t, mock.ExpectationsWereMet()); db.Close() }()
			require.Eventually(t, func() bool { return mock.ExpectationsWereMet() == nil }, time.Second, time.Millisecond)
			key := &service.APIKey{ID: 7, UserID: 42, Key: "local-test-secret", Status: service.StatusActive, Group: &service.Group{Platform: service.PlatformOpenAI, AllowImageGeneration: true}}
			h := &DrawingHandler{store: store, keys: service.NewAPIKeyService(&drawingWorkflowKeys{key: key}, nil, nil, nil, nil, nil, cfg), slots: make(chan struct{}, 1)}
			req := service.DrawingRequest{ID: uuid.NewString(), ConversationID: uuid.NewString(), APIKeyID: 7, Mode: mode, Prompt: "A blue bicycle", Options: service.DrawingOptions{Model: "gpt-image-2.6", Ratio: "1:1", Resolution: "1K", Quality: "high", Count: 1, CustomWidth: 1, CustomHeight: 1, OutputFormat: "png", Background: "transparent"}}
			var result, reference bytes.Buffer
			require.NoError(t, png.Encode(&reference, image.NewRGBA(image.Rect(0, 0, 4, 3))))
			result.Write(reference.Bytes())
			mime := "image/png"
			if mode == "edit" {
				req.Options.OutputFormat, req.Options.Background, mime = "jpeg", "opaque", "image/jpeg"
				result.Reset()
				require.NoError(t, jpeg.Encode(&result, image.NewRGBA(image.Rect(0, 0, 4, 3)), nil))
			}
			type gatewayRequest struct {
				path, auth, format, background string
				image                          []byte
			}
			requests := make(chan gatewayRequest, 1)
			h.gateway = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/models" {
					_, _ = io.WriteString(w, `{"data":[{"id":"gpt-image-2.6"}]}`)
					return
				}
				got := gatewayRequest{path: r.URL.Path, auth: r.Header.Get("Authorization")}
				if mode == "edit" {
					if r.ParseMultipartForm(1<<20) == nil {
						defer r.MultipartForm.RemoveAll()
						got.format, got.background = r.FormValue("output_format"), r.FormValue("background")
						for _, files := range r.MultipartForm.File {
							for _, file := range files {
								f, e := file.Open()
								if e == nil {
									got.image, _ = io.ReadAll(f)
									f.Close()
								}
							}
						}
					}
				} else {
					var fields map[string]any
					_ = json.NewDecoder(r.Body).Decode(&fields)
					got.format, _ = fields["output_format"].(string)
					got.background, _ = fields["background"].(string)
				}
				requests <- got
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]string{"b64_json": base64.StdEncoding.EncodeToString(result.Bytes())}}})
			})
			mock.ExpectQuery("SELECT EXISTS").WithArgs(req.ConversationID, int64(42)).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
			mock.ExpectQuery("SELECT id,seq,request").WithArgs(int64(42), req.ConversationID, int64(0)).WillReturnRows(sqlmock.NewRows([]string{"id", "seq", "request", "model", "status", "error", "created_at", "assets"}))
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT id FROM users").WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
			mock.ExpectQuery("SELECT request FROM drawing_messages").WithArgs(req.ID, int64(42)).WillReturnRows(sqlmock.NewRows([]string{"request"}))
			mock.ExpectQuery("SELECT EXISTS").WithArgs(req.ConversationID, int64(42)).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
			mock.ExpectExec("UPDATE drawing_messages SET status='failed'").WillReturnResult(sqlmock.NewResult(0, 0))
			mock.ExpectQuery("SELECT COALESCE").WillReturnRows(sqlmock.NewRows([]string{"used", "reserved"}).AddRow(0, 0))
			mock.ExpectExec("INSERT INTO drawing_messages").WithArgs(req.ID, int64(42), req.ConversationID, sqlmock.AnyArg(), req.Options.Model, int64(service.DrawingMaxImageBytes)).WillReturnResult(sqlmock.NewResult(0, 1))
			if mode == "edit" {
				mock.ExpectExec("INSERT INTO drawing_assets").WillReturnResult(sqlmock.NewResult(0, 1))
			}
			mock.ExpectExec("UPDATE drawing_conversations").WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT id FROM users").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
			mock.ExpectQuery("SELECT reserved_bytes").WillReturnRows(sqlmock.NewRows([]string{"reserved_bytes"}).AddRow(service.DrawingMaxImageBytes))
			mock.ExpectExec("INSERT INTO drawing_assets").WithArgs(sqlmock.AnyArg(), int64(42), req.ID, "generated", mime, result.Len(), 4, 3, req.Prompt, req.Options.Model, 0).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectExec("UPDATE drawing_messages SET status='completed'").WithArgs(req.ID, int64(42), "").WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			router := gin.New()
			user := int64(42)
			router.Use(func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: user})
				c.Next()
			})
			router.POST("/drawing/generate", h.Submit)
			router.GET("/drawing/assets/:id", h.Asset)
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			raw, err := json.Marshal(req)
			require.NoError(t, err)
			require.NoError(t, form.WriteField("request", string(raw)))
			if mode == "edit" {
				file, e := form.CreateFormFile("images", "reference.png")
				require.NoError(t, e)
				_, e = file.Write(reference.Bytes())
				require.NoError(t, e)
			}
			require.NoError(t, form.Close())
			httpReq := httptest.NewRequest(http.MethodPost, "/drawing/generate", &body)
			httpReq.Header.Set("Content-Type", form.FormDataContentType())
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httpReq)
			require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
			require.Contains(t, response.Body.String(), req.ID)
			require.Eventually(t, func() bool { return len(h.slots) == 0 }, 3*time.Second, time.Millisecond)
			require.NoError(t, mock.ExpectationsWereMet())
			select {
			case got := <-requests:
				expectedPath := "/v1/images/generations"
				if mode == "edit" {
					expectedPath = "/v1/images/edits"
					require.Equal(t, reference.Bytes(), got.image)
				}
				require.Equal(t, expectedPath, got.path)
				require.Equal(t, "Bearer local-test-secret", got.auth)
				require.Equal(t, req.Options.OutputFormat, got.format)
				require.Equal(t, req.Options.Background, got.background)
			default:
				t.Fatal("generation did not reach the local gateway")
			}
			files, err := os.ReadDir(filepath.Join(cfg.Pricing.DataDir, "drawing"))
			require.NoError(t, err)
			expectedFiles := 1
			if mode == "edit" {
				expectedFiles = 2
			}
			require.Len(t, files, expectedFiles)
			var assetID string
			for _, file := range files {
				data, e := os.ReadFile(filepath.Join(cfg.Pricing.DataDir, "drawing", file.Name()))
				require.NoError(t, e)
				if bytes.Equal(data, result.Bytes()) {
					assetID = file.Name()
				}
			}
			require.NotEmpty(t, assetID)
			mock.ExpectQuery("SELECT content_type FROM drawing_assets").WithArgs(assetID, int64(42)).WillReturnRows(sqlmock.NewRows([]string{"content_type"}).AddRow(mime))
			download := httptest.NewRecorder()
			router.ServeHTTP(download, httptest.NewRequest(http.MethodGet, "/drawing/assets/"+assetID, nil))
			require.Equal(t, http.StatusOK, download.Code)
			require.Equal(t, result.Bytes(), download.Body.Bytes())
			require.Equal(t, mime, download.Header().Get("Content-Type"))
			require.Equal(t, "private, no-store", download.Header().Get("Cache-Control"))
			user = 99
			mock.ExpectQuery("SELECT content_type FROM drawing_assets").WithArgs(assetID, user).WillReturnRows(sqlmock.NewRows([]string{"content_type"}))
			denied := httptest.NewRecorder()
			router.ServeHTTP(denied, httptest.NewRequest(http.MethodGet, "/drawing/assets/"+assetID, nil))
			require.Equal(t, http.StatusNotFound, denied.Code)
		})
	}
}

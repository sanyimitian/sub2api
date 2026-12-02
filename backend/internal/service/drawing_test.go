package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/stretchr/testify/require"
)

type drawingSettingsStub struct {
	SettingRepository
	value string
}

func (s drawingSettingsStub) GetValue(context.Context, string) (string, error) {
	if s.value == "" {
		return "", ErrSettingNotFound
	}
	return s.value, nil
}
func drawingTestRequest() DrawingRequest {
	return DrawingRequest{ID: uuid.NewString(), ConversationID: uuid.NewString(), APIKeyID: 5, Mode: "generate", Prompt: "a red cup", Options: DrawingOptions{Model: "auto", Ratio: "4:7", Resolution: "2K", Quality: "auto", Count: 1}}
}
func drawingTestService(t *testing.T) (*DrawingService, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, mock.ExpectationsWereMet()); db.Close() })
	return &DrawingService{db: db, dir: t.TempDir(), settings: drawingSettingsStub{}, diskUsage: func(context.Context, string) (*disk.UsageStat, error) {
		return &disk.UsageStat{Total: 1000, UsedPercent: 40}, nil
	}}, mock
}
func drawingExpectLock(mock sqlmock.Sqlmock, user int64) {
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id FROM users").WithArgs(user).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(user))
}
func drawingExpectAdmission(mock sqlmock.Sqlmock, r DrawingRequest, used, reserved int64) {
	drawingExpectLock(mock, 1)
	mock.ExpectQuery("SELECT request FROM drawing_messages").WithArgs(r.ID, int64(1)).WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery("SELECT EXISTS.*drawing_conversations").WithArgs(r.ConversationID, int64(1)).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectExec("UPDATE drawing_messages SET status='failed'").WithArgs(int64(1)).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT COALESCE.*SUM.*drawing_assets").WithArgs(int64(1)).WillReturnRows(sqlmock.NewRows([]string{"used", "reserved"}).AddRow(used, reserved))
}
func TestDrawingDimensionsAndValidation(t *testing.T) {
	r := drawingTestRequest()
	require.NoError(t, r.Validate())
	w, h := r.Options.Dimensions()
	require.Equal(t, 1168, w)
	require.Equal(t, 2048, h)
	r.Options.Ratio = "custom"
	r.Options.CustomWidth = 0
	r.Options.CustomHeight = 7
	require.Error(t, r.Validate())
	r = drawingTestRequest()
	r.Options.Count = 5
	require.Error(t, r.Validate())
	r = drawingTestRequest()
	r.ConversationID = "../../etc/passwd"
	require.Error(t, r.Validate())
}
func TestDrawingQuotaDefaultAndFailClosed(t *testing.T) {
	s, _ := drawingTestService(t)
	n, err := s.QuotaMB(context.Background())
	require.NoError(t, err)
	require.Equal(t, int64(100), n)
	s.settings = drawingSettingsStub{value: "bad"}
	_, err = s.QuotaMB(context.Background())
	require.Error(t, err)
}
func TestDrawingReserveRejectsFullStorageBeforeCreatingJob(t *testing.T) {
	s, mock := drawingTestService(t)
	r := drawingTestRequest()
	drawingExpectAdmission(mock, r, 90<<20, 0)
	mock.ExpectRollback()
	created, err := s.Reserve(context.Background(), 1, r, "gpt-image-2", nil)
	require.False(t, created)
	require.ErrorIs(t, err, ErrDrawingFull)
}
func TestDrawingReserveBlocksConcurrentRequests(t *testing.T) {
	s, mock := drawingTestService(t)
	r := drawingTestRequest()
	drawingExpectAdmission(mock, r, 0, 20<<20)
	mock.ExpectRollback()
	_, err := s.Reserve(context.Background(), 1, r, "gpt-image-2", nil)
	require.ErrorIs(t, err, ErrDrawingBusy)
}
func TestDrawingReserveDeduplicatesNetworkRetry(t *testing.T) {
	s, mock := drawingTestService(t)
	r := drawingTestRequest()
	raw, _ := json.Marshal(r)
	drawingExpectLock(mock, 1)
	mock.ExpectQuery("SELECT request").WithArgs(r.ID, int64(1)).WillReturnRows(sqlmock.NewRows([]string{"request"}).AddRow(raw))
	mock.ExpectRollback()
	created, err := s.Reserve(context.Background(), 1, r, "gpt-image-2", nil)
	require.NoError(t, err)
	require.False(t, created)
}
func TestDrawingReserveCountsReferenceImages(t *testing.T) {
	s, mock := drawingTestService(t)
	r := drawingTestRequest()
	drawingExpectAdmission(mock, r, 80<<20, 0)
	mock.ExpectRollback()
	_, err := s.Reserve(context.Background(), 1, r, "gpt-image-2", []DrawingImage{{Data: []byte{1}}})
	require.ErrorIs(t, err, ErrDrawingFull)
}
func TestDrawingReserveCommitsAllowance(t *testing.T) {
	s, mock := drawingTestService(t)
	r := drawingTestRequest()
	r.Options.Count = 4
	drawingExpectAdmission(mock, r, 0, 0)
	mock.ExpectExec("INSERT INTO drawing_messages").WithArgs(r.ID, int64(1), r.ConversationID, sqlmock.AnyArg(), "gpt-image-2", int64(80<<20)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE drawing_conversations").WithArgs(r.ConversationID, int64(1), r.Prompt).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	created, err := s.Reserve(context.Background(), 1, r, "gpt-image-2", nil)
	require.NoError(t, err)
	require.True(t, created)
}
func TestDrawingForeignAssetCannotBeRead(t *testing.T) {
	s, mock := drawingTestService(t)
	id := uuid.NewString()
	mock.ExpectQuery("SELECT content_type.*user_id").WithArgs(id, int64(2)).WillReturnError(sql.ErrNoRows)
	_, _, err := s.Asset(context.Background(), 2, id)
	require.ErrorIs(t, err, ErrDrawingNotFound)
}
func TestDrawingBatchDeleteValidatesEveryOwnerBeforeMutation(t *testing.T) {
	s, mock := drawingTestService(t)
	ids := []string{uuid.NewString(), uuid.NewString()}
	require.NoError(t, os.WriteFile(filepath.Join(s.dir, ids[0]), []byte("keep"), 0600))
	drawingExpectLock(mock, 1)
	mock.ExpectQuery("SELECT EXISTS.*drawing_assets").WithArgs(ids[0], int64(1)).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery("SELECT EXISTS.*drawing_assets").WithArgs(ids[1], int64(1)).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectRollback()
	require.ErrorIs(t, s.DeleteAssets(context.Background(), 1, ids), ErrDrawingNotFound)
	data, err := os.ReadFile(filepath.Join(s.dir, ids[0]))
	require.NoError(t, err)
	require.Equal(t, "keep", string(data))
}
func TestDrawingDeleteRollbackKeepsFile(t *testing.T) {
	s, mock := drawingTestService(t)
	id := uuid.NewString()
	path := filepath.Join(s.dir, id)
	require.NoError(t, os.WriteFile(path, []byte("keep"), 0600))
	drawingExpectLock(mock, 1)
	mock.ExpectQuery("SELECT EXISTS.*drawing_assets").WithArgs(id, int64(1)).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectExec("DELETE FROM drawing_assets").WithArgs(id, int64(1)).WillReturnError(errors.New("database unavailable"))
	mock.ExpectRollback()
	require.Error(t, s.DeleteAssets(context.Background(), 1, []string{id}))
	_, err := os.Stat(path)
	require.NoError(t, err)
}
func TestDrawingDeleteCommitsBeforePhysicalCleanup(t *testing.T) {
	s, mock := drawingTestService(t)
	id := uuid.NewString()
	path := filepath.Join(s.dir, id)
	require.NoError(t, os.WriteFile(path, []byte("delete"), 0600))
	drawingExpectLock(mock, 1)
	mock.ExpectQuery("SELECT EXISTS.*drawing_assets").WithArgs(id, int64(1)).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectExec("DELETE FROM drawing_assets").WithArgs(id, int64(1)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	mock.ExpectQuery("SELECT id FROM drawing_file_deletions").WithArgs(int64(1)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(id))
	mock.ExpectExec("DELETE FROM drawing_file_deletions").WithArgs(id).WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, s.DeleteAssets(context.Background(), 1, []string{id}))
	_, err := os.Stat(path)
	require.True(t, os.IsNotExist(err))
}
func TestDrawingCompleteRetainsPartialResultsAndReleasesReservation(t *testing.T) {
	s, mock := drawingTestService(t)
	r := drawingTestRequest()
	r.Options.Count = 2
	drawingExpectLock(mock, 1)
	mock.ExpectQuery("SELECT reserved_bytes").WithArgs(r.ID, int64(1)).WillReturnRows(sqlmock.NewRows([]string{"reserved"}).AddRow(40 << 20))
	mock.ExpectExec("INSERT INTO drawing_assets").WithArgs(sqlmock.AnyArg(), int64(1), r.ID, "generated", "image/png", 3, 2, 2, r.Prompt, "gpt-image-2", 0).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE drawing_messages SET status='completed'").WithArgs(r.ID, int64(1), "部分图片生成失败，已保存成功的图片").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	require.NoError(t, s.Complete(context.Background(), 1, r, "gpt-image-2", []DrawingImage{{Data: []byte("png"), ContentType: "image/png", Width: 2, Height: 2}}))
	files, err := os.ReadDir(s.dir)
	require.NoError(t, err)
	require.Len(t, files, 1)
}
func TestDrawingParsesRealImagesAndRejectsInvalidResults(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 3, 2))))
	img, err := ParseDrawingImage(b.Bytes(), DrawingMaxImageBytes)
	require.NoError(t, err)
	require.Equal(t, 3, img.Width)
	_, err = ParseDrawingImage([]byte("<svg onload=evil/>"), DrawingMaxImageBytes)
	require.Error(t, err)
	encoded := base64.StdEncoding.EncodeToString(b.Bytes())
	raw, _ := json.Marshal(map[string]any{"data": []any{map[string]string{"b64_json": encoded}}})
	out, err := DecodeDrawingResults(context.Background(), raw, 1)
	require.NoError(t, err)
	require.Len(t, out, 1)
	raw, _ = json.Marshal(map[string]any{"data": []any{map[string]string{"b64_json": encoded}, map[string]string{"b64_json": encoded}}})
	out, err = DecodeDrawingResults(context.Background(), raw, 1)
	require.Error(t, err)
	require.Len(t, out, 1, "keep accepted output without processing excess images")
	_, err = DecodeDrawingResults(context.Background(), []byte(`{"data":[{"url":"http://127.0.0.1/private"}]}`), 1)
	require.Error(t, err)
	_, err = DecodeDrawingResults(context.Background(), []byte(`{"candidates":[{"content":{"parts":[{"text":"refused"}]}}]}`), 1)
	require.Error(t, err)
}

package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestDrawingPreservesMultipleImagePositions(t *testing.T) {
	for _, kind := range []string{"reference", "generated"} {
		t.Run(kind, func(t *testing.T) {
			s, mock := drawingTestService(t)
			r := drawingTestRequest()
			r.Options.Count = 2
			images := []DrawingImage{{Data: []byte("first"), ContentType: "image/png", Width: 2, Height: 1}, {Data: []byte("second"), ContentType: "image/png", Width: 1, Height: 2}}
			if kind == "reference" {
				r.Mode = "edit"
				drawingExpectAdmission(mock, r, 0, 0)
				mock.ExpectExec("INSERT INTO drawing_messages").WillReturnResult(sqlmock.NewResult(0, 1))
			} else {
				drawingExpectLock(mock, 1)
				mock.ExpectQuery("SELECT reserved_bytes").WithArgs(r.ID, int64(1)).WillReturnRows(sqlmock.NewRows([]string{"reserved"}).AddRow(40 << 20))
			}
			for position, img := range images {
				mock.ExpectExec("INSERT INTO drawing_assets.*position").WithArgs(sqlmock.AnyArg(), int64(1), r.ID, kind, img.ContentType, len(img.Data), img.Width, img.Height, r.Prompt, "model", position).WillReturnResult(sqlmock.NewResult(0, 1))
			}
			if kind == "reference" {
				mock.ExpectExec("UPDATE drawing_conversations").WillReturnResult(sqlmock.NewResult(0, 1))
			} else {
				mock.ExpectExec("UPDATE drawing_messages SET status='completed'").WillReturnResult(sqlmock.NewResult(0, 1))
			}
			mock.ExpectCommit()
			if kind == "reference" {
				created, err := s.Reserve(context.Background(), 1, r, "model", images)
				require.NoError(t, err)
				require.True(t, created)
			} else {
				require.NoError(t, s.Complete(context.Background(), 1, r, "model", images))
			}
		})
	}
}

func TestDrawingHistoryAndTasksReadAssetsInStoredOrder(t *testing.T) {
	s, mock := drawingTestService(t)
	r := drawingTestRequest()
	raw, err := json.Marshal(r)
	require.NoError(t, err)
	// IDs deliberately oppose upload order; position breaks equal transaction timestamps.
	assets := []byte(`[{"id":"z-first","kind":"reference"},{"id":"a-second","kind":"reference"}]`)
	mock.ExpectQuery("SELECT EXISTS.*drawing_conversations").WithArgs(r.ConversationID, int64(1)).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery("ORDER BY a.created_at,a.position,a.id").WithArgs(int64(1), r.ConversationID, int64(0)).WillReturnRows(sqlmock.NewRows([]string{"id", "seq", "request", "model", "status", "error", "created_at", "assets"}).AddRow(r.ID, 1, raw, "model", "completed", "", time.Now(), assets))
	messages, err := s.Messages(context.Background(), 1, r.ConversationID, 0)
	require.NoError(t, err)
	require.Equal(t, "z-first", messages[0].Assets[0].ID)
	mock.ExpectQuery("ORDER BY a.created_at,a.position,a.id").WithArgs(int64(1), "", int64(0)).WillReturnRows(sqlmock.NewRows([]string{"id", "seq", "request", "model", "status", "error", "created_at", "assets", "title"}).AddRow(r.ID, 1, raw, "model", "completed", "", time.Now(), assets, "Project"))
	page, err := s.Tasks(context.Background(), 1, "", 0)
	require.NoError(t, err)
	require.Equal(t, "z-first", page.Items[0].Assets[0].ID)
}

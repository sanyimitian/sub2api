package service

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestDrawingTasksCursorPaginationAndLegacyRequests(t *testing.T) {
	s, mock := drawingTestService(t)
	request := drawingTestRequest()
	raw, err := json.Marshal(request)
	require.NoError(t, err)
	// Existing stored requests must continue to decode without the new options.
	require.NotContains(t, string(raw), "output_format")
	require.NotContains(t, string(raw), "background")
	rows := sqlmock.NewRows([]string{"id", "seq", "request", "model", "status", "error", "created_at", "assets", "title"})
	for i := 0; i < 51; i++ {
		rows.AddRow(fmt.Sprintf("task-%d", i), 100-i, raw, "gpt-image-2", "completed", "", time.Now(), []byte(`[]`), "Project")
	}
	mock.ExpectQuery(`SELECT m.id,m.seq,m.request.*c.user_id=\$1.*m.user_id=\$1`).WithArgs(int64(42), "completed", int64(101)).WillReturnRows(rows)
	page, err := s.Tasks(context.Background(), 42, "completed", 101)
	require.NoError(t, err)
	require.Len(t, page.Items, 50)
	require.Equal(t, int64(51), page.NextBefore)
	require.Equal(t, int64(100), page.Items[0].Seq)
	require.Equal(t, request.ConversationID, page.Items[0].Request.ConversationID)
	require.Empty(t, page.Items[0].Request.Options.OutputFormat)
	require.NotNil(t, page.Items[0].Assets)
	mock.ExpectQuery(`SELECT m.id,m.seq,m.request`).WithArgs(int64(42), "completed", int64(51)).WillReturnRows(sqlmock.NewRows([]string{"id", "seq", "request", "model", "status", "error", "created_at", "assets", "title"}).AddRow("last", 50, raw, "gpt-image-2", "completed", "", time.Now(), []byte(`[]`), "Another project"))
	page, err = s.Tasks(context.Background(), 42, "completed", page.NextBefore)
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Zero(t, page.NextBefore)
}

func TestDrawingTasksEmptyAndInvalidQueries(t *testing.T) {
	s, mock := drawingTestService(t)
	for _, status := range []string{"deleted", "failed' OR 1=1 --"} {
		_, err := s.Tasks(context.Background(), 1, status, 0)
		require.Error(t, err)
	}
	_, err := s.Tasks(context.Background(), 1, "", -1)
	require.Error(t, err)
	mock.ExpectQuery(`SELECT m.id,m.seq,m.request`).WithArgs(int64(2), "", int64(0)).WillReturnRows(sqlmock.NewRows([]string{"id", "seq", "request", "model", "status", "error", "created_at", "assets", "title"}))
	page, err := s.Tasks(context.Background(), 2, "", 0)
	require.NoError(t, err)
	require.NotNil(t, page.Items)
	require.Empty(t, page.Items)
	require.Zero(t, page.NextBefore)
}

func TestDrawingOutputSettingsValidation(t *testing.T) {
	for _, tc := range []struct {
		format, background string
		valid              bool
	}{
		{"", "", true}, {"png", "transparent", true}, {"webp", "transparent", true},
		{"jpeg", "opaque", true}, {"jpeg", "auto", true}, {"jpeg", "transparent", false},
		{"svg", "", false}, {"png", "invalid", false},
	} {
		t.Run(tc.format+"_"+tc.background, func(t *testing.T) {
			r := drawingTestRequest()
			r.Options.OutputFormat, r.Options.Background = tc.format, tc.background
			if tc.valid {
				require.NoError(t, r.Validate())
			} else {
				require.Error(t, r.Validate())
			}
		})
	}
}

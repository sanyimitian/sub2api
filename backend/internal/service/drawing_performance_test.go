package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/stretchr/testify/require"
)

func TestDrawingDiskThresholdAndFailure(t *testing.T) {
	for _, tc := range []struct {
		name    string
		percent float64
		failure bool
		want    error
	}{
		{"below", 91.99, false, nil}, {"exact", 92, false, nil},
		{"above", 92.01, false, ErrDrawingDiskFull}, {"full", 100, false, ErrDrawingDiskFull},
		{"unavailable", 0, true, ErrDrawingDiskUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := drawingTestService(t)
			parent := s.dir
			s.dir = filepath.Join(parent, "not-created", "drawing")
			s.diskUsage = func(_ context.Context, path string) (*disk.UsageStat, error) {
				require.Equal(t, parent, path)
				if tc.failure {
					return nil, errors.New("failed")
				}
				return &disk.UsageStat{Total: 1000, UsedPercent: tc.percent}, nil
			}
			require.ErrorIs(t, s.CheckDrawingDisk(context.Background()), tc.want)
			if tc.want != nil {
				// No database mutation or job reservation is allowed on rejection.
				created, err := s.Reserve(context.Background(), 1, drawingTestRequest(), "gpt-image-2", nil)
				require.False(t, created)
				require.ErrorIs(t, err, tc.want)
			}
		})
	}
}

func TestDrawingThumbnailDimensionsAndTransparency(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 1200, 600))
	var original bytes.Buffer
	require.NoError(t, png.Encode(&original, src))
	data, err := makeDrawingThumbnail(original.Bytes())
	require.NoError(t, err)
	decoded, format, err := image.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	require.Equal(t, "jpeg", format)
	require.Equal(t, image.Rect(0, 0, 512, 256), decoded.Bounds())
	c := color.NRGBAModel.Convert(decoded.At(0, 0)).(color.NRGBA)
	require.Greater(t, c.R, uint8(250))
	require.Equal(t, uint8(255), c.A)
	_, err = makeDrawingThumbnail([]byte("invalid"))
	require.Error(t, err)
}

func TestDrawingUsageReportsDiskBlockWithoutFileCleanup(t *testing.T) {
	s, mock := drawingTestService(t)
	s.diskUsage = func(context.Context, string) (*disk.UsageStat, error) {
		return &disk.UsageStat{Total: 1000, UsedPercent: 92.1}, nil
	}
	mock.ExpectQuery("SELECT COALESCE.*SUM.*drawing_assets").WithArgs(int64(1)).WillReturnRows(sqlmock.NewRows([]string{"used", "reserved"}).AddRow(20, 0))
	usage, err := s.Usage(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, int64(20), usage.Used)
	require.True(t, usage.GenerationBlocked)
	require.Equal(t, "disk_full", usage.GenerationBlockReason)
}

func TestDrawingThumbnailCacheAlwaysChecksOwnerAndDeletion(t *testing.T) {
	s, mock := drawingTestService(t)
	id := uuid.NewString()
	var original bytes.Buffer
	require.NoError(t, png.Encode(&original, image.NewRGBA(image.Rect(0, 0, 64, 32))))
	path := filepath.Join(s.dir, id)
	require.NoError(t, os.WriteFile(path, original.Bytes(), 0600))
	for i := 0; i < 2; i++ {
		mock.ExpectQuery("SELECT content_type.*user_id").WithArgs(id, int64(1)).WillReturnRows(sqlmock.NewRows([]string{"content_type"}).AddRow("image/png"))
		data, err := s.Thumbnail(context.Background(), 1, id)
		require.NoError(t, err)
		require.NotEmpty(t, data)
		// A second read must use the cached thumbnail rather than decode again.
		require.NoError(t, os.WriteFile(path, []byte("corrupt"), 0600))
	}
	for _, user := range []int64{2, 1} {
		mock.ExpectQuery("SELECT content_type.*user_id").WithArgs(id, user).WillReturnError(sql.ErrNoRows)
		_, err := s.Thumbnail(context.Background(), user, id)
		require.ErrorIs(t, err, ErrDrawingNotFound)
	}
}

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestDrawingResultsKeepValidImagesAroundMalformedItems(t *testing.T) {
	var pngBytes bytes.Buffer
	require.NoError(t, png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 3, 2))))
	good := base64.StdEncoding.EncodeToString(pngBytes.Bytes())
	for _, protocol := range []string{"images", "gemini"} {
		for _, badIndex := range []int{0, 1, 2} {
			t.Run(protocol+string(rune('0'+badIndex)), func(t *testing.T) {
				encoded := []string{good, good, good}
				encoded[badIndex] = "broken-base64!"
				var body any
				if protocol == "images" {
					items := []any{}
					for _, data := range encoded {
						items = append(items, map[string]string{"b64_json": data})
					}
					body = map[string]any{"data": items}
				} else {
					parts := []any{}
					for _, data := range encoded {
						parts = append(parts, map[string]any{"inlineData": map[string]string{"data": data}})
					}
					body = map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"parts": parts}}}}
				}
				raw, err := json.Marshal(body)
				require.NoError(t, err)
				images, err := DecodeDrawingResults(context.Background(), raw, 3)
				require.Error(t, err)
				require.Len(t, images, 2)
				for _, img := range images {
					require.Equal(t, pngBytes.Bytes(), img.Data)
				}
			})
		}
	}
}

func TestDrawingRetryChecksReferenceContentsAndOrder(t *testing.T) {
	first := DrawingImage{Data: []byte("first-image")}
	second := DrawingImage{Data: []byte("other-image")}
	for _, tc := range []struct {
		name     string
		refs     []DrawingImage
		conflict bool
	}{
		{"identical", []DrawingImage{first, second}, false},
		{"different_bytes", []DrawingImage{first, {Data: []byte("third-image")}}, true},
		{"different_order", []DrawingImage{second, first}, true},
		{"missing_reference", []DrawingImage{first}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, mock := drawingTestService(t)
			r := drawingTestRequest()
			r.Mode = "edit"
			stored, err := json.Marshal(storedDrawingRequest{DrawingRequest: r, ReferenceHashes: drawingReferenceHashes([]DrawingImage{first, second})})
			require.NoError(t, err)
			drawingExpectLock(mock, 1)
			mock.ExpectQuery("SELECT request").WithArgs(r.ID, int64(1)).WillReturnRows(sqlmock.NewRows([]string{"request"}).AddRow(stored))
			mock.ExpectRollback()
			created, err := s.Reserve(context.Background(), 1, r, "model", tc.refs)
			require.False(t, created)
			if tc.conflict {
				require.ErrorContains(t, err, "请求编号已用于其他内容")
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestDrawingCleanupContinuesAfterOneFileCannotBeRemoved(t *testing.T) {
	s, mock := drawingTestService(t)
	blocked, removable := uuid.NewString(), uuid.NewString()
	// A non-empty directory reliably makes Remove fail on both Windows and Unix.
	require.NoError(t, os.Mkdir(filepath.Join(s.dir, blocked), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(s.dir, blocked, "keep"), []byte("x"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(s.dir, removable), []byte("x"), 0600))
	mock.ExpectQuery("SELECT id FROM drawing_file_deletions").WithArgs(int64(0)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(blocked).AddRow(removable))
	mock.ExpectExec("DELETE FROM drawing_file_deletions").WithArgs(removable).WillReturnResult(sqlmock.NewResult(0, 1))
	require.Error(t, s.cleanupFiles(context.Background(), 0))
	_, err := os.Stat(filepath.Join(s.dir, removable))
	require.True(t, os.IsNotExist(err))
	_, err = os.Stat(filepath.Join(s.dir, blocked, "keep"))
	require.NoError(t, err)
}

func TestDrawingRejectsTruncatedImageWithValidHeader(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 3))))
	truncated := b.Bytes()[:33] // Complete PNG signature and IHDR, no pixels/IEND.
	_, _, err := image.DecodeConfig(bytes.NewReader(truncated))
	require.NoError(t, err, "the old header-only check accepted this damaged upload")
	_, err = ParseDrawingImage(truncated, DrawingMaxUploadBytes)
	require.ErrorContains(t, err, "图片内容损坏或不完整")
	_, err = ParseDrawingImage(b.Bytes(), DrawingMaxUploadBytes)
	require.NoError(t, err)
}

func TestDrawingDecodesAndThumbnailsAllOutputFormats(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 4, 3))
	var pngData, jpegData bytes.Buffer
	require.NoError(t, png.Encode(&pngData, src))
	require.NoError(t, jpeg.Encode(&jpegData, src, nil))
	// A 4x3 blue canvas encoded by Edge, including its normal color profile.
	webpData, err := base64.StdEncoding.DecodeString("UklGRhwCAABXRUJQVlA4WAoAAAAgAAAAAwAAAgAASUNDUMgBAAAAAAHIAAAAAAQwAABtbnRyUkdCIFhZWiAH4AABAAEAAAAAAABhY3NwAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAA9tYAAQAAAADTLQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAlkZXNjAAAA8AAAACRyWFlaAAABFAAAABRnWFlaAAABKAAAABRiWFlaAAABPAAAABR3dHB0AAABUAAAABRyVFJDAAABZAAAAChnVFJDAAABZAAAAChiVFJDAAABZAAAAChjcHJ0AAABjAAAADxtbHVjAAAAAAAAAAEAAAAMZW5VUwAAAAgAAAAcAHMAUgBHAEJYWVogAAAAAAAAb6IAADj1AAADkFhZWiAAAAAAAABimQAAt4UAABjaWFlaIAAAAAAAACSgAAAPhAAAts9YWVogAAAAAAAA9tYAAQAAAADTLXBhcmEAAAAAAAQAAAACZmYAAPKnAAANWQAAE9AAAApbAAAAAAAAAABtbHVjAAAAAAAAAAEAAAAMZW5VUwAAACAAAAAcAEcAbwBvAGcAbABlACAASQBuAGMALgAgADIAMAAxADZWUDggLgAAAJABAJ0BKgQAAwABQCYloAJ0ugADmAD++1Xj/6XB/9Lg/+lwf+lwfxuyzhukAAA=")
	require.NoError(t, err)
	for format, data := range map[string][]byte{"png": pngData.Bytes(), "jpeg": jpegData.Bytes(), "webp": webpData} {
		t.Run(format, func(t *testing.T) {
			img, err := ParseDrawingImage(data, DrawingMaxImageBytes)
			require.NoError(t, err)
			require.Equal(t, "image/"+format, img.ContentType)
			require.Equal(t, 4, img.Width)
			require.Equal(t, 3, img.Height)
			thumbnail, err := makeDrawingThumbnail(data)
			require.NoError(t, err)
			cfg, decodedFormat, err := image.DecodeConfig(bytes.NewReader(thumbnail))
			require.NoError(t, err)
			require.Equal(t, "jpeg", decodedFormat)
			require.Equal(t, 4, cfg.Width)
			require.Equal(t, 3, cfg.Height)
		})
	}
}

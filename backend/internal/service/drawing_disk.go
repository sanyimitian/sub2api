package service

import (
	"context"
	"math"
	"os"
	"path/filepath"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shirou/gopsutil/v4/disk"
)

const DrawingDiskLimitPercent = 92.0

var ErrDrawingDiskFull = infraerrors.New(503, "DRAWING_DISK_FULL", "服务器磁盘使用率超过 92%，暂时无法生图，请联系管理员清理空间")
var ErrDrawingDiskUnavailable = infraerrors.New(503, "DRAWING_DISK_UNAVAILABLE", "暂时无法检查服务器磁盘空间，请稍后重试")

func (s *DrawingService) drawingDiskPercent(ctx context.Context) (float64, error) {
	// Before the first image, inspect the nearest existing parent on the same
	// persistent volume, rather than the container's unrelated root filesystem.
	path := filepath.Clean(s.dir)
	for {
		_, err := os.Stat(path)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) || filepath.Dir(path) == path {
			return 0, ErrDrawingDiskUnavailable
		}
		path = filepath.Dir(path)
	}
	usage := s.diskUsage
	if usage == nil {
		usage = disk.UsageWithContext
	}
	u, err := usage(ctx, path)
	if err != nil || u == nil || u.Total == 0 || math.IsNaN(u.UsedPercent) || math.IsInf(u.UsedPercent, 0) || u.UsedPercent < 0 || u.UsedPercent > 100 {
		return 0, ErrDrawingDiskUnavailable
	}
	return u.UsedPercent, nil
}

func (s *DrawingService) CheckDrawingDisk(ctx context.Context) error {
	percent, err := s.drawingDiskPercent(ctx)
	if err != nil {
		return err
	}
	if percent > DrawingDiskLimitPercent {
		return ErrDrawingDiskFull
	}
	return nil
}

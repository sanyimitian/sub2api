package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const SettingKeyDrawingEnabled = "drawing_enabled"

var ErrDrawingDisabled = infraerrors.Forbidden("DRAWING_DISABLED", "管理员暂未开放 AI 绘图")

// Existing installations retain access until the administrator saves the switch.
func drawingEnabledFromSettings(settings map[string]string) bool {
	value, exists := settings[SettingKeyDrawingEnabled]
	return !exists || value == "true"
}

func (s *DrawingService) Enabled(ctx context.Context) (bool, error) {
	value, err := s.settings.GetValue(ctx, SettingKeyDrawingEnabled)
	if errors.Is(err, ErrSettingNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return value == "true", nil
}

func (s *SettingService) SetDrawingSettings(ctx context.Context, quota int64, enabled *bool) error {
	if quota < 1 || quota > 102400 {
		return fmt.Errorf("容量必须为 1–102400 MB")
	}
	updates := map[string]string{drawingQuotaKey: strconv.FormatInt(quota, 10)}
	// Older clients can still update quota without resetting the saved switch.
	if enabled != nil {
		updates[SettingKeyDrawingEnabled] = strconv.FormatBool(*enabled)
	}
	if err := s.settingRepo.SetMultiple(ctx, updates); err != nil {
		return err
	}
	if s.onUpdate != nil {
		s.onUpdate()
	}
	return nil
}

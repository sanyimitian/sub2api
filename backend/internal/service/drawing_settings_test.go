package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type drawingFeatureSettingsRepo struct {
	SettingRepository
	values map[string]string
	err    error
}

func (r *drawingFeatureSettingsRepo) GetValue(_ context.Context, key string) (string, error) {
	if r.err != nil {
		return "", r.err
	}
	value, ok := r.values[key]
	if !ok {
		return "", ErrSettingNotFound
	}
	return value, nil
}
func (r *drawingFeatureSettingsRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	if r.err != nil {
		return nil, r.err
	}
	out := map[string]string{}
	for _, key := range keys {
		if value, ok := r.values[key]; ok {
			out[key] = value
		}
	}
	return out, nil
}
func (r *drawingFeatureSettingsRepo) SetMultiple(_ context.Context, updates map[string]string) error {
	if r.err != nil {
		return r.err
	}
	for key, value := range updates {
		r.values[key] = value
	}
	return nil
}

func TestDrawingSettingsSwitchAndPublicPayload(t *testing.T) {
	for _, value := range []string{"missing", "true", "false", "invalid", ""} {
		t.Run(value, func(t *testing.T) {
			repo := &drawingFeatureSettingsRepo{values: map[string]string{}}
			if value != "missing" {
				repo.values[SettingKeyDrawingEnabled] = value
			}
			want := value == "missing" || value == "true"
			drawing := &DrawingService{settings: repo}
			enabled, err := drawing.Enabled(context.Background())
			require.NoError(t, err)
			require.Equal(t, want, enabled)
			settings := NewSettingService(repo, &config.Config{})
			public, err := settings.GetPublicSettings(context.Background())
			require.NoError(t, err)
			require.Equal(t, want, public.DrawingEnabled)
			injection, err := settings.GetPublicSettingsForInjection(context.Background())
			require.NoError(t, err)
			require.Equal(t, want, injection.(*PublicSettingsInjectionPayload).DrawingEnabled)
		})
	}
}
func TestDrawingSettingsSaveTogetherAndInvalidate(t *testing.T) {
	repo := &drawingFeatureSettingsRepo{values: map[string]string{}}
	s := NewSettingService(repo, &config.Config{})
	calls := 0
	s.SetOnUpdateCallback(func() { calls++ })
	enabled := false
	require.NoError(t, s.SetDrawingSettings(context.Background(), 250, &enabled))
	require.Equal(t, "250", repo.values[drawingQuotaKey])
	require.Equal(t, "false", repo.values[SettingKeyDrawingEnabled])
	require.Equal(t, 1, calls)
	require.NoError(t, s.SetDrawingSettings(context.Background(), 300, nil))
	require.Equal(t, "false", repo.values[SettingKeyDrawingEnabled])
	enabled = true
	require.NoError(t, s.SetDrawingSettings(context.Background(), 300, &enabled))
	require.Equal(t, "true", repo.values[SettingKeyDrawingEnabled])
	require.Error(t, s.SetDrawingSettings(context.Background(), 0, &enabled))
	require.Equal(t, 3, calls)
	repo.err = errors.New("database unavailable")
	require.Error(t, s.SetDrawingSettings(context.Background(), 400, &enabled))
	require.Equal(t, 3, calls)
	active, err := (&DrawingService{settings: repo}).Enabled(context.Background())
	require.Error(t, err)
	require.False(t, active)
}

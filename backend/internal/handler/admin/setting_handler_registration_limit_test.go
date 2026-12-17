package admin

import (
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUpdateSettingsRegistrationIPDailyLimit(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	const key = service.SettingKeyRegistrationIPDailyLimit
	rec := doUpdateSettings(t, h, map[string]any{}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"registration_ip_daily_limit":1`)

	for _, body := range []map[string]any{{key: 3}, {"registration_enabled": true}} {
		rec = doUpdateSettings(t, h, body, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), `"registration_ip_daily_limit":3`)
		require.Equal(t, "3", repo.values[key])
	}

	for _, invalid := range []any{0, -1, 1.5, "2"} {
		rec = doUpdateSettings(t, h, map[string]any{key: invalid}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Equal(t, "3", repo.values[key])
	}
}

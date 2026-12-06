package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadUpstreamErrorMessageAllowlist(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
		want []string
	}{
		{
			name: "defaults include approved messages and bilingual variant",
			want: []string{
				"该会话已被网络安全策略屏蔽，请开启新会话",
				"该会话已被网络安全策略屏蔽，请开启新会话 / This session is blocked by cyber-security policy, please start a new session",
				"当前请求因上游 CYB 被拒绝",
				"当前对话因上游 CYB 已锁定",
			},
		},
		{
			name: "configured messages replace defaults and preserve commas",
			yaml: "gateway:\n  upstream_error_message_allowlist:\n    - '请稍后重试, retry later'\n",
			want: []string{"请稍后重试, retry later"},
		},
		{
			name: "explicit empty list disables exemptions",
			yaml: "gateway:\n  upstream_error_message_allowlist: []\n",
			want: []string{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetViperWithJWTSecret(t)
			t.Setenv("GATEWAY_UPSTREAM_ERROR_MESSAGE_ALLOWLIST", "")
			if tc.yaml != "" {
				path := filepath.Join(t.TempDir(), "config.yaml")
				require.NoError(t, os.WriteFile(path, []byte(tc.yaml), 0o600))
				t.Setenv("CONFIG_FILE", path)
			}
			cfg, err := Load()
			require.NoError(t, err)
			require.Equal(t, tc.want, cfg.Gateway.UpstreamErrorMessageAllowlist)
		})
	}
}

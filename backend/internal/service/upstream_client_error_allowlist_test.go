//go:build unit

package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func preserveUpstreamErrorAllowlistForTest(t *testing.T) {
	t.Helper()
	original := upstreamClientErrorAllowlist.Load()
	t.Cleanup(func() { upstreamClientErrorAllowlist.Store(original) })
}

func TestUpstreamClientErrorAllowlistMatchesWholeMessage(t *testing.T) {
	preserveUpstreamErrorAllowlistForTest(t)
	allowed := []string{
		"该会话已被网络安全策略屏蔽，请开启新会话",
		"该会话已被网络安全策略屏蔽，请开启新会话 / This session is blocked by cyber-security policy, please start a new session",
		"当前请求因上游 CYB 被拒绝",
		"当前对话因上游 CYB 已锁定",
	}
	entries := append([]string{"", " \t\n ", "  " + allowed[0] + "  "}, allowed...)
	cfg := &config.Config{Gateway: config.GatewayConfig{UpstreamErrorMessageAllowlist: entries}}
	configureUpstreamErrorMessageAllowlist(cfg)
	// The published snapshot must not retain the caller's mutable slice.
	entries[len(entries)-1] = chineseUpstreamFailure
	for _, message := range append(allowed, " \t"+allowed[0]+"\n") {
		require.Equal(t, message, SanitizeUpstreamErrorMessageForClient(message))
	}
	for _, message := range []string{
		chineseUpstreamFailure,
		allowed[0] + "；请联系管理员充值",
		"错误：" + allowed[1],
		"前缀 " + allowed[2] + " 后缀",
		"当前请求因上游 CYB 被拒绝。",
		"CYB 被拒绝",
	} {
		require.Equal(t, upstreamClientErrorMessage, SanitizeUpstreamErrorMessageForClient(message))
	}
	for _, cfg := range []*config.Config{nil, {}} {
		configureUpstreamErrorMessageAllowlist(cfg)
		require.Equal(t, upstreamClientErrorMessage, SanitizeUpstreamErrorMessageForClient(allowed[0]), "empty config clears prior exemptions")
	}
}

func TestUpstreamClientErrorAllowlistPreservesOtherFiltering(t *testing.T) {
	preserveUpstreamErrorAllowlistForTest(t)
	message := "当前请求因上游 CYB 被拒绝"
	configureUpstreamErrorMessageAllowlist(&config.Config{Gateway: config.GatewayConfig{UpstreamErrorMessageAllowlist: []string{message}}})
	for _, payload := range []string{
		`{"type":"error","error":{"code":"cyber_policy","message":"\u5f53前请求因上游 CYB 被拒绝","misalignment":{"text":"private"}},"message":"站点出错了"}`,
		`{"type":"response.failed","response":{"status":"failed","error":{"code":"cyber_policy","message":"当前请求因上游 CYB 被拒绝","misalignment":{"text":"private"}}},"message":"站点出错了"}`,
	} {
		original := []byte(payload)
		out, ok := sanitizeOpenAIErrorEventForClient(original, gjson.Get(payload, "type").String())
		require.True(t, ok)
		path := "error"
		if gjson.Get(payload, "response").Exists() {
			path = "response.error"
		}
		require.Equal(t, message, gjson.GetBytes(out, path+".message").String())
		require.Equal(t, "cyber_policy", gjson.GetBytes(out, path+".code").String())
		require.False(t, gjson.GetBytes(out, path+".misalignment").Exists())
		require.Equal(t, upstreamClientErrorMessage, gjson.GetBytes(out, "message").String(), "one allowed field must not exempt the whole payload")
		require.Equal(t, payload, string(original), "original diagnostics remain intact")
	}
	bareResponse := `{"status":"failed","error":{"code":"cyber_policy","message":"` + message + `"}}`
	require.Equal(t, bareResponse, string(sanitizeOpenAIFailedResponseForClient([]byte(bareResponse))))
}

func TestUpstreamClientErrorAllowlistAcrossOutputPaths(t *testing.T) {
	preserveUpstreamErrorAllowlistForTest(t)
	originalIdentityEnforcement := codexIdentityEnforcement.Load()
	t.Cleanup(func() { SetCodexIdentityEnforcementEnabled(originalIdentityEnforcement) })
	message := "该会话已被网络安全策略屏蔽，请开启新会话 / This session is blocked by cyber-security policy, please start a new session"
	cfg := &config.Config{Gateway: config.GatewayConfig{
		MaxLineSize:                   defaultMaxLineSize,
		UpstreamErrorMessageAllowlist: []string{message},
	}}
	configureUpstreamErrorMessageAllowlist(cfg)
	svc := NewOpenAIGatewayService(
		nil, nil, nil, nil, nil, nil, nil, cfg,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	// Use an ordinary failure code to verify the allowlist changes only display.
	body, err := json.Marshal(map[string]any{"error": map[string]any{
		"code": "upstream_error", "type": "invalid_request_error", "param": "input", "message": message,
	}})
	require.NoError(t, err)
	for _, passthrough := range []bool{false, true} {
		c, rec := newOpenAIUpstreamErrorTestContext(t)
		if passthrough {
			writeOpenAIPassthroughStructuredErrorEnvelope(c, 400, nil, body, nil, "", message, "")
		} else {
			writeOpenAIUpstreamClientError(c, 400, body, message)
		}
		require.Equal(t, 400, rec.Code)
		require.JSONEq(t, string(body), rec.Body.String())

		for _, bareError := range []bool{false, true} {
			c, rec := newOpenAIUpstreamErrorTestContext(t)
			terminal := `{"type":"response.failed","response":{"id":"resp_test","status":"failed","error":` + gjson.GetBytes(body, "error").Raw + `}}`
			if bareError {
				terminal = `{"type":"error","error":` + gjson.GetBytes(body, "error").Raw + `}`
			}
			stream := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"正常中文回答\"}\n\ndata: " + terminal + "\n\n"
			resp := newOpenAIUpstreamErrorResponse(200, stream)
			account := newOpenAIUpstreamErrorTestAccount()
			if passthrough {
				_, err = svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "gpt-test", "gpt-test")
			} else {
				_, err = svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-test", "gpt-test")
			}
			require.Error(t, err)
			require.Contains(t, rec.Body.String(), "正常中文回答")
			kind, payload, ok := extractOpenAISSETerminalEvent(rec.Body.String())
			require.True(t, ok)
			require.Equal(t, "response.failed", kind)
			require.Equal(t, message, gjson.GetBytes(payload, "response.error.message").String())
			require.Equal(t, "upstream_error", gjson.GetBytes(payload, "response.error.code").String())
		}
	}
	for _, status := range []int{400, 200} {
		c, _ := newOpenAIUpstreamErrorTestContext(t)
		responseBody := string(body)
		if status == 200 {
			responseBody = "data: {\"type\":\"error\",\"error\":" + gjson.GetBytes(body, "error").Raw + "}\n\n"
		}
		svc.httpUpstream = &httpUpstreamRecorder{resp: newOpenAIUpstreamErrorResponse(status, responseBody)}
		account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1}
		payload := []byte(`{"type":"response.create","model":"gpt-test","input":"hi"}`)
		var writes [][]byte
		_, _ = svc.proxyOpenAIWSHTTPBridgeTurn(c.Request.Context(), c, account, "sk-test", payload, len(payload), "gpt-test", "", "", "", "", 2, nil, func(message []byte) error {
			writes = append(writes, append([]byte(nil), message...))
			return nil
		})
		require.NotEmpty(t, writes)
		terminal := writes[len(writes)-1]
		messagePath := "response.error.message"
		if status == 400 {
			require.Equal(t, "error", gjson.GetBytes(terminal, "type").String())
			messagePath = "error.message"
		} else {
			require.Equal(t, "response.failed", gjson.GetBytes(terminal, "type").String())
		}
		require.Equal(t, message, gjson.GetBytes(terminal, messagePath).String())
	}
	// An empty list removes the exemption.
	configureUpstreamErrorMessageAllowlist(&config.Config{})
	require.Equal(t, upstreamClientErrorMessage, SanitizeUpstreamErrorMessageForClient(message))
}

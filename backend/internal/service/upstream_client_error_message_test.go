//go:build unit

package service

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const chineseUpstreamFailure = "站点出错了，请稍后重试；多次出现请联系管理员。（请求ID：22e1ae22-dc41-473a-9e78-8bbb05a83129）"

func TestUpstreamClientErrorMessageLanguageFilter(t *testing.T) {
	for _, message := range []string{chineseUpstreamFailure, "服務繁忙", "Upstream failed: 余额不足", "\U00020000"} {
		require.Equal(t, "Upstream request failed", SanitizeUpstreamErrorMessageForClient(message))
	}
	for _, message := range []string{"", "Invalid value for temperature", "Service unavailable — retry later", "Échec de la requête"} {
		require.Equal(t, message, SanitizeUpstreamErrorMessageForClient(message))
	}
}

func TestOpenAIClientErrorEventsHideChineseWithoutChangingOriginal(t *testing.T) {
	for _, tc := range []struct{ name, eventType, payload, messagePath, codePath string }{
		{"failed", "response.failed", `{"type":"response.failed","response":{"status":"failed","error":{"code":"upstream_error","message":"` + chineseUpstreamFailure + `"}}}`, "response.error.message", "response.error.code"},
		{"error", "error", `{"type":"error","error":{"type":"invalid_request_error","code":"invalid_value","param":"input","message":"参数无效"}}`, "error.message", "error.code"},
		{"escaped_flat", "error", `{"type":"error","code":"server_error","message":"\u7ad9\u70b9\u51fa\u9519"}`, "message", "code"},
		{"event_name_only", "response.failed", `{"response":{"status":"failed","error":{"code":"server_error","message":"服務繁忙"}}}`, "response.error.message", "response.error.code"},
		{"string_error", "error", `{"type":"error","error":"站点出错了"}`, "error", "code"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := []byte(tc.payload)
			for _, sanitize := range []func([]byte) ([]byte, bool){
				func(b []byte) ([]byte, bool) { return sanitizeOpenAIErrorEventForClient(b, tc.eventType) },
				func(b []byte) ([]byte, bool) {
					return sanitizeOpenAIResponseFailedEventForClient(b, tc.eventType, true)
				},
			} {
				out, ok := sanitize(original)
				require.True(t, ok)
				require.Equal(t, "Upstream request failed", gjson.GetBytes(out, tc.messagePath).String())
				require.Equal(t, gjson.Get(tc.payload, tc.codePath).Raw, gjson.GetBytes(out, tc.codePath).Raw)
				require.Equal(t, gjson.Get(tc.payload, "error.param").Raw, gjson.GetBytes(out, "error.param").Raw)
				require.Equal(t, tc.payload, string(original), "diagnostics must retain the upstream payload")
			}
		})
	}

	for _, payload := range []string{
		`{"type":"response.output_text.delta","delta":"站点出错了"}`,
		`{"type":"response.completed","response":{"status":"completed","output":[{"text":"你好"}]}}`,
		`{"type":"response.function_call_arguments.delta","delta":"中文工具参数"}`,
		`{"type":"error","error":{"code":"invalid_value","message":"Invalid temperature"}}`,
	} {
		out, ok := sanitizeOpenAIErrorEventForClient([]byte(payload), gjson.Get(payload, "type").String())
		require.True(t, ok)
		require.Equal(t, payload, string(out))
	}
}

func TestOpenAIClientChineseFailureAfterOutputRetainsDiagnostics(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, bareError := range []bool{false, true} {
			name := map[bool]string{false: "native", true: "passthrough"}[passthrough] + map[bool]string{false: "/failed", true: "/bare_error"}[bareError]
			t.Run(name, func(t *testing.T) {
				terminal := `{"type":"response.failed","response":{"id":"resp_test","status":"failed","error":{"code":"upstream_error","message":"` + chineseUpstreamFailure + `"}}}`
				if bareError {
					terminal = `{"type":"error","error":{"code":"upstream_error","message":"` + chineseUpstreamFailure + `"}}`
				}
				stream := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"正常中文回答\"}\n\ndata: " + terminal + "\n\n"
				c, rec := newOpenAIUpstreamErrorTestContext(t)
				svc := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{MaxLineSize: defaultMaxLineSize}}}
				resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(stream)), Header: http.Header{"X-Request-Id": []string{"upstream-request-id"}}}
				account := newOpenAIUpstreamErrorTestAccount()
				var err error
				if passthrough {
					_, err = svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "gpt-test", "gpt-test")
				} else {
					_, err = svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-test", "gpt-test")
				}
				require.Error(t, err)
				var failoverErr *UpstreamFailoverError
				require.False(t, errors.As(err, &failoverErr), "output already started; do not restart the request")
				require.Contains(t, rec.Body.String(), "正常中文回答")
				require.NotContains(t, rec.Body.String(), chineseUpstreamFailure)
				require.NotContains(t, rec.Body.String(), "22e1ae22-dc41-473a-9e78-8bbb05a83129")
				kind, payload, ok := extractOpenAISSETerminalEvent(rec.Body.String())
				require.True(t, ok)
				require.Equal(t, "response.failed", kind)
				require.Equal(t, "upstream_error", gjson.GetBytes(payload, "response.error.code").String())
				require.Equal(t, "Upstream request failed", gjson.GetBytes(payload, "response.error.message").String())
				rawEvents, ok := c.Get(OpsUpstreamErrorsKey)
				require.True(t, ok)
				events := rawEvents.([]*OpsUpstreamErrorEvent)
				require.NotEmpty(t, events)
				require.Equal(t, chineseUpstreamFailure, events[len(events)-1].Message)
				require.Equal(t, "upstream-request-id", events[len(events)-1].UpstreamRequestID)
			})
		}
	}
}

func TestOpenAIClientChineseHTTPErrorPreservesStatusAndMetadata(t *testing.T) {
	body := `{"error":{"type":"invalid_request_error","code":"invalid_value","param":"input","message":"参数无效"}}`
	for _, passthrough := range []bool{false, true} {
		c, rec := newOpenAIUpstreamErrorTestContext(t)
		if passthrough {
			writeOpenAIPassthroughStructuredErrorEnvelope(c, 400, nil, []byte(body), nil, "", "参数无效", "")
		} else {
			writeOpenAIUpstreamClientError(c, 400, []byte(body), "参数无效")
		}
		require.Equal(t, 400, rec.Code)
		require.JSONEq(t, `{"error":{"type":"invalid_request_error","code":"invalid_value","param":"input","message":"Upstream request failed"}}`, rec.Body.String())
	}
}

func TestOpenAIClientChineseFailureBeforeOutputCanStillFailover(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		c, rec := newOpenAIUpstreamErrorTestContext(t)
		payload := `{"type":"response.failed","response":{"status":"failed","error":{"code":"upstream_error","message":"` + chineseUpstreamFailure + `"}}}`
		resp := newOpenAIUpstreamErrorResponse(200, "data: "+payload+"\n\n")
		svc := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{MaxLineSize: defaultMaxLineSize}}}
		var err error
		if passthrough {
			_, err = svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, newOpenAIUpstreamErrorTestAccount(), time.Now(), "gpt-test", "gpt-test")
		} else {
			_, err = svc.handleStreamingResponse(c.Request.Context(), resp, c, newOpenAIUpstreamErrorTestAccount(), time.Now(), "gpt-test", "gpt-test")
		}
		var failoverErr *UpstreamFailoverError
		require.ErrorAs(t, err, &failoverErr)
		require.Contains(t, string(failoverErr.ResponseBody), chineseUpstreamFailure)
		require.Empty(t, rec.Body.String())
	}
}

func TestOpenAIClientChineseWSBridgeErrorsRetainDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"http", 400, `{"error":{"code":"invalid_value","message":"` + chineseUpstreamFailure + `"}}`},
		{"bare_error", 200, "data: {\"type\":\"error\",\"error\":{\"code\":\"invalid_request\",\"message\":\"" + chineseUpstreamFailure + "\"}}\n\n"},
		{"failed", 200, "data: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\",\"error\":{\"code\":\"invalid_request\",\"message\":\"" + chineseUpstreamFailure + "\"}}}\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newOpenAIUpstreamErrorTestContext(t)
			upstream := &httpUpstreamRecorder{resp: newOpenAIUpstreamErrorResponse(tc.status, tc.body)}
			svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
			account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1}
			payload := []byte(`{"type":"response.create","model":"gpt-test","input":"hi"}`)
			var writes [][]byte
			_, _ = svc.proxyOpenAIWSHTTPBridgeTurn(c.Request.Context(), c, account, "sk-test", payload, len(payload), "gpt-test", "", "", "", "", 2, nil, func(message []byte) error {
				writes = append(writes, append([]byte(nil), message...))
				return nil
			})
			require.NotEmpty(t, writes)
			for _, message := range writes {
				require.NotContains(t, string(message), chineseUpstreamFailure)
			}
			require.Contains(t, string(writes[len(writes)-1]), "Upstream request failed")
			failure, ok := GetOpsStreamError(c)
			require.True(t, ok)
			require.Equal(t, chineseUpstreamFailure, failure.Message)
		})
	}
}

func TestOpenAIClientFailedJSONOnlyFiltersErrorMessage(t *testing.T) {
	failed := `{"status":"failed","output":[{"text":"已有中文回答"}],"error":{"code":"upstream_error","message":"站点出错了"}}`
	out := sanitizeOpenAIFailedResponseForClient([]byte(failed))
	require.Equal(t, "Upstream request failed", gjson.GetBytes(out, "error.message").String())
	require.Equal(t, "已有中文回答", gjson.GetBytes(out, "output.0.text").String())
	completed := `{"status":"completed","output":[{"text":"站点出错了"}]}`
	require.Equal(t, completed, string(sanitizeOpenAIFailedResponseForClient([]byte(completed))))
}

func TestChineseUpstreamPassthroughPreservesOperatorMessage(t *testing.T) {
	for _, custom := range []*string{nil, stringPtr("本站维护中")} {
		c, _ := newOpenAIUpstreamErrorTestContext(t)
		svc := &ErrorPassthroughService{}
		svc.setLocalCache([]*model.ErrorPassthroughRule{{ID: 1, Enabled: true, ErrorCodes: []int{400}, MatchMode: "any", PassthroughCode: true, PassthroughBody: custom == nil, CustomMessage: custom}})
		BindErrorPassthroughService(c, svc)
		status, _, message, matched := applyErrorPassthroughRule(c, PlatformOpenAI, 400, []byte(`{"error":{"message":"上游错误"}}`), 502, "upstream_error", "default")
		require.True(t, matched)
		require.Equal(t, 400, status)
		if custom != nil {
			require.Equal(t, *custom, message)
		} else {
			require.Equal(t, "Upstream request failed", message)
		}
	}
}

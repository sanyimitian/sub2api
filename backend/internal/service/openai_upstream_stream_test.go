package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const forceUpstreamStreamFinal = `{"id":"resp_force_stream","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"中文\nOK"}]},{"type":"function_call","call_id":"call_audit","name":"echo","arguments":"{\"text\":\"中文\\n\\\"quoted\\\"\"}","status":"completed"}],"usage":{"input_tokens":21,"output_tokens":8,"total_tokens":29,"input_tokens_details":{"cached_tokens":5}}}`

func forceUpstreamStreamContext() (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Request.Header.Set("Accept", "application/json")
	return c, rec
}

func forceUpstreamStreamAccount(enabled, passthrough bool) *Account {
	return &Account{
		ID: 38, Name: "force-stream", Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true, Concurrency: 1, RateMultiplier: f64p(1),
		Credentials: map[string]any{"api_key": "test-key"},
		Extra:       map[string]any{OpenAIForceUpstreamStreamExtraKey: enabled, "openai_passthrough": passthrough},
	}
}

func TestOpenAIForceUpstreamStream_ForwardPreservesClientFormatAndResponse(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, streamField := range []string{`,"stream":false`, "", `,"stream":true`} {
			t.Run(strings.TrimPrefix(streamField, ",")+"/passthrough="+map[bool]string{true: "true", false: "false"}[passthrough], func(t *testing.T) {
				c, rec := forceUpstreamStreamContext()
				wire := "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":" + forceUpstreamStreamFinal + "}\n\n"
				upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(wire))}}
				cfg := &config.Config{}
				svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, responseHeaderFilter: compileResponseHeaderFilter(cfg)}
				body := []byte(`{"model":"gpt-6.1-sol","input":[{"role":"user","content":[{"type":"input_text","text":"保留完整上下文"}]}],"instructions":"Keep context","store":false,"previous_response_id":"resp_previous"` + streamField + `}`)
				original := append([]byte(nil), body...)
				result, err := svc.Forward(context.Background(), c, forceUpstreamStreamAccount(true, passthrough), body)
				require.NoError(t, err)
				require.Equal(t, original, body, "outgoing adaptation must not mutate the canonical request")
				require.True(t, gjson.GetBytes(upstream.lastBody, "stream").Bool())
				require.Equal(t, "text/event-stream", upstream.lastReq.Header.Get("Accept"))
				require.Equal(t, "保留完整上下文", gjson.GetBytes(upstream.lastBody, "input.0.content.0.text").String())
				require.Equal(t, "resp_previous", gjson.GetBytes(upstream.lastBody, "previous_response_id").String())
				require.False(t, gjson.GetBytes(upstream.lastBody, "store").Bool())
				require.Equal(t, strings.Contains(streamField, "true"), result.Stream)
				if result.Stream {
					require.Contains(t, rec.Header().Get("Content-Type"), "text/event-stream")
					require.Contains(t, rec.Body.String(), "event: response.completed")
				} else {
					require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
					// Validate the full output tree, including tool call arguments.
					require.JSONEq(t, gjson.Get(forceUpstreamStreamFinal, "output").Raw, gjson.GetBytes(rec.Body.Bytes(), "output").Raw)
					require.JSONEq(t, gjson.Get(forceUpstreamStreamFinal, "usage").Raw, gjson.GetBytes(rec.Body.Bytes(), "usage").Raw)
					require.Equal(t, "resp_force_stream", gjson.GetBytes(rec.Body.Bytes(), "id").String())
				}
				require.Equal(t, 21, result.Usage.InputTokens)
				require.Equal(t, 8, result.Usage.OutputTokens)
				require.Equal(t, 5, result.Usage.CacheReadInputTokens)
			})
		}
	}
}

func TestOpenAIForceUpstreamStream_RequiresOptInAndSkipsCompact(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, compact := range []bool{false, true} {
			c, _ := forceUpstreamStreamContext()
			if compact {
				c.Request.URL.Path = "/v1/responses/compact"
			}
			account := forceUpstreamStreamAccount(compact, passthrough)
			svc := &OpenAIGatewayService{cfg: &config.Config{}}
			body := []byte(`{"model":"gpt-6.1-sol","input":"test","stream":false}`)
			var req *http.Request
			var err error
			if passthrough {
				req, err = svc.buildUpstreamRequestOpenAIPassthrough(context.Background(), c, account, body, "test-key")
			} else {
				req, err = svc.buildUpstreamRequest(context.Background(), c, account, body, "test-key", false, "", false)
			}
			require.NoError(t, err)
			wire, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.JSONEq(t, string(body), string(wire))
			if compact {
				require.Equal(t, "application/json", req.Header.Get("Accept"))
			} else {
				require.NotEqual(t, "text/event-stream", req.Header.Get("Accept"))
			}
		}
	}
	for _, account := range []*Account{nil, {}, {Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{OpenAIForceUpstreamStreamExtraKey: true}}, {Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Extra: map[string]any{OpenAIForceUpstreamStreamExtraKey: true}}, {Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{OpenAIForceUpstreamStreamExtraKey: "true"}}} {
		require.False(t, account.IsOpenAIForceUpstreamStreamEnabled())
	}
}

func TestOpenAIForceUpstreamStream_TruncatedSSEIsJSONError(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, suffix := range []string{"", "event: response.completed\ndata: {\"type\":\"response.completed\"}\n\n"} {
			c, rec := forceUpstreamStreamContext()
			wire := "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n" + suffix
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(wire))}}
			cfg := &config.Config{}
			svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, responseHeaderFilter: compileResponseHeaderFilter(cfg)}
			result, err := svc.Forward(context.Background(), c, forceUpstreamStreamAccount(true, passthrough), []byte(`{"model":"gpt-6.1-sol","input":"test","stream":false}`))
			require.Error(t, err)
			require.Nil(t, result)
			require.Equal(t, http.StatusBadGateway, rec.Code)
			require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
			require.Equal(t, "upstream_error", gjson.GetBytes(rec.Body.Bytes(), "error.type").String())
			require.False(t, bytes.Contains(rec.Body.Bytes(), []byte("partial")))
		}
	}
}

func TestOpenAIForceUpstreamStream_HandlesMissingOrWrongContentType(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, contentType := range []string{"", "application/json"} {
			c, rec := forceUpstreamStreamContext()
			wire := "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":" + forceUpstreamStreamFinal + "}\n\n"
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(wire))}}
			cfg := &config.Config{}
			svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, responseHeaderFilter: compileResponseHeaderFilter(cfg)}
			result, err := svc.Forward(context.Background(), c, forceUpstreamStreamAccount(true, passthrough), []byte(`{"model":"gpt-6.1-sol","input":"test","stream":false}`))
			require.NoError(t, err)
			require.False(t, result.Stream)
			require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
			require.JSONEq(t, gjson.Get(forceUpstreamStreamFinal, "output").Raw, gjson.GetBytes(rec.Body.Bytes(), "output").Raw)
			require.Equal(t, 21, result.Usage.InputTokens)
		}
	}
}

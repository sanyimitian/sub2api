package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type fingerprintTransport struct {
	request *http.Request
	status  int
}

func (transport *fingerprintTransport) DoWithTLS(request *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return transport.respond(request)
}

func (transport *fingerprintTransport) Do(request *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	return transport.respond(request)
}

func (transport *fingerprintTransport) respond(request *http.Request) (*http.Response, error) {
	transport.request = request
	return &http.Response{StatusCode: transport.status, Body: io.NopCloser(strings.NewReader(
		`{"type":"message","content":[{"type":"text","text":"12 34"}],"stop_reason":"end_turn"}`))}, nil
}

func TestFingerprintOpenAIUpstreamFailure(t *testing.T) {
	for _, test := range []struct {
		responses bool
		path      string
		status    int
		reason    string
	}{
		{true, "/v1/responses", 502, "upstream"},
		{true, "/v1/responses", 503, "upstream"},
		{false, "/v1/chat/completions", 503, "upstream"},
		{true, "/v1/responses", 200, "incomplete"},
	} {
		account := &Account{ID: 9, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Extra:       map[string]any{"openai_responses_supported": test.responses},
			Credentials: map[string]any{"api_key": "test-only", "base_url": "https://relay.example"}}
		transport := &fingerprintTransport{status: test.status}
		svc := &AccountTestService{cfg: &config.Config{}, httpUpstream: transport}
		detect, ok := svc.fingerprintConfig(account, "gpt-6.2-astra")
		require.True(t, ok)
		text, code, reason := svc.fingerprintSample(context.Background(), account, detect, "alias", "prompt")
		require.Empty(t, text)
		require.Equal(t, test.status, code)
		require.Equal(t, test.reason, reason)
		require.Equal(t, test.path, transport.request.URL.Path)
		require.Equal(t, "Bearer test-only", transport.request.Header.Get("Authorization"))
		require.Empty(t, transport.request.Header.Get("x-api-key"))
	}
}

func TestFingerprintAnthropicMessages(t *testing.T) {
	for _, test := range []struct {
		base, endpoint string
		bearer         bool
	}{
		{"", "https://api.anthropic.com/v1/messages?beta=true", false},
		{"https://relay.example/anthropic/v1/", "https://relay.example/anthropic/v1/messages?beta=true", true},
		{"https://relay.example/v1/messages", "https://relay.example/v1/messages?beta=true", false},
		{"https://api.cloudflare.com/client/v4/accounts/example/ai", "https://api.cloudflare.com/client/v4/accounts/example/ai/v1/messages", false},
	} {
		account := &Account{ID: 9, Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
			Credentials: map[string]any{"api_key": "test-only", "base_url": test.base}}
		if test.bearer {
			account.Extra = map[string]any{anthropicAPIKeyAuthSchemeExtraKey: AnthropicAPIKeyAuthSchemeAuthorizationBearer}
		}
		transport := &fingerprintTransport{status: 200}
		svc := &AccountTestService{cfg: &config.Config{}, httpUpstream: transport}
		detect, ok := svc.fingerprintConfig(account, "claude-sonnet-4-6")
		require.True(t, ok)
		require.Equal(t, lmfpd.APIMessages, detect.API)
		text, code, reason := svc.fingerprintSample(context.Background(), account, detect, "alias", "prompt")
		require.Equal(t, 200, code, reason)
		require.Empty(t, reason)
		require.Equal(t, "12 34", text)
		req := transport.request
		require.Equal(t, test.endpoint, req.URL.String())
		require.Equal(t, "2023-06-01", req.Header.Get("anthropic-version"))
		require.Equal(t, "text/event-stream", req.Header.Get("Accept"))
		if test.bearer {
			require.Empty(t, req.Header.Get("x-api-key"))
			require.Equal(t, "Bearer test-only", req.Header.Get("Authorization"))
		} else {
			require.Equal(t, "test-only", req.Header.Get("x-api-key"))
			require.Empty(t, req.Header.Get("Authorization"))
		}
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.Equal(t, "claude-sonnet-4-6", gjson.GetBytes(body, "model").String())
		require.Equal(t, "prompt", gjson.GetBytes(body, "messages.0.content").String())
		require.True(t, gjson.GetBytes(body, "stream").Bool())
		transport.status = 502
		text, code, reason = svc.fingerprintSample(context.Background(), account, detect, "alias", "prompt")
		require.Empty(t, text)
		require.Equal(t, 502, code)
		require.Equal(t, "upstream", reason)
	}
}

func TestFingerprintSchedules(t *testing.T) {
	now := time.Date(2026, 12, 24, 8, 41, 12, 0, time.FixedZone("CST", 8*3600))
	for _, test := range []struct {
		expression string
		want       time.Time
	}{
		{" @every 1m ", now.Add(time.Minute)},
		{"@every 720h", now.Add(30 * 24 * time.Hour)},
		{"0 9 * * *", time.Date(2026, 12, 24, 9, 0, 0, 0, now.Location())},
	} {
		plan := FingerprintPlan{CronExpression: test.expression, Enabled: true}
		require.NoError(t, plan.SetSchedule(now))
		require.Equal(t, test.want, *plan.NextRunAt)
		plan.Enabled = false
		require.NoError(t, plan.SetSchedule(now))
		require.Nil(t, plan.NextRunAt)
	}
	for _, expression := range []string{"", "@every 59s", "@every 721h", "@hourly", "0 9 31 2 *", "0 0 9 * * *"} {
		plan := FingerprintPlan{CronExpression: expression}
		require.Error(t, plan.SetSchedule(now), expression)
	}
}

func TestFingerprintVerdicts(t *testing.T) {
	for _, test := range []struct {
		expected   string
		confidence float64
		samples    int
		status     string
		rank       int
	}{
		{"GPT-A", 0.9, 3, "normal", 1},
		{"gpt-b", 0.99, 3, "suspected", 2},
		{"gpt-a", 0.63, 3, "review", 1},
		{"gpt-b", 0.63, 3, "review", 2},
		{"gpt-unknown", 0.999, 3, "review", 0},
		{"gpt-a", 0.99, 2, "failed", 0},
	} {
		run := FingerprintRun{Expected: test.expected}
		run.classify(&lmfpd.Analysis{
			Decision: "scored", UsedOutputs: test.samples,
			ProbabilityStatus: "reference_calibrated", Probability: &test.confidence,
			Results: []lmfpd.AnalysisResult{{Model: "gpt-a"}, {Model: "gpt-b"}},
		})
		require.Equal(t, test.status, run.Status)
		require.Equal(t, test.rank, run.ExpectedRank)
	}
}

func TestFingerprintClaudeVersions(t *testing.T) {
	confidence := 0.97
	for _, test := range []struct{ expected, status string }{
		{"claude-sonnet-4-6", "normal"},
		{"claude-sonnet-4.6", "normal"},
		{"Claude-Sonnet-4-6-20261201", "normal"},
		{"claude-opus-4-6", "suspected"},
		{"claude-sonnet-4-5", "review"},
		{"claude-sonnet-4-6-special", "review"},
	} {
		run := FingerprintRun{Expected: test.expected}
		run.classify(&lmfpd.Analysis{
			Decision: "scored", UsedOutputs: 3, ProbabilityStatus: "reference_calibrated", Probability: &confidence,
			Results: []lmfpd.AnalysisResult{{Model: "claude-sonnet-4.6"}, {Model: "claude-opus-4.6"}},
		})
		require.Equal(t, test.status, run.Status, test.expected)
	}
}

func TestFingerprintAnthropicResponses(t *testing.T) {
	const start = `data: {"type":"content_block_start","content_block":{"type":"text","text":"12 "}}
data: {"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"ignored"}}
data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"34"}}
`
	const end = `data: {"type":"message_stop"}`
	for _, test := range []struct{ body, want string }{
		{`{"stop_reason":"end_turn","content":[{"type":"thinking","thinking":"ignore"},{"type":"text","text":"12 34"}]}`, "12 34"},
		{`{"stop_reason":"max_tokens","content":[{"type":"text","text":"partial"}]}`, ""},
		{start + end, "12 34"},
		{start + `data: {"type":"message_delta","delta":{"stop_reason":"max_tokens"}}` + "\n" + end, ""},
		{start + `data: {"type":"error"}` + "\n" + end, ""},
		{start + "data: [DONE]", ""},
		{start, ""},
	} {
		require.Equal(t, test.want, anthropicFingerprintText([]byte(test.body)))
	}
}

func TestFingerprintResponses(t *testing.T) {
	for _, test := range []struct{ body, want string }{
		{`{"choices":[{"message":{"content":"23 12"}}]}`, "23 12"},
		{`{"output":[{"type":"reasoning","text":"ignore"},{"type":"message","content":[{"type":"output_text","text":"12 34"}]}]}`, "12 34"},
		{`data: {"type":"response.output_text.delta","delta":"12 "}
data: {"type":"response.output_text.delta","delta":"34"}
data: {"type":"response.completed","response":{"output_text":"12 34"}}`, "12 34"},
		{`data: {"choices":[{"delta":{"content":"42"}}]}
data: [DONE]`, "42"},
		{`data: {"choices":[{"delta":{"content":"42"}}]}`, ""},
		{`data: {"type":"response.output_text.delta","delta":"12 "}
data: {"type":"response.incomplete"}
data: [DONE]`, ""},
		{`{"status":"incomplete","output_text":"12"}`, ""},
	} {
		require.Equal(t, test.want, fingerprintText([]byte(test.body)))
	}
}

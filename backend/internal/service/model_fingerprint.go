package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/tidwall/gjson"
)

type FingerprintCandidate struct {
	Model       string   `json:"model"`
	Probability *float64 `json:"probability"`
}

type FingerprintRun struct {
	ID            string                 `json:"id"`
	PlanID        int64                  `json:"plan_id,omitempty"`
	Scheduled     bool                   `json:"scheduled,omitempty"`
	Remaining     int                    `json:"remaining,omitempty"`
	AccountID     int64                  `json:"account_id"`
	AccountName   string                 `json:"account_name"`
	Platform      string                 `json:"platform,omitempty"`
	Model         string                 `json:"model"`
	UpstreamModel string                 `json:"upstream_model"`
	Expected      string                 `json:"expected"`
	StartedAt     time.Time              `json:"started_at"`
	DurationMS    int64                  `json:"duration_ms"`
	Status        string                 `json:"status"`
	Reason        string                 `json:"reason,omitempty"`
	HTTPStatus    int                    `json:"http_status,omitempty"`
	Completed     int                    `json:"completed"`
	Bank          string                 `json:"bank,omitempty"`
	ExpectedRank  int                    `json:"expected_rank"`
	Candidates    []FingerprintCandidate `json:"candidates,omitempty"`
}

var fingerprintClaudeVersion = regexp.MustCompile(`^(claude-[a-z]+-[0-9]+)(?:[-.]([0-9]{1,2}))?(?:-[0-9]{8})?$`)

func fingerprintModelName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	match := fingerprintClaudeVersion.FindStringSubmatch(name)
	if match == nil {
		return name
	}
	if match[2] == "" {
		return match[1]
	}
	return match[1] + "." + match[2]
}

func (run *FingerprintRun) classify(result *lmfpd.Analysis) {
	run.Status, run.Reason = "failed", "samples"
	if result == nil || result.Decision != "scored" || result.UsedOutputs != 3 || len(result.Results) == 0 {
		return
	}
	expected := fingerprintModelName(run.Expected)
	for index, candidate := range result.Results {
		if run.ExpectedRank == 0 && (fingerprintModelName(candidate.Model) == expected || fingerprintModelName(candidate.DisplayName) == expected) {
			run.ExpectedRank = index + 1
		}
		if index < 5 {
			run.Candidates = append(run.Candidates, FingerprintCandidate{candidate.Model, candidate.Probability})
		}
	}
	run.Status, run.Reason = "review", ""
	switch {
	case run.ExpectedRank == 0:
		run.Reason = "unknown"
	case result.Probability == nil || result.ProbabilityStatus != "reference_calibrated" || *result.Probability < 0.9:
		run.Reason = "confidence"
	case run.ExpectedRank == 1:
		run.Status = "normal"
	default:
		run.Status = "suspected"
	}
}

func (s *AccountTestService) fingerprintConfig(account *Account, model string) (lmfpd.DetectConfig, bool) {
	config := lmfpd.DetectConfig{Model: model}
	if account == nil || account.Type != AccountTypeAPIKey || account.IsCredentialShadow() {
		return config, false
	}
	switch account.Platform {
	case PlatformAnthropic:
		base, err := s.validateUpstreamBaseURL(account.GetBaseURL())
		if err != nil {
			return config, false
		}
		base = strings.TrimSuffix(strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1/messages"), "/v1")
		config.API = lmfpd.APIMessages
		config.APIKey = account.GetCredential("api_key")
		config.BaseURL = buildAnthropicMessagesURL(base)
	case PlatformOpenAI:
		base, err := s.validateUpstreamBaseURL(account.GetOpenAIBaseURL())
		if err != nil {
			return config, false
		}
		config.APIKey = account.GetOpenAIProtocolAPIKey()
		config.API = lmfpd.APIChatCompletions
		config.BaseURL = buildOpenAIChatCompletionsURL(base)
		if openai_compat.ShouldUseResponsesAPI(account.Extra) {
			config.API = lmfpd.APIResponses
			config.BaseURL = buildOpenAIResponsesURLForPlatform(account.Platform, base)
		}
	default:
		return config, false
	}
	return config, config.APIKey != ""
}

func (s *AccountTestService) RunFingerprint(ctx context.Context, account *Account, run *FingerprintRun, cache string, progress func(int)) {
	run.Status, run.Reason = "failed", "account"
	config, ok := s.fingerprintConfig(account, run.UpstreamModel)
	if !ok {
		return
	}
	loadCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	detector, err := lmfpd.Load(loadCtx, lmfpd.LoadOptions{Cache: cache})
	cancel()
	if err != nil {
		run.Reason = "bank"
		return
	}
	run.Bank = detector.BuiltAt()
	challenges, err := lmfpd.GenerateChallenges(3)
	if err != nil {
		run.Reason = "samples"
		return
	}
	outputs := make([]lmfpd.Output, 0, len(challenges))
	for _, challenge := range challenges {
		if ctx.Err() != nil {
			return
		}
		sampleCtx, stop := context.WithTimeout(ctx, 3*time.Minute)
		text, status, reason := s.fingerprintSample(sampleCtx, account, config, run.Model, challenge.Prompt)
		if sampleCtx.Err() == context.DeadlineExceeded {
			reason = "timeout"
		}
		stop()
		if text == "" {
			run.Reason, run.HTTPStatus = reason, status
			return
		}
		outputs = append(outputs, lmfpd.Output{Text: text, ExpectedCount: challenge.ExpectedCount})
		run.Completed = len(outputs)
		progress(run.Completed)
	}
	analysis, err := detector.Analyze(outputs, false)
	if err != nil {
		run.Reason = "samples"
		return
	}
	run.classify(analysis)
}

func (s *AccountTestService) fingerprintSample(ctx context.Context, account *Account, config lmfpd.DetectConfig, requestModel, prompt string) (string, int, string) {
	endpoint := config.BaseURL
	if config.API == lmfpd.APIMessages {
		config.BaseURL = strings.TrimSuffix(endpoint, "?beta=true")
	} else {
		ctx = WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI)
	}
	sample, err := lmfpd.BuildRequest(config, prompt)
	if err != nil {
		return "", 0, "request"
	}
	body, err := json.Marshal(sample.Body)
	if err != nil {
		return "", 0, "request"
	}
	if config.API != lmfpd.APIMessages {
		endpoint = sample.URL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", 0, "request"
	}
	proxy := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxy = account.Proxy.URL()
	}
	var resp *http.Response
	if config.API == lmfpd.APIMessages {
		req.Header.Set("Accept", sample.Headers["Accept"])
		if err := s.applyClaudeAccountTestHeaders(req, account, config.APIKey, requestModel); err != nil {
			return "", 0, "request"
		}
		resp, err = s.httpUpstream.DoWithTLS(req, proxy, account.ID, account.Concurrency, s.tlsFPProfileService.ResolveTLSProfile(account))
	} else {
		for key, value := range sample.Headers {
			req.Header.Set(key, value)
		}
		account.ApplyHeaderOverrides(ctx, req.Header)
		resp, err = s.doOpenAIAccountTestUpstream(req, proxy, account, config.API == lmfpd.APIResponses)
	}
	if err != nil {
		return "", 0, "connection"
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", resp.StatusCode, "upstream"
	}
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit {
		return "", resp.StatusCode, "incomplete"
	}
	var text string
	if config.API == lmfpd.APIMessages {
		text = anthropicFingerprintText(data)
	} else {
		text = fingerprintText(data)
	}
	if strings.TrimSpace(text) == "" {
		return "", resp.StatusCode, "incomplete"
	}
	return text, resp.StatusCode, ""
}

func anthropicFingerprintText(data []byte) string {
	if gjson.ValidBytes(data) {
		message := gjson.ParseBytes(data)
		if message.Get("error").Exists() || !fingerprintStopReason(message.Get("stop_reason").String()) {
			return ""
		}
		return extractAnthropicMonitorText(data)
	}
	var text strings.Builder
	complete := false
	for line := range bytes.Lines(data) {
		payload, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:"))
		if !ok {
			continue
		}
		payload = bytes.TrimSpace(payload)
		if bytes.Equal(payload, []byte("[DONE]")) {
			continue
		}
		if !gjson.ValidBytes(payload) {
			return ""
		}
		event := gjson.ParseBytes(payload)
		switch event.Get("type").String() {
		case "error":
			return ""
		case "content_block_start":
			if event.Get("content_block.type").String() == "text" {
				text.WriteString(event.Get("content_block.text").String())
			}
		case "content_block_delta":
			if event.Get("delta.type").String() == "text_delta" {
				text.WriteString(event.Get("delta.text").String())
			}
		case "message_delta":
			if !fingerprintStopReason(event.Get("delta.stop_reason").String()) {
				return ""
			}
		case "message_stop":
			complete = true
		}
	}
	if !complete {
		return ""
	}
	return text.String()
}

func fingerprintStopReason(reason string) bool {
	return reason == "" || reason == "end_turn" || reason == "stop_sequence"
}

func fingerprintText(data []byte) string {
	if gjson.ValidBytes(data) {
		if gjson.GetBytes(data, "status").String() == "incomplete" || gjson.GetBytes(data, "choices.0.finish_reason").String() == "length" {
			return ""
		}
		if text := gjson.GetBytes(data, "choices.0.message.content").String(); text != "" {
			return text
		}
		return extractOpenAIResponsesText(data)
	}
	var text strings.Builder
	complete := false
	for line := range bytes.Lines(data) {
		payload, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:"))
		if !ok {
			continue
		}
		payload = bytes.TrimSpace(payload)
		if bytes.Equal(payload, []byte("[DONE]")) {
			complete = true
			continue
		}
		event := gjson.ParseBytes(payload)
		switch event.Get("type").String() {
		case "error", "response.failed", "response.incomplete":
			return ""
		case "response.output_text.delta":
			text.WriteString(event.Get("delta").String())
		case "response.completed":
			complete = true
			if text.Len() == 0 {
				text.WriteString(extractOpenAIResponsesText([]byte(event.Get("response").Raw)))
			}
		default:
			if event.Get("error").Exists() || event.Get("choices.0.finish_reason").String() == "length" {
				return ""
			}
			if event.Get("choices.0.finish_reason").String() == "stop" {
				complete = true
			}
			text.WriteString(event.Get("choices.0.delta.content").String())
		}
	}
	if !complete {
		return ""
	}
	return text.String()
}

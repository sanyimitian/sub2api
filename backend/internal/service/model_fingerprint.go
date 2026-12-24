package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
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

func (run *FingerprintRun) classify(result *lmfpd.Analysis) {
	run.Status, run.Reason = "failed", "samples"
	if result == nil || result.Decision != "scored" || result.UsedOutputs != 3 || len(result.Results) == 0 {
		return
	}
	for index, candidate := range result.Results {
		if strings.EqualFold(candidate.Model, run.Expected) || strings.EqualFold(candidate.DisplayName, run.Expected) {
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

func (s *AccountTestService) RunFingerprint(ctx context.Context, account *Account, run *FingerprintRun, cache string, progress func(int)) {
	run.Status, run.Reason = "failed", "account"
	credential := account
	if account.IsCredentialShadow() {
		resolved, err := resolveCredentialAccount(ctx, s.accountRepo, account)
		if err != nil || resolved == nil {
			return
		}
		credential = resolved
	}
	if !credential.IsOpenAIApiKey() || credential.GetOpenAIProtocolAPIKey() == "" {
		return
	}
	base, err := s.validateUpstreamBaseURL(credential.GetOpenAIBaseURL())
	if err != nil {
		return
	}
	config := lmfpd.DetectConfig{
		API: lmfpd.APIChatCompletions, BaseURL: buildOpenAIChatCompletionsURL(base),
		APIKey: credential.GetOpenAIProtocolAPIKey(), Model: run.UpstreamModel,
	}
	if openai_compat.ShouldUseResponsesAPI(account.Extra) {
		config.API = lmfpd.APIResponses
		config.BaseURL = buildOpenAIResponsesURLForPlatform(credential.Platform, base)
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
		text, status := s.fingerprintSample(sampleCtx, account, credential, config, challenge.Prompt)
		stop()
		if text == "" {
			run.Reason, run.HTTPStatus = "upstream", status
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

func (s *AccountTestService) fingerprintSample(ctx context.Context, account, credential *Account, config lmfpd.DetectConfig, prompt string) (string, int) {
	sample, err := lmfpd.BuildRequest(config, prompt)
	if err != nil {
		return "", 0
	}
	body, err := json.Marshal(sample.Body)
	if err != nil {
		return "", 0
	}
	req, err := http.NewRequestWithContext(WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI), http.MethodPost, sample.URL, bytes.NewReader(body))
	if err != nil {
		return "", 0
	}
	for key, value := range sample.Headers {
		req.Header.Set(key, value)
	}
	credential.ApplyHeaderOverrides(ctx, req.Header)
	proxy := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxy = account.Proxy.URL()
	}
	resp, err := s.doOpenAIAccountTestUpstream(req, proxy, account, config.API == lmfpd.APIResponses)
	if err != nil {
		return "", 0
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", resp.StatusCode
	}
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit {
		return "", 0
	}
	return fingerprintText(data), resp.StatusCode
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

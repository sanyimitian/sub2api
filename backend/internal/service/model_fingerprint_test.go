package service

import (
	"testing"
	"time"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/stretchr/testify/require"
)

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

//go:build unit

package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type benchmarkTargetStub struct {
	calls int
	ids   []int64
	err   error
}

func (s *benchmarkTargetStub) ExistingGroupIDs(context.Context) ([]int64, error) {
	return s.ids, s.err
}
func (*benchmarkTargetStub) Groups(context.Context, int64) ([]service.BenchmarkGroupOption, error) {
	return []service.BenchmarkGroupOption{{ID: 4, Name: "Premium"}}, nil
}
func (*benchmarkTargetStub) Models(context.Context, int64, int64) ([]string, error) {
	return []string{"model-a"}, nil
}
func (s *benchmarkTargetStub) Target(_ context.Context, userID, groupID int64, model, effort string) (*service.BenchmarkGroupTarget, error) {
	s.calls++
	return &service.BenchmarkGroupTarget{GroupID: groupID, GroupName: "Trusted group", BaseURL: "https://local.example/v1", APIKey: "server-only-secret", Model: model, Effort: effort}, nil
}
func TestModelBenchmarkGroupScheduleResolvesTargetOnServer(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var received map[string]any
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/schedules", r.URL.Path)
		require.NoError(t, json.NewDecoder(r.Body).Decode(&received))
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"schedule","group_name":"Trusted group"}`))
	}))
	defer worker.Close()
	t.Setenv("MODEL_BENCHMARK_WORKER_URL", worker.URL)
	t.Setenv("MODEL_BENCHMARK_WORKER_TOKEN", "worker-secret")
	h := NewModelBenchmarkHandler()
	svc := &benchmarkTargetStub{}
	h.groups = svc
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
	})
	router.POST("/schedules", h.Schedules)
	base := `{"group_id":4,"model":"model-a","name":"Daily","cron_expression":"@every 1h","enabled":true,"public_results":true}`
	for _, field := range []string{`"base_url":"https://attacker.example"`, `"api_key":"browser-key"`, `"group_name":"fake"`, `"owner_user_id":999`, `"request_mode":"unknown"`} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("POST", "/schedules", strings.NewReader(strings.TrimSuffix(base, "}")+","+field+"}")))
		require.Equal(t, 400, w.Code)
	}
	require.Zero(t, svc.calls)
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/schedules", strings.NewReader(base))
	req.Host = "attacker.example"
	router.ServeHTTP(w, req)
	require.Equal(t, 201, w.Code, w.Body.String())
	require.Equal(t, "https://local.example/v1", received["base_url"])
	require.Equal(t, "server-only-secret", received["api_key"])
	require.Equal(t, "medium", received["effort"])
	require.Equal(t, "Trusted group", received["group_name"])
	require.NotContains(t, w.Body.String(), "secret")
	require.Equal(t, "responses", received["evaluation_mode"])
	require.Equal(t, "auto", received["request_mode"])
	for _, mode := range []string{"stream", "non_stream", "auto"} {
		w = httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("POST", "/schedules", strings.NewReader(strings.TrimSuffix(base, "}")+`,"request_mode":"`+mode+`"}`)))
		require.Equal(t, 201, w.Code, w.Body.String())
		require.Equal(t, mode, received["request_mode"])
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("POST", "/schedules", strings.NewReader(strings.TrimSuffix(base, "}")+`,"evaluation_mode":"claude_code"}`)))
	require.Equal(t, 201, w.Code, w.Body.String())
	require.Equal(t, "claude_code", received["evaluation_mode"])
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("POST", "/schedules", strings.NewReader(strings.TrimSuffix(base, "}")+`,"evaluation_mode":"gemini"}`)))
	require.Equal(t, 201, w.Code, w.Body.String())
	require.Equal(t, "gemini", received["evaluation_mode"])
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("POST", "/schedules", strings.NewReader(strings.TrimSuffix(base, "}")+`,"evaluation_mode":"shell"}`)))
	require.Equal(t, 400, w.Code)
}

func TestModelBenchmarkPublicRequestMode(t *testing.T) {
	for _, mode := range []string{"", "auto", "stream", "non_stream", "unknown"} {
		fixture := benchmarkPublicFixture()
		fixture["items"].([]any)[0].(map[string]any)["request_mode"] = mode
		body, err := json.Marshal(fixture)
		require.NoError(t, err)
		feed, err := decodeBenchmarkPublicFeed(body)
		if mode == "unknown" {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, mode, feed.Items[0].RequestMode)
	}
}

func TestModelBenchmarkPublicEvaluationMode(t *testing.T) {
	for _, mode := range []string{"", "responses", "claude_code", "gemini", "unknown"} {
		fixture := benchmarkPublicFixture()
		fixture["items"].([]any)[0].(map[string]any)["evaluation_mode"] = mode
		body, err := json.Marshal(fixture)
		require.NoError(t, err)
		feed, err := decodeBenchmarkPublicFeed(body)
		if mode == "unknown" {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		if mode == "" {
			mode = "responses"
		}
		require.Equal(t, mode, feed.Items[0].EvaluationMode)
	}
}

func TestModelBenchmarkGroupFiltersAreSetByTheOwningSite(t *testing.T) {
	const header = "X-Sub2API-Benchmark-Group-IDs"
	received := make(chan string, 1)
	router, h := benchmarkPublicTestRouter(t, func(w http.ResponseWriter, r *http.Request) {
		received <- r.Header.Get(header)
		_ = json.NewEncoder(w).Encode(benchmarkPublicFixture())
	})
	groups := &benchmarkTargetStub{ids: []int64{5, 9}}
	h.groups = groups
	router.GET("/showcase", h.Showcase)
	router.GET("/results", h.Results)
	router.GET("/from-site", func(c *gin.Context) { h.forward(c, "/sites/"+strings.Repeat("a", 32)+"/showcase?cursor=abc") })
	router.GET("/runs", h.List)
	request := func(path string) int {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set(header, "[42]")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}
	for _, path := range []string{"/showcase", "/from-site", "/results", "/public-results"} {
		require.Equal(t, http.StatusOK, request(path))
		require.Equal(t, "[5,9]", <-received)
	}
	require.Equal(t, http.StatusOK, request("/runs"))
	require.Empty(t, <-received)
	groups.ids = nil
	require.Equal(t, http.StatusOK, request("/showcase"))
	require.Equal(t, "[]", <-received)
	groups.err = context.DeadlineExceeded
	require.Equal(t, http.StatusServiceUnavailable, request("/showcase"))
	require.Equal(t, http.StatusServiceUnavailable, request("/public-results"))
	require.Empty(t, received)
}

func TestModelBenchmarkGroupFilterFitsWorkerHeaderLines(t *testing.T) {
	ids := make([]int64, 10000)
	for i := range ids {
		ids[i] = 9007199254740991 - int64(i)
	}
	h := &ModelBenchmarkHandler{groups: &benchmarkTargetStub{ids: ids}}
	req := httptest.NewRequest(http.MethodGet, "/showcase", nil)
	require.NoError(t, h.setResultGroups(req))
	var all []int64
	const header = "X-Sub2API-Benchmark-Group-IDs"
	for _, line := range req.Header.Values(header) {
		require.Less(t, len(header)+len(line)+4, 65536)
		var batch []int64
		require.NoError(t, json.Unmarshal([]byte(line), &batch))
		all = append(all, batch...)
	}
	require.Equal(t, ids, all)
}

func TestModelBenchmarkGroupPublicFeedHidesURL(t *testing.T) {
	fixture := benchmarkPublicFixture()
	item := fixture["items"].([]any)[0].(map[string]any)
	item["group_id"], item["group_name"], item["base_url"] = 4, "Premium", "https://local.example/v1"
	body, err := json.Marshal(fixture)
	require.NoError(t, err)
	feed, err := decodeBenchmarkPublicFeed(body)
	require.NoError(t, err)
	require.Empty(t, feed.Items[0].BaseURL)
	require.Equal(t, "Premium", feed.Items[0].GroupName)
	for _, bad := range []any{-1, true, "4"} {
		item["group_id"] = bad
		body, _ = json.Marshal(fixture)
		_, err = decodeBenchmarkPublicFeed(body)
		require.Error(t, err)
	}
}

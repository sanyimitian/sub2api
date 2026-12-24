package admin

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func fingerprintPlanRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "account_id", "name", "model", "expected", "cron_expression",
		"enabled", "next_run_at", "last_run_at", "last_status", "running", "platform"})
}

func TestFingerprintTargetsLimitPlatformsAndCredentials(t *testing.T) {
	accounts := &stubAdminService{accounts: []service.Account{
		{ID: 1, Name: "claude", Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey, Credentials: map[string]any{
			"api_key": "not-for-client", "model_mapping": map[string]any{"claude-a": "private-mapping", "claude-*": "*"},
		}},
		{ID: 2, Name: "gpt", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey},
		{ID: 3, Name: "oauth", Platform: service.PlatformAnthropic, Type: service.AccountTypeOAuth},
		{ID: 4, Name: "other", Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey},
	}}
	handler := FingerprintHandler{accounts: &AccountHandler{adminService: accounts}}
	router := gin.New()
	router.GET("/targets", handler.Targets)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest("GET", "/targets", nil))
	require.Equal(t, 200, rec.Code)
	body := rec.Body.String()
	require.Contains(t, body, `"platform":"anthropic"`)
	require.Contains(t, body, `"platform":"openai"`)
	require.Contains(t, body, `"models":["claude-a"]`)
	for _, forbidden := range []string{"not-for-client", "private-mapping", "oauth", "other", "claude-*"} {
		require.NotContains(t, body, forbidden)
	}
	require.True(t, supportsFingerprint(&accounts.accounts[0], "claude-a"))
	require.False(t, supportsFingerprint(&accounts.accounts[0], "gpt-a"))
	require.False(t, supportsFingerprint(&accounts.accounts[2], "claude-a"))
	require.False(t, supportsFingerprint(&accounts.accounts[3], "claude-a"))
}

func TestFingerprintPlanRequests(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	accounts := &availableModelsAdminService{account: service.Account{
		ID: 42, Type: service.AccountTypeAPIKey, Platform: service.PlatformOpenAI,
	}}
	handler := FingerprintHandler{accounts: &AccountHandler{adminService: accounts}, plans: service.NewFingerprintPlans(db, nil)}
	router := gin.New()
	router.POST("/plans", handler.SavePlan)
	router.PUT("/plans/:id", handler.SavePlan)
	router.DELETE("/plans/:id", handler.DeletePlan)
	router.POST("/plans/:id/run", handler.RunPlan)
	request := func(method, path, body string, status int) {
		t.Helper()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		require.Equal(t, status, rec.Code, rec.Body.String())
	}
	body := `{"account_id":42,"model":" gpt-a ","cron_expression":"@every 2h","enabled":true}`
	for _, invalid := range []string{
		strings.Replace(body, "2h", "20s", 1),
		strings.Replace(body, "gpt-a", "*", 1),
		strings.Replace(body, "gpt-a", strings.Repeat("x", 201), 1),
		strings.Replace(body, "true", "null", 1),
	} {
		request("POST", "/plans", invalid, 400)
	}
	request("POST", "/plans/0/run", "", 400)
	mock.ExpectQuery("INSERT INTO model_fingerprint_plans").
		WithArgs(42, "gpt-a", "gpt-a", "@every 2h", true, sqlmock.AnyArg()).
		WillReturnRows(fingerprintPlanRows().AddRow(7, 42, "Account", "gpt-a", "gpt-a", "@every 2h", true, time.Now(), nil, "", false, service.PlatformOpenAI))
	request("POST", "/plans", body, 200)
	mock.ExpectQuery("INSERT INTO model_fingerprint_plans").WillReturnRows(fingerprintPlanRows())
	request("POST", "/plans", body, 409)
	batch := `{"account_id":42,"models":[{"model":" gpt-a "},{"model":"gpt-b","expected":"base"}],"cron_expression":"@every 2h","enabled":true}`
	request("PUT", "/plans/7", batch, 400)
	request("POST", "/plans", strings.Replace(batch, "gpt-b", "gpt-a", 1), 400)
	request("POST", "/plans", strings.Replace(batch, "gpt-b", strings.Repeat("b", 201), 1), 400)
	request("POST", "/plans", strings.Replace(batch, "gpt-b", " ", 1), 400)
	for _, duplicate := range []bool{false, true} {
		mock.ExpectBegin()
		mock.ExpectQuery("INSERT INTO model_fingerprint_plans").
			WithArgs(42, "gpt-a", "gpt-a", "@every 2h", true, sqlmock.AnyArg()).
			WillReturnRows(fingerprintPlanRows().AddRow(7, 42, "Account", "gpt-a", "gpt-a", "@every 2h", true, time.Now(), nil, "", false, service.PlatformOpenAI))
		second := mock.ExpectQuery("INSERT INTO model_fingerprint_plans").
			WithArgs(42, "gpt-b", "base", "@every 2h", true, sqlmock.AnyArg())
		if duplicate {
			second.WillReturnRows(fingerprintPlanRows())
			mock.ExpectRollback()
			request("POST", "/plans", batch, 409)
		} else {
			second.WillReturnRows(fingerprintPlanRows().AddRow(8, 42, "Account", "gpt-b", "base", "@every 2h", true, time.Now(), nil, "", false, service.PlatformOpenAI))
			mock.ExpectCommit()
			request("POST", "/plans", batch, 200)
		}
	}
	mock.ExpectQuery("UPDATE model_fingerprint_plans").
		WithArgs(42, "gpt-a", "gpt-a", "@every 2h", false, nil, 7).
		WillReturnRows(fingerprintPlanRows().AddRow(7, 42, "Account", "gpt-a", "gpt-a", "@every 2h", false, nil, nil, "", false, service.PlatformOpenAI))
	request("PUT", "/plans/7", strings.Replace(body, "true", "false", 1), 200)
	mock.ExpectQuery("DELETE FROM model_fingerprint_plans").WithArgs(7).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	request("DELETE", "/plans/7", "", 200)
	require.NoError(t, mock.ExpectationsWereMet())
}

type fingerprintLease struct {
	owner string
}

func (lease *fingerprintLease) TryAcquireLeaderLock(_ context.Context, _, owner string, _ time.Duration) (bool, error) {
	if lease.owner != "" {
		return false, nil
	}
	lease.owner = owner
	return true, nil
}

func (lease *fingerprintLease) ReleaseLeaderLock(_ context.Context, _, owner string) error {
	if owner == lease.owner {
		lease.owner = ""
	}
	return nil
}

func TestFingerprintDeleteModel(t *testing.T) {
	const path = "/models?account_id=42&model=vendor%2Falias%2B1"
	for _, test := range []struct {
		name   string
		status int
	}{
		{"schedule and history", 200},
		{"history only", 200},
		{"schedule only", 200},
		{"queued", 200},
		{"active", 409},
		{"peer", 409},
		{"running schedule", 409},
		{"write failure", 500},
		{"commit failure", 500},
	} {
		t.Run(test.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			lease := &fingerprintLease{}
			h := FingerprintHandler{plans: service.NewFingerprintPlans(db, lease), dir: t.TempDir()}
			target := service.FingerprintRun{AccountID: 42, Model: "vendor/alias+1", StartedAt: time.Now().UTC()}
			scheduled := target
			scheduled.PlanID, scheduled.Scheduled, scheduled.Expected = 7, true, "previous"
			otherModel, otherAccount := target, target
			otherModel.Model = "other"
			otherAccount.AccountID = 43
			keep := []service.FingerprintRun{otherModel, otherAccount}
			h.history = []service.FingerprintRun{scheduled, otherModel, target, otherAccount}
			if test.name == "schedule only" {
				h.history = nil
			} else {
				h.saveHistory()
				require.False(t, h.unsaved)
			}
			before := h.history
			switch test.name {
			case "active":
				h.current = &target
			case "peer":
				lease.owner = "peer"
			case "queued":
				lease.owner = "local"
				h.current = &service.FingerprintRun{AccountID: 42, Model: "first", Remaining: 2}
				h.pending = []service.FingerprintRun{target, otherModel}
			case "write failure":
				require.NoError(t, os.Mkdir(filepath.Join(h.dir, "history.json.tmp"), 0700))
			}
			if test.name != "active" && test.name != "peer" {
				mock.ExpectBegin()
				rows := sqlmock.NewRows([]string{"running"})
				if test.name != "history only" {
					rows.AddRow(test.name == "running schedule")
				}
				mock.ExpectQuery(`DELETE FROM model_fingerprint_plans WHERE account_id=\$1 AND model=\$2 RETURNING`).
					WithArgs(target.AccountID, target.Model).WillReturnRows(rows)
				switch test.name {
				case "running schedule", "write failure":
					mock.ExpectRollback()
				case "commit failure":
					mock.ExpectCommit().WillReturnError(errors.New("commit failed"))
				default:
					mock.ExpectCommit()
				}
			}
			router := gin.New()
			router.DELETE("/models", h.DeleteModel)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest("DELETE", path, nil))
			require.Equal(t, test.status, rec.Code, rec.Body.String())
			require.NoError(t, mock.ExpectationsWereMet())
			reloaded := FingerprintHandler{dir: h.dir}
			require.NoError(t, reloaded.loadHistory())
			switch {
			case test.status != 200:
				require.Equal(t, before, reloaded.history)
			case test.name == "schedule only":
				require.Empty(t, reloaded.history)
			default:
				require.Equal(t, keep, reloaded.history)
			}
			require.Equal(t, reloaded.history, h.history)
			switch test.name {
			case "queued":
				require.Equal(t, "local", lease.owner)
				require.Equal(t, 1, h.current.Remaining)
				require.Equal(t, []service.FingerprintRun{otherModel}, h.pending)
			case "peer":
				require.Equal(t, "peer", lease.owner)
			default:
				require.Empty(t, lease.owner)
			}
		})
	}
}

func TestFingerprintDeleteModelRequiresExactTarget(t *testing.T) {
	handler := FingerprintHandler{}
	router := gin.New()
	router.DELETE("/models", handler.DeleteModel)
	for _, query := range []string{
		"account_id=0&model=alias", "model=alias", "account_id=42", "account_id=42&model=+",
		"account_id=42&model=gpt-*", "account_id=42&model=" + strings.Repeat("a", 201),
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest("DELETE", "/models?"+query, nil))
		require.Equal(t, 400, rec.Code, query)
	}
}

func TestFingerprintDuePlanRunsWithAccountSchedulingOffAndAdvancesAfterFailure(t *testing.T) {
	for _, platform := range []string{service.PlatformOpenAI, service.PlatformAnthropic} {
		for _, status := range []string{service.StatusActive, "inactive", service.StatusDisabled} {
			t.Run(platform+"/"+status, func(t *testing.T) { testFingerprintDuePlan(t, platform, status) })
		}
	}
}

func testFingerprintDuePlan(t *testing.T, platform, status string) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	lease := &fingerprintLease{owner: "peer"}
	accounts := &availableModelsAdminService{account: service.Account{
		ID: 42, Type: service.AccountTypeAPIKey, Platform: platform, Status: status, Schedulable: false,
		Credentials: map[string]any{"model_mapping": map[string]any{"alias": "upstream-model"}},
	}}
	handler := FingerprintHandler{accounts: &AccountHandler{adminService: accounts, accountTestService: &service.AccountTestService{}},
		plans: service.NewFingerprintPlans(db, lease), dir: t.TempDir()}
	due := func(value bool) {
		mock.ExpectQuery("SELECT EXISTS").WillReturnRows(sqlmock.NewRows([]string{"due"}).AddRow(value))
	}
	due(true)
	handler.runDue()
	require.Nil(t, handler.current)
	require.Equal(t, "peer", lease.owner)
	lease.owner = ""
	due(true)
	mock.ExpectQuery("UPDATE model_fingerprint_plans p SET run_id=.*FOR UPDATE OF due SKIP LOCKED").
		WillReturnRows(fingerprintPlanRows().AddRow(7, 42, "Account", "alias", "alias", "@every 1h", true, time.Now(), nil, "", true, platform))
	mock.ExpectExec("UPDATE model_fingerprint_plans SET last_run_at").
		WithArgs(7, sqlmock.AnyArg(), sqlmock.AnyArg(), "failed", true, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	due(false)
	handler.runDue()
	handler.workers.Wait()
	require.Empty(t, lease.owner)
	require.Nil(t, handler.current)
	require.Len(t, handler.history, 1)
	require.True(t, handler.history[0].Scheduled)
	require.Equal(t, platform, handler.history[0].Platform)
	require.EqualValues(t, 7, handler.history[0].PlanID)
	require.Equal(t, "upstream-model", handler.history[0].UpstreamModel)
	// The empty test service stops at configuration validation, before loading the reference bank.
	require.Equal(t, "account", handler.history[0].Reason)
	require.NoError(t, mock.ExpectationsWereMet())
	handler.StopScheduler()
	_, err = handler.launch(context.Background(), nil, service.FingerprintRun{Scheduled: true})
	require.ErrorIs(t, err, errFingerprintBusy)
}

func TestFingerprintManualBatchRunsInOrderAndReleasesLease(t *testing.T) {
	for _, platform := range []string{service.PlatformOpenAI, service.PlatformAnthropic} {
		t.Run(platform, func(t *testing.T) { testFingerprintManualBatch(t, platform) })
	}
}

func testFingerprintManualBatch(t *testing.T, platform string) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	lease := &fingerprintLease{}
	accounts := &availableModelsAdminService{account: service.Account{
		ID: 42, Type: service.AccountTypeAPIKey, Platform: platform,
	}}
	handler := FingerprintHandler{accounts: &AccountHandler{adminService: accounts, accountTestService: &service.AccountTestService{}},
		plans: service.NewFingerprintPlans(db, lease), dir: t.TempDir()}
	mock.ExpectQuery("SELECT EXISTS").WillReturnRows(sqlmock.NewRows([]string{"due"}).AddRow(false))
	router := gin.New()
	router.POST("/runs", handler.Start)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest("POST", "/runs", strings.NewReader(
		`{"account_id":42,"models":[{"model":"alpha"},{"model":"beta","expected":"base"}]}`)))
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"remaining":1`)
	handler.workers.Wait()
	require.Empty(t, lease.owner)
	require.Nil(t, handler.current)
	require.Len(t, handler.history, 2)
	require.Equal(t, platform, handler.history[0].Platform)
	require.Equal(t, platform, handler.history[1].Platform)
	require.Equal(t, "beta", handler.history[0].Model)
	require.Equal(t, "base", handler.history[0].Expected)
	require.Equal(t, "alpha", handler.history[1].Model)
	require.Equal(t, "failed", handler.history[1].Status)
	require.NotEqual(t, handler.history[0].ID, handler.history[1].ID)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFingerprintHistory(t *testing.T) {
	dir := t.TempDir()
	handler := FingerprintHandler{dir: dir}
	for index := 0; index < 105; index++ {
		handler.history = append(handler.history, service.FingerprintRun{AccountID: 1, Model: "first", StartedAt: time.Now()})
	}
	for index := 0; index < 15; index++ {
		handler.history = append(handler.history, service.FingerprintRun{AccountID: 1, Model: "second", StartedAt: time.Now()})
	}
	handler.history = append(handler.history, service.FingerprintRun{AccountID: 2, Model: "first", StartedAt: time.Now()})
	handler.saveHistory()
	reloaded := FingerprintHandler{dir: dir}
	require.NoError(t, reloaded.loadHistory())
	require.Len(t, reloaded.history, 113)
	require.Equal(t, "second", reloaded.history[100].Model)
	require.EqualValues(t, 2, reloaded.history[112].AccountID)
	reloaded.history[99].StartedAt = time.Now().Add(-31 * 24 * time.Hour)
	require.NoError(t, reloaded.loadHistory())
	require.Len(t, reloaded.history, 112)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "history.json"), []byte("{"), 0600))
	require.Error(t, (&FingerprintHandler{dir: dir}).loadHistory())
}

func TestFingerprintRejectInvalidAndStaleRequests(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	handler := FingerprintHandler{current: &service.FingerprintRun{ID: "current"}, cancel: cancel}
	router := gin.New()
	router.POST("/runs", handler.Start)
	router.POST("/runs/:id/cancel", handler.Cancel)
	for _, test := range []struct {
		path   string
		status int
	}{
		{"/runs", 400}, {"/runs/stale/cancel", 404}, {"/runs/current/cancel", 200},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest("POST", test.path, strings.NewReader(`{"account_id":2,"model":" "}`)))
		require.Equal(t, test.status, rec.Code)
		require.Equal(t, test.status == 200, ctx.Err() != nil)
	}
}

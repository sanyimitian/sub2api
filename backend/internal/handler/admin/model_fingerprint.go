package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/setup"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
)

type FingerprintHandler struct {
	accounts  *AccountHandler
	plans     *service.FingerprintPlans
	scheduler *cron.Cron
	stopping  bool
	workers   sync.WaitGroup
	dir       string
	mu        sync.Mutex
	current   *service.FingerprintRun
	pending   []service.FingerprintRun
	cancel    context.CancelFunc
	history   []service.FingerprintRun
	unsaved   bool
}

func NewFingerprintHandler(accounts *AccountHandler, plans *service.FingerprintPlans) *FingerprintHandler {
	return &FingerprintHandler{accounts: accounts, plans: plans, dir: filepath.Join(setup.GetDataDir(), "dubias")}
}

func (handler *FingerprintHandler) Targets(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	items := make([]gin.H, 0)
	for _, platform := range []string{service.PlatformOpenAI, service.PlatformAnthropic} {
		accounts, _, err := handler.accounts.adminService.ListAccounts(c.Request.Context(), 1, 10000, platform, service.AccountTypeAPIKey, "", "", 0, "", "name", "asc")
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		for index := range accounts {
			account := &accounts[index]
			if account.Platform != platform || account.Type != service.AccountTypeAPIKey || account.IsCredentialShadow() {
				continue
			}
			models := []string{}
			for model := range account.GetModelMapping() {
				if !strings.Contains(model, "*") {
					models = append(models, model)
				}
			}
			sort.Strings(models)
			items = append(items, gin.H{"id": account.ID, "name": account.Name, "platform": platform, "models": models})
		}
	}
	response.Success(c, items)
}

func (handler *FingerprintHandler) loadHistory() error {
	if handler.history == nil {
		raw, err := os.ReadFile(filepath.Join(handler.dir, "history.json"))
		var history []service.FingerprintRun
		if err == nil {
			if err = json.Unmarshal(raw, &history); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		handler.history = append([]service.FingerprintRun{}, history...)
	}
	handler.trimHistory()
	if handler.unsaved {
		handler.saveHistory()
	}
	return nil
}

func (handler *FingerprintHandler) trimHistory() {
	type key struct {
		account int64
		model   string
	}
	cutoff := time.Now().Add(-30 * 24 * time.Hour)
	counts := make(map[key]int)
	kept := handler.history[:0]
	for _, run := range handler.history {
		if len(kept) >= 2400 {
			break
		}
		group := key{run.AccountID, run.Model}
		if run.StartedAt.Before(cutoff) || (len(kept) >= 100 && counts[group] >= 12) {
			continue
		}
		counts[group]++
		kept = append(kept, run)
	}
	handler.history = kept
}

func (handler *FingerprintHandler) saveHistory() {
	err := handler.writeHistory(handler.history)
	handler.unsaved = err != nil
	if err != nil {
		slog.Error("failed to save fingerprint history", "error", err)
	}
}

func (handler *FingerprintHandler) writeHistory(history []service.FingerprintRun) error {
	path := filepath.Join(handler.dir, "history.json")
	data, err := json.Marshal(history)
	if err == nil {
		err = os.WriteFile(path+".tmp", data, 0600)
	}
	if err == nil {
		err = os.Rename(path+".tmp", path)
	}
	return err
}

func (handler *FingerprintHandler) State(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	plans, err := handler.plans.List(c.Request.Context())
	if err != nil {
		response.InternalError(c, "Cannot read fingerprint plans")
		return
	}
	handler.mu.Lock()
	defer handler.mu.Unlock()
	if handler.current == nil && !handler.unsaved {
		handler.history = nil
	}
	if err := handler.loadHistory(); err != nil {
		response.Error(c, 500, "Cannot read fingerprint history")
		return
	}
	response.Success(c, gin.H{"current": handler.current, "history": handler.history, "unsaved": handler.unsaved, "plans": plans, "timezone": timezone.Name()})
}

type fingerprintModel struct {
	Model    string `json:"model" binding:"max=200"`
	Expected string `json:"expected" binding:"max=200"`
}

type fingerprintInput struct {
	AccountID int64 `json:"account_id" binding:"required,gt=0"`
	fingerprintModel
	Models []fingerprintModel `json:"models" binding:"omitempty,min=1,max=50,dive"`
}

func (input *fingerprintInput) normalize() bool {
	if input.Models == nil {
		input.Models = []fingerprintModel{input.fingerprintModel}
	} else if input.Model != "" || input.Expected != "" {
		return false
	}
	seen := make(map[string]bool, len(input.Models))
	for index := range input.Models {
		item := &input.Models[index]
		item.Model = strings.TrimSpace(item.Model)
		item.Expected = strings.TrimSpace(item.Expected)
		if item.Model == "" || strings.Contains(item.Model, "*") || seen[item.Model] {
			return false
		}
		seen[item.Model] = true
		if item.Expected == "" {
			item.Expected = item.Model
		}
	}
	return input.AccountID > 0 && len(input.Models) > 0
}

func supportsFingerprint(account *service.Account, model string) bool {
	return account != nil && account.Type == service.AccountTypeAPIKey && !account.IsCredentialShadow() &&
		(account.IsOpenAI() || account.IsAnthropic()) && account.IsModelSupported(model)
}

func (handler *FingerprintHandler) Start(c *gin.Context) {
	var input fingerprintInput
	if c.ShouldBindJSON(&input) != nil || !input.normalize() {
		response.BadRequest(c, "Invalid account or model")
		return
	}
	account, err := handler.accounts.adminService.GetAccount(c.Request.Context(), input.AccountID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	runs := make([]service.FingerprintRun, 0, len(input.Models))
	for _, item := range input.Models {
		if !supportsFingerprint(account, item.Model) {
			response.BadRequest(c, "Unsupported account or model")
			return
		}
		runs = append(runs, service.FingerprintRun{AccountID: account.ID, AccountName: account.Name, Platform: account.Platform,
			Model: item.Model, UpstreamModel: account.GetMappedModel(item.Model), Expected: item.Expected})
	}
	handler.startResponse(c, account, runs[0], runs[1:]...)
}

var errFingerprintBusy = errors.New("fingerprint check already running")

func (handler *FingerprintHandler) startResponse(c *gin.Context, account *service.Account, run service.FingerprintRun, pending ...service.FingerprintRun) {
	accepted, err := handler.launch(c.Request.Context(), account, run, pending...)
	if errors.Is(err, errFingerprintBusy) || errors.Is(err, sql.ErrNoRows) {
		response.Error(c, http.StatusConflict, "Fingerprint check busy or plan unavailable")
	} else if err != nil {
		response.InternalError(c, "Cannot start fingerprint check")
	} else {
		response.Success(c, accepted)
	}
}

func (handler *FingerprintHandler) launch(parent context.Context, account *service.Account, run service.FingerprintRun, pending ...service.FingerprintRun) (service.FingerprintRun, error) {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	if handler.stopping || handler.current != nil {
		return run, errFingerprintBusy
	}
	run.ID = uuid.NewString()
	claimCtx, finish := context.WithTimeout(parent, 5*time.Second)
	defer finish()
	release, ok := handler.plans.Reserve(claimCtx, run.ID, 1+len(pending))
	if !ok {
		return run, errFingerprintBusy
	}
	if !handler.unsaved {
		handler.history = nil
	}
	if os.MkdirAll(handler.dir, 0700) != nil || handler.loadHistory() != nil || handler.unsaved {
		release()
		return run, errors.New("fingerprint storage is unavailable")
	}
	var plan service.FingerprintPlan
	if run.Scheduled || run.PlanID != 0 {
		var err error
		plan, err = handler.plans.Claim(claimCtx, run.PlanID, run.ID)
		if err != nil {
			release()
			return run, err
		}
		run.PlanID, run.AccountID, run.AccountName = plan.ID, plan.AccountID, plan.AccountName
		run.Platform = plan.Platform
		run.Model, run.Expected = plan.Model, plan.Expected
	}
	handler.begin(run, account, plan, release, pending)
	return *handler.current, nil
}

func (handler *FingerprintHandler) begin(run service.FingerprintRun, account *service.Account, plan service.FingerprintPlan, release func(), pending []service.FingerprintRun) {
	run.StartedAt, run.Status, run.Remaining = time.Now(), "running", len(pending)
	ctx, cancel := context.WithTimeout(context.Background(), service.FingerprintRunTimeout)
	handler.current, handler.cancel, handler.pending = &run, cancel, pending
	handler.workers.Add(1)
	go handler.execute(ctx, account, run, plan, release)
}

func (handler *FingerprintHandler) execute(ctx context.Context, account *service.Account, run service.FingerprintRun, plan service.FingerprintPlan, release func()) {
	defer handler.workers.Done()
	defer func() {
		if recover() != nil {
			run.Status, run.Reason = "failed", "internal"
		}
		handler.mu.Lock()
		if ctx.Err() == context.Canceled {
			run.Status, run.Reason, run.Candidates, run.ExpectedRank = "cancelled", "", nil, 0
		} else if ctx.Err() != nil {
			run.Status, run.Reason = "failed", "timeout"
		}
		cancelled := ctx.Err() == context.Canceled
		handler.cancel()
		pending := handler.pending
		handler.current, handler.cancel, handler.pending = nil, nil, nil
		run.Remaining = 0
		run.DurationMS = time.Since(run.StartedAt).Milliseconds()
		handler.history = append([]service.FingerprintRun{run}, handler.history...)
		handler.trimHistory()
		handler.saveHistory()
		if len(pending) > 0 && !cancelled && !handler.stopping && !handler.unsaved {
			next := pending[0]
			next.ID = uuid.NewString()
			handler.begin(next, nil, service.FingerprintPlan{}, release, pending[1:])
			handler.mu.Unlock()
			return
		}
		handler.mu.Unlock()
		if plan.ID != 0 {
			saveCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := handler.plans.Complete(saveCtx, plan, run, time.Now()); err != nil {
				slog.Error("cannot finish fingerprint plan", "plan", plan.ID, "error", err)
			}
			cancel()
		}
		release()
		handler.runDue()
	}()
	if account == nil {
		var err error
		account, err = handler.accounts.adminService.GetAccount(ctx, run.AccountID)
		if err != nil || !supportsFingerprint(account, run.Model) || account.Platform != run.Platform {
			run.Status, run.Reason = "failed", "account"
			return
		}
		if run.Scheduled && !account.IsSchedulable() {
			run.Status, run.Reason = "failed", "unschedulable"
			return
		}
		run.AccountName, run.UpstreamModel = account.Name, account.GetMappedModel(run.Model)
	}
	handler.accounts.accountTestService.RunFingerprint(ctx, account, &run, filepath.Join(handler.dir, "data.bin"), func(done int) {
		handler.mu.Lock()
		defer handler.mu.Unlock()
		handler.current.Completed = done
	})
}

func (handler *FingerprintHandler) Cancel(c *gin.Context) {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	if handler.current == nil || handler.current.ID != c.Param("id") {
		response.Error(c, 404, "No matching active check")
		return
	}
	handler.cancel()
	response.Success(c, gin.H{"cancelled": true})
}

func fingerprintPlanID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 {
		response.BadRequest(c, "Invalid fingerprint plan ID")
		return 0, false
	}
	return id, true
}

func (handler *FingerprintHandler) SavePlan(c *gin.Context) {
	var input struct {
		fingerprintInput
		CronExpression string `json:"cron_expression" binding:"required,max=100"`
		Enabled        *bool  `json:"enabled" binding:"required"`
	}
	if c.ShouldBindJSON(&input) != nil || !input.normalize() {
		response.BadRequest(c, "Invalid fingerprint plan")
		return
	}
	plan := service.FingerprintPlan{AccountID: input.AccountID, CronExpression: input.CronExpression, Enabled: *input.Enabled}
	if c.Request.Method == http.MethodPut {
		if len(input.Models) != 1 {
			response.BadRequest(c, "Can only edit one fingerprint plan")
			return
		}
		var ok bool
		plan.ID, ok = fingerprintPlanID(c)
		if !ok {
			return
		}
	}
	if plan.SetSchedule(time.Now()) != nil {
		response.BadRequest(c, "Invalid fingerprint schedule")
		return
	}
	ctx := c.Request.Context()
	var account *service.Account
	var err error
	if plan.ID == 0 || plan.Enabled {
		account, err = handler.accounts.adminService.GetAccount(ctx, input.AccountID)
		if err != nil || account == nil {
			response.BadRequest(c, "Unsupported account")
			return
		}
	}
	items := make([]service.FingerprintPlan, 0, len(input.Models))
	for _, item := range input.Models {
		if account != nil && !supportsFingerprint(account, item.Model) {
			response.BadRequest(c, "Unsupported account or model")
			return
		}
		plan.Model, plan.Expected = item.Model, item.Expected
		items = append(items, plan)
	}
	var saved any
	if len(items) == 1 {
		saved, err = handler.plans.Save(ctx, items[0])
	} else {
		saved, err = handler.plans.CreateBatch(ctx, items)
	}
	var state interface{ SQLState() string }
	if errors.Is(err, sql.ErrNoRows) || (errors.As(err, &state) && state.SQLState() == "23505") {
		response.Error(c, http.StatusConflict, "Duplicate, running or missing fingerprint plan")
		return
	}
	if err != nil {
		response.InternalError(c, "Cannot save fingerprint plan")
		return
	}
	response.Success(c, saved)
}

func (handler *FingerprintHandler) DeletePlan(c *gin.Context) {
	id, ok := fingerprintPlanID(c)
	if !ok {
		return
	}
	err := handler.plans.Delete(c.Request.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		response.Error(c, http.StatusConflict, "Running or missing fingerprint plan")
	} else if err != nil {
		response.InternalError(c, "Cannot delete fingerprint plan")
	} else {
		response.Success(c, gin.H{"deleted": true})
	}
}

func (handler *FingerprintHandler) DeleteModel(c *gin.Context) {
	var input struct {
		AccountID int64  `form:"account_id" binding:"required,gt=0"`
		Model     string `form:"model" binding:"required,max=200"`
	}
	if c.ShouldBindQuery(&input) != nil || strings.TrimSpace(input.Model) == "" || strings.Contains(input.Model, "*") {
		response.BadRequest(c, "Invalid account or model")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	err := handler.deleteModel(ctx, input.AccountID, strings.TrimSpace(input.Model))
	if errors.Is(err, errFingerprintBusy) || errors.Is(err, service.ErrFingerprintPlanRunning) {
		response.Error(c, http.StatusConflict, "Fingerprint check is running")
	} else if err != nil {
		slog.Error("cannot delete fingerprint model", "account_id", input.AccountID, "error", err)
		response.InternalError(c, "Cannot delete fingerprint model")
	} else {
		response.Success(c, gin.H{"deleted": true})
	}
}

func (handler *FingerprintHandler) deleteModel(ctx context.Context, accountID int64, model string) error {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	matches := func(run service.FingerprintRun) bool {
		return run.AccountID == accountID && run.Model == model
	}
	if handler.stopping || (handler.current != nil && matches(*handler.current)) {
		return errFingerprintBusy
	}
	// A local batch already holds the runner lease. Otherwise take it before
	// reloading history so another worker cannot write back a stale copy.
	if handler.current == nil {
		release, ok := handler.plans.Reserve(ctx, uuid.NewString(), 0)
		if !ok {
			return errFingerprintBusy
		}
		defer release()
		if !handler.unsaved {
			handler.history = nil
		}
	}
	if err := handler.loadHistory(); err != nil {
		return err
	}
	if handler.unsaved {
		return errors.New("fingerprint storage is unavailable")
	}

	kept := slices.DeleteFunc(slices.Clone(handler.history), matches)
	written := false
	err := handler.plans.DeleteModel(ctx, accountID, model, func() error {
		if len(kept) == len(handler.history) {
			return nil
		}
		if err := handler.writeHistory(kept); err != nil {
			return err
		}
		written = true
		return nil
	})
	if err != nil {
		if written {
			// Commit failed after the file was replaced. Restore the previous history.
			handler.saveHistory()
		}
		return err
	}
	handler.history = kept
	if handler.current != nil {
		handler.pending = slices.DeleteFunc(handler.pending, matches)
		handler.current.Remaining = len(handler.pending)
	}
	return nil
}

func (handler *FingerprintHandler) RunPlan(c *gin.Context) {
	if id, ok := fingerprintPlanID(c); ok {
		handler.startResponse(c, nil, service.FingerprintRun{PlanID: id})
	}
}

func (handler *FingerprintHandler) StartScheduler() {
	handler.scheduler = cron.New(cron.WithLocation(timezone.Location()))
	if _, err := handler.scheduler.AddFunc("* * * * *", handler.runDue); err != nil {
		slog.Error("cannot schedule fingerprint checks", "error", err)
		return
	}
	handler.scheduler.Start()
}

func (handler *FingerprintHandler) runDue() {
	handler.mu.Lock()
	skip := handler.stopping || handler.current != nil
	handler.mu.Unlock()
	if skip {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	due, err := handler.plans.HasDue(ctx)
	if err == nil && due {
		_, err = handler.launch(ctx, nil, service.FingerprintRun{Scheduled: true})
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, errFingerprintBusy) {
		slog.Error("cannot run scheduled fingerprint check", "error", err)
	}
}

func (handler *FingerprintHandler) StopScheduler() {
	handler.mu.Lock()
	handler.stopping = true
	if handler.cancel != nil {
		handler.cancel()
	}
	handler.mu.Unlock()
	if handler.scheduler != nil {
		<-handler.scheduler.Stop().Done()
	}
	handler.workers.Wait()
}

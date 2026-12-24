package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

const FingerprintRunTimeout = 10 * time.Minute

var ErrFingerprintPlanRunning = errors.New("fingerprint plan is running")

type FingerprintPlan struct {
	ID             int64      `json:"id"`
	AccountID      int64      `json:"account_id"`
	AccountName    string     `json:"account_name"`
	Platform       string     `json:"platform"`
	Model          string     `json:"model"`
	Expected       string     `json:"expected"`
	CronExpression string     `json:"cron_expression"`
	Enabled        bool       `json:"enabled"`
	NextRunAt      *time.Time `json:"next_run_at"`
	LastRunAt      *time.Time `json:"last_run_at"`
	LastStatus     string     `json:"last_status"`
	Running        bool       `json:"running"`
}

type FingerprintPlans struct {
	db    *sql.DB
	locks LeaderLockCache
}

func NewFingerprintPlans(db *sql.DB, locks LeaderLockCache) *FingerprintPlans {
	return &FingerprintPlans{db: db, locks: locks}
}

func (plans *FingerprintPlans) Reserve(ctx context.Context, id string, count int) (func(), bool) {
	return tryAcquireSingletonLeaderLock(ctx, plans.locks, plans.db, "model_fingerprints:runner", id, time.Duration(count)*FingerprintRunTimeout+time.Minute)
}

func (plan *FingerprintPlan) SetSchedule(now time.Time) error {
	plan.CronExpression = strings.Join(strings.Fields(plan.CronExpression), " ")
	if !strings.HasPrefix(plan.CronExpression, "@every ") && len(strings.Fields(plan.CronExpression)) != 5 {
		return errors.New("expected a five-field cron expression")
	}
	next, err := computeDegradationNextRun(plan.CronExpression, now)
	if err != nil {
		return err
	}
	plan.NextRunAt = nil
	if plan.Enabled {
		plan.NextRunAt = &next
	}
	return nil
}

const fingerprintPlanFields = `p.id, p.account_id, (SELECT name FROM accounts WHERE id=p.account_id),
	p.model, p.expected, p.cron_expression, p.enabled, p.next_run_at, p.last_run_at,
	p.last_status, COALESCE(p.running_until > NOW(), false), (SELECT platform FROM accounts WHERE id=p.account_id)`

func scanFingerprintPlan(row interface{ Scan(...any) error }) (FingerprintPlan, error) {
	var plan FingerprintPlan
	err := row.Scan(&plan.ID, &plan.AccountID, &plan.AccountName, &plan.Model, &plan.Expected, &plan.CronExpression,
		&plan.Enabled, &plan.NextRunAt, &plan.LastRunAt, &plan.LastStatus, &plan.Running, &plan.Platform)
	return plan, err
}

func (plans *FingerprintPlans) List(ctx context.Context) ([]FingerprintPlan, error) {
	rows, err := plans.db.QueryContext(ctx, `SELECT `+fingerprintPlanFields+` FROM model_fingerprint_plans p ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]FingerprintPlan, 0)
	for rows.Next() {
		plan, err := scanFingerprintPlan(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, plan)
	}
	return items, rows.Err()
}

func (plans *FingerprintPlans) CreateBatch(ctx context.Context, items []FingerprintPlan) ([]FingerprintPlan, error) {
	tx, err := plans.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	saved := make([]FingerprintPlan, 0, len(items))
	for _, plan := range items {
		item, err := saveFingerprintPlan(ctx, tx, plan)
		if err != nil {
			return nil, err
		}
		saved = append(saved, item)
	}
	return saved, tx.Commit()
}

func (plans *FingerprintPlans) Save(ctx context.Context, plan FingerprintPlan) (FingerprintPlan, error) {
	return saveFingerprintPlan(ctx, plans.db, plan)
}

func saveFingerprintPlan(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, plan FingerprintPlan) (FingerprintPlan, error) {
	args := []any{plan.AccountID, plan.Model, plan.Expected, plan.CronExpression, plan.Enabled, plan.NextRunAt}
	query := `INSERT INTO model_fingerprint_plans AS p (account_id,model,expected,cron_expression,enabled,next_run_at)
		VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`
	if plan.ID != 0 {
		query = `UPDATE model_fingerprint_plans AS p SET
			model=$2, expected=$3, cron_expression=$4, enabled=$5,
			next_run_at=CASE WHEN (enabled,cron_expression) IS DISTINCT FROM ($5::boolean,$4::varchar)
				THEN $6::timestamptz ELSE next_run_at END,
			last_run_at=CASE WHEN (model,expected)=($2::varchar,$3::varchar) THEN last_run_at END,
			last_status=CASE WHEN (model,expected)=($2::varchar,$3::varchar) THEN last_status ELSE '' END
			WHERE id=$7 AND account_id=$1 AND (running_until IS NULL OR running_until<=NOW()
				OR (model,expected,cron_expression)=($2,$3,$4))`
		args = append(args, plan.ID)
	}
	return scanFingerprintPlan(db.QueryRowContext(ctx, query+" RETURNING "+fingerprintPlanFields, args...))
}

func (plans *FingerprintPlans) Delete(ctx context.Context, id int64) error {
	var deleted int64
	return plans.db.QueryRowContext(ctx, `DELETE FROM model_fingerprint_plans
		WHERE id=$1 AND (running_until IS NULL OR running_until<=NOW()) RETURNING id`, id).Scan(&deleted)
}

// DeleteModel keeps the schedule deletion reversible until the history file is saved.
// Manual checks may have history without ever having a schedule.
func (plans *FingerprintPlans) DeleteModel(ctx context.Context, accountID int64, model string, deleteHistory func() error) error {
	tx, err := plans.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var running bool
	err = tx.QueryRowContext(ctx, `DELETE FROM model_fingerprint_plans
		WHERE account_id=$1 AND model=$2 RETURNING COALESCE(running_until > NOW(), false)`, accountID, model).Scan(&running)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if running {
		return ErrFingerprintPlanRunning
	}
	if err := deleteHistory(); err != nil {
		return err
	}
	return tx.Commit()
}

func (plans *FingerprintPlans) HasDue(ctx context.Context) (bool, error) {
	var due bool
	err := plans.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM model_fingerprint_plans p
		JOIN accounts a ON a.id=p.account_id WHERE p.enabled AND p.next_run_at<=NOW() AND a.deleted_at IS NULL
		AND (p.running_until IS NULL OR p.running_until<=NOW()))`).Scan(&due)
	return due, err
}

func (plans *FingerprintPlans) Claim(ctx context.Context, id int64, runID string) (FingerprintPlan, error) {
	query := `UPDATE model_fingerprint_plans p SET run_id=$1, running_until=$2
		WHERE (p.running_until IS NULL OR p.running_until<=NOW()) AND `
	args := []any{runID, time.Now().Add(FingerprintRunTimeout + time.Minute)}
	if id == 0 {
		query += `p.enabled AND p.next_run_at<=NOW() AND p.id=(
			SELECT due.id FROM model_fingerprint_plans due JOIN accounts a ON a.id=due.account_id
			WHERE due.enabled AND due.next_run_at<=NOW() AND a.deleted_at IS NULL
				AND (due.running_until IS NULL OR due.running_until<=NOW())
			ORDER BY due.next_run_at, due.id LIMIT 1 FOR UPDATE OF due SKIP LOCKED)`
	} else {
		query += "p.id=$3"
		args = append(args, id)
	}
	return scanFingerprintPlan(plans.db.QueryRowContext(ctx, query+" RETURNING "+fingerprintPlanFields, args...))
}

func (plans *FingerprintPlans) Complete(ctx context.Context, plan FingerprintPlan, run FingerprintRun, finished time.Time) error {
	if run.Scheduled {
		if err := plan.SetSchedule(finished); err != nil {
			return err
		}
	}
	_, err := plans.db.ExecContext(ctx, `UPDATE model_fingerprint_plans
		SET last_run_at=$3, last_status=$4, run_id=NULL, running_until=NULL,
			next_run_at=CASE WHEN $5 AND enabled THEN $6::timestamptz ELSE next_run_at END
		WHERE id=$1 AND run_id=$2`, plan.ID, run.ID, finished, run.Status, run.Scheduled, plan.NextRunAt)
	return err
}

package service

import (
	"context"
	"errors"
	"log/slog"
	"net/mail"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Only rows changed from pending feed the ledger. Postgres rechecks the predicate
// after a concurrent update, and rolls both writes back if either one fails.
const creditReceiptsSQL = `
    INSERT INTO manual_recharge_accounts (recipient, balance)
    SELECT recipient, SUM(amount) FROM credited GROUP BY recipient ORDER BY recipient
    ON CONFLICT (recipient) DO UPDATE
    SET balance = manual_recharge_accounts.balance + EXCLUDED.balance, updated_at = NOW()`

// Match the login lookup's normalization, including whitespace in legacy rows.
// A binding must identify a single active administrator.
const receiptAdminSQL = `
    u.role = 'admin' AND u.status = 'active' AND u.deleted_at IS NULL
    AND NOT EXISTS (
        SELECT 1 FROM users other
        WHERE other.id <> u.id AND lower(trim(other.email)) = lower(trim(u.email))
          AND other.role = 'admin' AND other.status = 'active' AND other.deleted_at IS NULL
    )`

// Resolve a default locally so the administrator's address need not be
// published in the migration. Explicit edits retain their audit value even
// if the corresponding administrator is later removed.
const receiptEmailSQL = `COALESCE(b.email, (
    SELECT lower(trim(a.email)) FROM users a
    WHERE a.role = 'admin' AND a.deleted_at IS NULL
      AND sha256(convert_to('manual-recharge:' || lower(trim(a.email)), 'UTF8')) = b.email_hash
    LIMIT 1
), '')`

const confirmReceiptSQL = `
    WITH owner AS (
        SELECT b.recipient FROM manual_recharge_recipients b
        JOIN users u ON sha256(convert_to('manual-recharge:' || lower(trim(u.email)), 'UTF8')) = b.email_hash
        WHERE u.id = $2 AND ` + receiptAdminSQL + `
        FOR SHARE OF b, u
    ), credited AS (
        UPDATE manual_recharge_records r
        SET receipt_status = CASE WHEN r.created_at <= NOW() - INTERVAL '72 hours' THEN 'auto' ELSE 'manual' END,
            confirmed_by = CASE WHEN r.created_at > NOW() - INTERVAL '72 hours' THEN $2::bigint END,
            confirmed_at = NOW()
        WHERE r.id = $1 AND r.receipt_status = 'pending'
          AND r.recipient = (SELECT recipient FROM owner)
        RETURNING r.recipient, r.amount
    )` + creditReceiptsSQL

func (s *adminServiceImpl) ConfirmManualRecharge(ctx context.Context, id, adminID int64) error {
	if adminID <= 0 || id <= 0 {
		return infraerrors.BadRequest("INVALID_RECEIPT", "无效的收款记录或管理员")
	}
	if s.entClient == nil {
		return errors.New("receipt confirmation requires database access")
	}
	result, err := s.entClient.ExecContext(ctx, confirmReceiptSQL, id, adminID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return infraerrors.Conflict("RECEIPT_NOT_CONFIRMABLE", "仅收款人可确认本人待入账的记录，请刷新后重试")
	}
	return nil
}

const autoConfirmReceiptsSQL = `
    WITH credited AS (
        UPDATE manual_recharge_records
        SET receipt_status = 'auto', confirmed_at = NOW()
        WHERE receipt_status = 'pending' AND created_at <= NOW() - INTERVAL '72 hours'
        RETURNING recipient, amount
    )` + creditReceiptsSQL

// StartManualRechargeConfirmations catches up on startup, even without admin traffic.
func StartManualRechargeConfirmations(client *dbent.Client) func() {
	if client == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			runCtx, finish := context.WithTimeout(ctx, 30*time.Second)
			_, err := client.ExecContext(runCtx, autoConfirmReceiptsSQL)
			finish()
			if err != nil && ctx.Err() == nil {
				slog.Error("Automatic receipt confirmation failed", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

type ManualRechargeRecipient struct {
	Recipient string    `json:"recipient"`
	Email     string    `json:"email"`
	UpdatedBy *int64    `json:"updated_by"`
	UpdatedAt time.Time `json:"updated_at"`
}

func loadReceiptRecipients(ctx context.Context, client *dbent.Client, adminID int64, stats *ManualRechargeStats) error {
	rows, err := client.QueryContext(ctx, `
        SELECT b.recipient, `+receiptEmailSQL+`, b.updated_by, b.updated_at, u.id IS NOT NULL
        FROM manual_recharge_recipients b
        LEFT JOIN users u ON u.id = $1 AND sha256(convert_to('manual-recharge:' || lower(trim(u.email)), 'UTF8')) = b.email_hash
            AND `+receiptAdminSQL+`
        ORDER BY b.recipient`, adminID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var b ManualRechargeRecipient
		var mine bool
		if err := rows.Scan(&b.Recipient, &b.Email, &b.UpdatedBy, &b.UpdatedAt, &mine); err != nil {
			return err
		}
		if mine {
			stats.ViewerRecipient = b.Recipient
		}
		stats.Recipients = append(stats.Recipients, b)
	}
	return rows.Err()
}

type ReceiptBindingEdit struct {
	Recipient     string `json:"recipient"`
	PreviousEmail string `json:"previous_email"`
	Email         string `json:"email"`
}

// Validate all three prior bindings together so a stale dialog cannot overwrite
// another admin's edit. The deferred unique check permits swaps in one UPDATE.
const updateReceiptBindingsSQL = `
    WITH input(recipient, old_email, email) AS (
        VALUES ('鹏', $2::text, $3::text), ('翔', $4::text, $5::text), ('杰', $6::text, $7::text)
    ), locked AS (
        SELECT b.recipient, i.old_email, i.email
        FROM manual_recharge_recipients b
        JOIN input i ON i.recipient = b.recipient AND i.old_email = ` + receiptEmailSQL + `
        WHERE i.old_email = i.email OR EXISTS (
            SELECT 1 FROM users u WHERE lower(trim(u.email)) = i.email AND ` + receiptAdminSQL + `
        )
        ORDER BY b.recipient FOR UPDATE OF b
    ), changed AS (
        UPDATE manual_recharge_recipients b
        SET email = l.email, email_hash = sha256(convert_to('manual-recharge:' || l.email, 'UTF8')),
            updated_by = $1, updated_at = NOW()
        FROM locked l WHERE b.recipient = l.recipient AND l.email <> l.old_email
          AND (SELECT COUNT(*) FROM locked) = 3
        RETURNING b.recipient, l.old_email, b.email, b.updated_by, b.updated_at
    )
    INSERT INTO manual_recharge_recipient_changes (recipient, previous_email, email, updated_by, updated_at)
    SELECT * FROM changed`

func (s *adminServiceImpl) UpdateReceiptBindings(ctx context.Context, adminID int64, edits []ReceiptBindingEdit) error {
	if adminID <= 0 {
		return infraerrors.Forbidden("RECEIPT_LOGIN_REQUIRED", "请使用管理员账号登录")
	}
	invalid := infraerrors.BadRequest("INVALID_RECEIPT_BINDINGS", "请为每位收款人填写不同的管理员邮箱")
	if len(edits) != 3 {
		return invalid
	}
	byName := make(map[string]ReceiptBindingEdit)
	emails := make(map[string]bool)
	for _, edit := range edits {
		edit.Email = strings.ToLower(strings.TrimSpace(edit.Email))
		if !validManualRechargeRecipient(edit.Recipient) || byName[edit.Recipient].Recipient != "" {
			return invalid
		}
		// An unmatched default may be left unchanged while editing another row.
		if edit.Email != "" || edit.PreviousEmail != "" {
			addr, err := mail.ParseAddress(edit.Email)
			if err != nil || addr.Address != edit.Email || emails[edit.Email] {
				return invalid
			}
			emails[edit.Email] = true
		}
		byName[edit.Recipient] = edit
	}
	if s.entClient == nil {
		return errors.New("receipt bindings require database access")
	}
	args := []any{adminID}
	for _, name := range []string{"鹏", "翔", "杰"} {
		b := byName[name]
		args = append(args, b.PreviousEmail, b.Email)
	}
	result, err := s.entClient.ExecContext(ctx, updateReceiptBindingsSQL, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return infraerrors.Conflict("RECEIPT_BINDINGS_UNCHANGED", "未保存，请核对新邮箱是否为有效管理员账号，或刷新后检查绑定是否已变更")
	}
	return err
}

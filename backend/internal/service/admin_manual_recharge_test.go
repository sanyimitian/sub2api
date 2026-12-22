//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

func TestDeductManualRechargeScreenshotArguments(t *testing.T) {
	for _, tc := range []struct {
		name       string
		screenshot []byte
		mime       string
		wantImage  any
		wantMIME   any
	}{
		{"without screenshot", nil, "", nil, nil},
		{"with screenshot", []byte{0x89, 'P', 'N', 'G'}, "image/png", []byte{0x89, 'P', 'N', 'G'}, "image/png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
			svc := &adminServiceImpl{entClient: client}
			mock.ExpectBegin()
			mock.ExpectExec("UPDATE manual_recharge_accounts").WithArgs("鹏", 10.0).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectExec("INSERT INTO manual_recharge_deductions").WithArgs("鹏", 10.0, "手续费", tc.wantImage, tc.wantMIME).WillReturnResult(sqlmock.NewResult(1, 1))
			mock.ExpectCommit()
			require.NoError(t, svc.DeductManualRecharge(context.Background(), "鹏", 10, "手续费", tc.screenshot, tc.mime))
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestManualRechargeCreditsUserAndCreatesPendingReceipt(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	codes := &balanceRedeemRepoStub{}
	svc := &adminServiceImpl{
		entClient:      dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db))),
		userRepo:       &balanceUserRepoStub{userRepoStub: &userRepoStub{user: &User{ID: 5, Balance: 100000000}}},
		redeemCodeRepo: codes,
	}
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .* FROM "users"`).WillReturnRows(sqlmock.NewRows([]string{"id", "email"}).AddRow(5, "client@example.org"))
	mock.ExpectExec("INSERT INTO manual_recharge_records .*'pending'").
		WithArgs(5, "client@example.org", 3.01, "wechat", "鹏", "", 0, 7).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	user, err := svc.RecordManualRecharge(context.Background(), 7, 5, 3.01, "wechat", "鹏", "")
	require.NoError(t, err)
	require.Equal(t, 100000003.01, user.Balance)
	require.Len(t, codes.created, 1)
	require.Equal(t, 3.01, codes.created[0].Value)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestManualRechargeReceiptPostgres(t *testing.T) {
	_, db := scopedAdminAccountTestDB(t)
	ctx := context.Background()
	svc := &adminServiceImpl{entClient: dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))}
	exec := func(t *testing.T, q string) {
		t.Helper()
		_, err := db.Exec(q)
		require.NoError(t, err)
	}
	migrate := func(name string) {
		sql, err := migrations.FS.ReadFile(name)
		require.NoError(t, err)
		exec(t, string(sql))
	}
	migrate("251_manual_recharge_records.sql")
	exec(t, `CREATE TABLE users(id bigint PRIMARY KEY, email text, role text DEFAULT 'admin', status text DEFAULT 'active', deleted_at timestamptz);
    INSERT INTO users (id,email) VALUES (1,'peng@example.org'),(2,'xiang@example.org'),(3,'jie@example.org');
    INSERT INTO manual_recharge_accounts (recipient,balance) VALUES ('鹏',8);
    INSERT INTO manual_recharge_records(user_id,user_email,amount,platform,recipient,redeem_code_id,created_at)
    VALUES(5,'test',8,'wechat','鹏',1,NOW()-interval '10 days');`)
	migrate("264_manual_recharge_confirmations.sql")
	unbound, err := svc.GetManualRechargeStats(ctx, ManualRechargeFilter{ViewerID: 1, ReceiptStatus: "all"})
	require.NoError(t, err)
	require.Empty(t, unbound.ViewerRecipient)
	require.Len(t, unbound.Recipients, 3)
	for _, binding := range unbound.Recipients {
		require.Empty(t, binding.Email)
	}
	// Use synthetic defaults so the test exercises the same lookup as production.
	exec(t, `UPDATE manual_recharge_recipients SET email_hash = sha256(convert_to('manual-recharge:' ||
		CASE recipient WHEN '鹏' THEN 'peng@example.org' WHEN '翔' THEN 'xiang@example.org' ELSE 'jie@example.org' END, 'UTF8'))`)
	exec(t, `INSERT INTO manual_recharge_records(user_id,user_email,amount,platform,recipient,redeem_code_id,receipt_status,created_at)
    VALUES(5,'test',10.25,'wechat','鹏',2,'pending',NOW()),
          (5,'test',5,'wechat','翔',3,'pending',NOW()-interval '71 hours'),
          (5,'test',6,'wechat','翔',4,'pending',NOW()-interval '72 hours'),
          (5,'test',7,'wechat','翔',5,'pending',NOW()-interval '73 hours')`)
	stats, err := svc.GetManualRechargeStats(ctx, ManualRechargeFilter{ViewerID: 1, ReceiptStatus: "pending"})
	require.NoError(t, err)
	require.Len(t, stats.Items, 4)
	require.Equal(t, "鹏", stats.ViewerRecipient)
	require.Equal(t, 72*time.Hour, stats.Items[0].AutoConfirmAt.Sub(stats.Items[0].CreatedAt))
	require.Error(t, svc.DeductManualRecharge(ctx, "鹏", 9, "test", nil, ""))
	require.Error(t, svc.ConfirmManualRecharge(ctx, 2, 2))
	changes := []ReceiptBindingEdit{
		{"鹏", "peng@example.org", "xiang@example.org"},
		{"翔", "xiang@example.org", "peng@example.org"},
		{"杰", "jie@example.org", "missing@example.org"},
	}
	require.Error(t, svc.UpdateReceiptBindings(ctx, 3, changes))
	changes[2].Email = changes[2].PreviousEmail
	require.NoError(t, svc.UpdateReceiptBindings(ctx, 3, changes))
	require.Error(t, svc.UpdateReceiptBindings(ctx, 3, changes))
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM manual_recharge_recipient_changes WHERE updated_by=3 AND updated_at IS NOT NULL").Scan(&count))
	require.Equal(t, 2, count)
	migrate("264_manual_recharge_confirmations.sql")
	require.Error(t, svc.ConfirmManualRecharge(ctx, 2, 1))
	results := make(chan error, 8)
	for range 8 {
		go func() { results <- svc.ConfirmManualRecharge(ctx, 2, 2) }()
	}
	successes := 0
	for range 8 {
		if <-results == nil {
			successes++
		}
	}
	require.Equal(t, 1, successes)
	stop := StartManualRechargeConfirmations(svc.entClient)
	defer stop()
	require.Eventually(t, func() bool {
		var n int
		return db.QueryRow("SELECT COUNT(*) FROM manual_recharge_records WHERE receipt_status='auto'").Scan(&n) == nil && n == 2
	}, 5*time.Second, 20*time.Millisecond)
	exec(t, autoConfirmReceiptsSQL)
	require.Error(t, svc.ConfirmManualRecharge(ctx, 4, 1))
	stats, err = svc.GetManualRechargeStats(ctx, ManualRechargeFilter{ViewerID: 1, ReceiptStatus: "all"})
	require.NoError(t, err)
	require.Equal(t, "翔", stats.ViewerRecipient)
	require.Equal(t, "pending", stats.Items[0].ReceiptStatus)
	require.Equal(t, "manual", stats.Items[1].ReceiptStatus)
	require.Equal(t, int64(2), *stats.Items[1].ConfirmedBy)
	require.Equal(t, "legacy", stats.Items[4].ReceiptStatus)
	require.ElementsMatch(t, []ManualRechargeAccount{{"鹏", 18.25}, {"翔", 13}}, stats.Accounts)

	t.Run("normalized administrator email", func(t *testing.T) {
		exec(t, `INSERT INTO users (id,email) VALUES (4,'  New@Example.org  ')`)
		edits := []ReceiptBindingEdit{
			{"鹏", "xiang@example.org", "xiang@example.org"},
			{"翔", "peng@example.org", "NEW@example.org"},
			{"杰", "jie@example.org", "jie@example.org"},
		}
		require.NoError(t, svc.UpdateReceiptBindings(ctx, 3, edits))
		snapshot, err := svc.GetManualRechargeStats(ctx, ManualRechargeFilter{ViewerID: 4, ReceiptStatus: "pending"})
		require.NoError(t, err)
		require.Equal(t, "翔", snapshot.ViewerRecipient)
		exec(t, `INSERT INTO users (id,email) VALUES (5,'new@example.org')`)
		require.Error(t, svc.ConfirmManualRecharge(ctx, 3, 4))
		require.Error(t, svc.ConfirmManualRecharge(ctx, 3, 5))
		exec(t, `UPDATE users SET deleted_at = NOW() WHERE id = 5`)
		exec(t, `UPDATE users SET status = 'disabled' WHERE id = 4`)
		require.Error(t, svc.ConfirmManualRecharge(ctx, 3, 4))
		exec(t, `UPDATE users SET status = 'active' WHERE id = 4`)
		require.NoError(t, svc.ConfirmManualRecharge(ctx, 3, 4))
	})

	t.Run("consistent balance and details during confirmation", func(t *testing.T) {
		exec(t, `INSERT INTO manual_recharge_records(user_id,user_email,amount,platform,recipient,redeem_code_id,receipt_status)
			VALUES (5,'test',4,'wechat','鹏',6,'pending')`)
		// Pause the reader between fetching account balances and fetching records.
		lock, err := db.Begin()
		require.NoError(t, err)
		defer func() { _ = lock.Rollback() }()
		_, err = lock.Exec("LOCK TABLE manual_recharge_deductions IN ACCESS EXCLUSIVE MODE")
		require.NoError(t, err)
		done := make(chan error, 1)
		var snapshot *ManualRechargeStats
		go func() {
			var readErr error
			snapshot, readErr = svc.GetManualRechargeStats(ctx, ManualRechargeFilter{Recipient: "鹏", ReceiptStatus: "pending"})
			done <- readErr
		}()
		require.Eventually(t, func() bool {
			var waiting bool
			return db.QueryRow(`SELECT EXISTS (SELECT 1 FROM pg_locks WHERE relation = 'manual_recharge_deductions'::regclass AND NOT granted)`).Scan(&waiting) == nil && waiting
		}, 5*time.Second, 10*time.Millisecond)
		require.NoError(t, svc.ConfirmManualRecharge(ctx, 6, 2))
		require.NoError(t, lock.Commit())
		require.NoError(t, <-done)
		require.Contains(t, snapshot.Accounts, ManualRechargeAccount{"鹏", 18.25})
		require.Equal(t, int64(1), snapshot.Total)
		require.Len(t, snapshot.Items, 1)
		require.Equal(t, 4.0, snapshot.Amount)
	})

	t.Run("concurrent automatic and manual confirmation with deduction", func(t *testing.T) {
		var before float64
		require.NoError(t, db.QueryRow("SELECT balance FROM manual_recharge_accounts WHERE recipient='鹏'").Scan(&before))
		exec(t, `INSERT INTO manual_recharge_records(id,user_id,user_email,amount,platform,recipient,redeem_code_id,receipt_status,created_at)
			VALUES (7,5,'test',3.01,'wechat','鹏',7,'pending',NOW()-interval '72 hours'),
			       (8,5,'test',4.02,'wechat','杰',8,'pending',NOW()-interval '73 hours')`)
		start := make(chan struct{})
		workers := make(chan error, 3)
		for range 2 {
			go func() {
				<-start
				_, err := db.Exec(autoConfirmReceiptsSQL)
				workers <- err
			}()
		}
		go func() {
			<-start
			workers <- svc.DeductManualRecharge(ctx, "鹏", 2, "test", nil, "")
		}()
		close(start)
		// The click either claims the overdue receipt as auto or loses to a worker.
		if err := svc.ConfirmManualRecharge(ctx, 7, 2); err != nil {
			require.Equal(t, "RECEIPT_NOT_CONFIRMABLE", infraerrors.Reason(err))
		}
		for range 3 {
			require.NoError(t, <-workers)
		}
		snapshot, err := svc.GetManualRechargeStats(ctx, ManualRechargeFilter{ReceiptStatus: "credited"})
		require.NoError(t, err)
		require.Contains(t, snapshot.Accounts, ManualRechargeAccount{"鹏", before + 1.01})
		require.Contains(t, snapshot.Accounts, ManualRechargeAccount{"杰", 4.02})
		require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM manual_recharge_records WHERE id IN (7,8) AND receipt_status='auto' AND confirmed_by IS NULL AND confirmed_at IS NOT NULL").Scan(&count))
		require.Equal(t, 2, count)
	})

	t.Run("aggregate balance can exceed individual recharge limit", func(t *testing.T) {
		exec(t, `INSERT INTO manual_recharge_records(id,user_id,user_email,amount,platform,recipient,redeem_code_id,receipt_status,created_at)
			VALUES (9,5,'test',600000000000,'wechat','鹏',9,'pending',NOW()-interval '73 hours'),
			       (10,6,'test',600000000000,'wechat','鹏',10,'pending',NOW()-interval '73 hours'),
			       (11,7,'test',10,'wechat','杰',11,'pending',NOW()-interval '73 hours')`)
		_, err := db.Exec(autoConfirmReceiptsSQL)
		require.NoError(t, err)
		require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM manual_recharge_records WHERE id IN (9,10,11) AND receipt_status='auto'").Scan(&count))
		require.Equal(t, 3, count)
	})
}

//go:build integration

package repository

import (
	"crypto/sha256"
	"fmt"
	"testing"

	dbmigrations "github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

func TestMigration262BackfillsNormalizedRegistrationIPs(t *testing.T) {
	tx := testTx(t)
	_, err := tx.Exec(`CREATE TEMP TABLE audit_logs (
		id BIGINT PRIMARY KEY, client_ip TEXT, created_at TIMESTAMPTZ, action TEXT, status_code INT
	) ON COMMIT DROP;
	INSERT INTO audit_logs VALUES
		(1, '192.0.2.1', NOW(), 'auth.register', 200),
		(2, '::ffff:192.0.2.1', NOW(), 'auth.register', 200),
		(3, '2001:0DB8:0000::1', NOW(), 'auth.register', 200),
		(4, 'invalid', NOW(), 'auth.register', 200),
		(5, '192.0.2.1', CURRENT_DATE - 1, 'auth.register', 200),
		(6, '192.0.2.1', NOW(), 'auth.register', 400),
		(7, '192.0.2.1', NOW(), 'auth.login', 200)`)
	require.NoError(t, err)
	migration, err := dbmigrations.FS.ReadFile("262_registration_ip_limits.sql")
	require.NoError(t, err)
	for range 2 {
		_, err = tx.Exec(string(migration))
		require.NoError(t, err)
	}
	for ip, want := range map[string]int{"192.0.2.1": 2, "2001:db8::1": 1} {
		var count int
		err = tx.QueryRow(`SELECT COUNT(*) FROM registration_ip_limits
			WHERE ip_hash = $1 AND registered_on = CURRENT_DATE AND user_id BETWEEN -7 AND -1`,
			fmt.Sprintf("%x", sha256.Sum256([]byte(ip)))).Scan(&count)
		require.NoError(t, err)
		require.Equal(t, want, count)
	}
}

func TestMigration263OnlyUpdatesOldThirdSupportQQ(t *testing.T) {
	tx := testTx(t)
	migration, err := dbmigrations.FS.ReadFile("263_update_third_support_qq.sql")
	require.NoError(t, err)
	for before, want := range map[string]string{
		"客服一qq：123\n客服二qq：456\n客服三qq：652794549":       "客服一qq：123\n客服二qq：456\n客服三qq：3652794549",
		"客服一 QQ: 652794549\r\n客服三 QQ: 652794549 (在线)": "客服一 QQ: 652794549\r\n客服三 QQ: 3652794549 (在线)",
		"客服三qq：6527945490":                            "客服三qq：6527945490",
		"客服三qq：123456":                                "客服三qq：123456",
	} {
		_, err = tx.Exec(`INSERT INTO settings (key, value) VALUES ('contact_info', $1)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`, before)
		require.NoError(t, err)
		for range 2 {
			_, err = tx.Exec(string(migration))
			require.NoError(t, err)
		}
		var got string
		require.NoError(t, tx.QueryRow("SELECT value FROM settings WHERE key = 'contact_info'").Scan(&got))
		require.Equal(t, want, got)
	}
}

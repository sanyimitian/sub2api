package repository

import (
	"context"
	"database/sql"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.RegistrationIPRepository = (*userRepository)(nil)

func (r *userRepository) CheckRegistrationIPLimit(ctx context.Context, hash string) error {
	if hash == "" {
		return service.ErrServiceUnavailable
	}
	return checkRegistrationIPLimit(ctx, clientFromContext(ctx, r.client), hash, timezone.Now().Format(time.DateOnly))
}

// 同一次查询读取当前配置和当日用量。调整上限不会重置已用名额。
func checkRegistrationIPLimit(ctx context.Context, client *dbent.Client, hash, day string) error {
	rows, err := client.QueryContext(ctx, `SELECT
 (SELECT COUNT(*) FROM registration_ip_limits WHERE ip_hash = $1 AND registered_on = $2),
 COALESCE((SELECT value FROM settings WHERE key = $3), '')`,
		hash, day, service.SettingKeyRegistrationIPDailyLimit)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return sql.ErrNoRows
	}
	var count int
	var raw string
	if err := rows.Scan(&count, &raw); err != nil {
		return err
	}
	if count >= service.ParseRegistrationIPDailyLimit(raw) {
		return service.ErrRegistrationIPLimit
	}
	return rows.Err()
}

// 持有同 IP 的事务锁后复查。用户创建失败时，名额随事务回滚。
func claimRegistrationIP(ctx context.Context, client *dbent.Client, hash string, userID int64, createdAt time.Time) error {
	day := createdAt.In(timezone.Location()).Format(time.DateOnly)
	if err := checkRegistrationIPLimit(ctx, client, hash, day); err != nil {
		return err
	}
	if _, err := client.ExecContext(ctx, "DELETE FROM registration_ip_limits WHERE ip_hash = $1 AND registered_on < $2", hash, day); err != nil {
		return err
	}
	_, err := client.ExecContext(ctx, "INSERT INTO registration_ip_limits (ip_hash, registered_on, user_id) VALUES ($1, $2, $3)", hash, day, userID)
	return err
}

// 仅 OAuth 注册补偿时调用，旧的失败请求不能释放其他账号的额度。
func (r *userRepository) ReleaseRegistrationIP(ctx context.Context, userID int64) error {
	_, err := clientFromContext(ctx, r.client).ExecContext(ctx, "DELETE FROM registration_ip_limits WHERE user_id = $1", userID)
	return err
}

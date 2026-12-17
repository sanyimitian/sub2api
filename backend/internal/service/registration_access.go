package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/netip"
	"strconv"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"golang.org/x/net/idna"
)

var ErrRegistrationIPLimit = infraerrors.TooManyRequests("REGISTRATION_IP_LIMIT", "当前 IP 地址已超过今日注册数量限制。如需注册更多账号，请联系管理员代为注册。")

type RegistrationIPRepository interface {
	CheckRegistrationIPLimit(ctx context.Context, hash string) error
	ReleaseRegistrationIP(ctx context.Context, userID int64) error
}

// ParseRegistrationIPDailyLimit 兼容未配置该限制的旧站点。
func ParseRegistrationIPDailyLimit(value string) int {
	limit, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || limit < 1 {
		return 1
	}
	return limit
}

// 系统为第三方身份生成的占位邮箱只供内部使用，普通注册入口已通过 isReservedEmail 拒绝。
func isExampleRegistrationEmail(email string) bool {
	if isReservedEmail(email) {
		return false
	}
	domain := strings.TrimSpace(email[strings.LastIndexByte(email, '@')+1:])
	ascii, err := idna.Lookup.ToASCII(domain)
	if err != nil {
		return true
	}
	domain = "." + strings.TrimRight(ascii, ".")
	for _, suffix := range []string{".example.com", ".example.net", ".example.org", ".example", ".invalid", ".test", ".localhost"} {
		if strings.HasSuffix(domain, suffix) {
			return true
		}
	}
	return false
}

func registrationIPHash(ctx context.Context) string {
	binding := SessionBindingFromContext(ctx)
	if binding == nil {
		return ""
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(binding.IP))
	if err != nil {
		return ""
	}
	digest := sha256.Sum256([]byte(addr.Unmap().WithZone("").String()))
	return hex.EncodeToString(digest[:])
}

// 在消耗验证码和发放权益之前预检。最终的原子占用由用户仓储在创建事务内完成。
func (s *AuthService) checkRegistrationAccess(ctx context.Context, email string) error {
	if isExampleRegistrationEmail(email) {
		return ErrEmailBlocked
	}
	repo, ok := s.userRepo.(RegistrationIPRepository)
	if !ok {
		// 与邮箱域名配额相同，连接数据库的服务必须提供注册限制能力。
		if s.entClient != nil {
			return ErrServiceUnavailable
		}
		return nil
	}
	err := repo.CheckRegistrationIPLimit(ctx, registrationIPHash(ctx))
	if err != nil && !errors.Is(err, ErrRegistrationIPLimit) {
		return ErrServiceUnavailable.WithCause(err)
	}
	return err
}

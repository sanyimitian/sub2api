//go:build unit

package service_test

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestRegistrationExampleDomains(t *testing.T) {
	svc, _, _ := newAuthServiceWithEnt(t, map[string]string{service.SettingKeyRegistrationEnabled: "true"}, nil)
	ctx := service.WithSessionBinding(context.Background(), &service.SessionBinding{IP: "192.0.2.1"})
	for _, email := range []string{"a@example.com", "a@Example.NET", "a@sub.example.org", "a@example.com.", "a@ＥＸＡＭＰＬＥ。com", "a@foo.example", "a@foo.test", "a@foo.invalid", "a@localhost"} {
		_, _, err := svc.Register(ctx, email, "Password123")
		require.ErrorIs(t, err, service.ErrEmailBlocked, email)
		_, err = svc.SendVerifyCodeAsync(ctx, email)
		require.ErrorIs(t, err, service.ErrEmailBlocked, email)
	}
	_, _, err := svc.Register(ctx, "a@myexample.com", "Password123")
	require.NoError(t, err)
}

func TestRegistrationIPDailyLimit(t *testing.T) {
	svc, repo, client := newAuthServiceWithEnt(t, map[string]string{service.SettingKeyRegistrationEnabled: "true"}, nil)
	settings := repository.NewSettingRepository(client)
	const key = service.SettingKeyRegistrationIPDailyLimit
	ctx := service.WithSessionBinding(context.Background(), &service.SessionBinding{IP: "192.0.2.1"})
	mapped := service.WithSessionBinding(context.Background(), &service.SessionBinding{IP: "::ffff:192.0.2.1"})
	other := service.WithSessionBinding(context.Background(), &service.SessionBinding{IP: "2001:db8::1"})
	_, _, err := svc.Register(context.Background(), "one@mailbox.com", "Password123")
	require.ErrorIs(t, err, service.ErrServiceUnavailable)
	_, first, err := svc.Register(ctx, "one@mailbox.com", "Password123")
	require.NoError(t, err)
	_, _, err = svc.Register(mapped, "two@mailbox.com", "Password123")
	require.ErrorIs(t, err, service.ErrRegistrationIPLimit)
	require.ErrorIs(t, svc.SendVerifyCode(ctx, "two@mailbox.com"), service.ErrRegistrationIPLimit)
	_, _, err = svc.LoginOrRegisterOAuth(ctx, "two@mailbox.com", "two")
	require.ErrorIs(t, err, service.ErrRegistrationIPLimit)
	_, existing, err := svc.LoginOrRegisterOAuth(ctx, first.Email, "one")
	require.NoError(t, err)
	require.Equal(t, first.ID, existing.ID)
	require.NoError(t, repo.Create(ctx, &service.User{Email: "admin-created@mailbox.com", PasswordHash: "hash", Role: service.RoleUser, Status: service.StatusActive}))

	_, _, err = svc.Register(other, first.Email, "Password123")
	require.ErrorIs(t, err, service.ErrEmailExists)
	_, _, err = svc.Register(other, "other@mailbox.com", "Password123")
	require.NoError(t, err)

	require.NoError(t, settings.Set(ctx, key, "2"))
	_, second, err := svc.LoginOrRegisterOAuth(mapped, "two@mailbox.com", "two")
	require.NoError(t, err)
	_, _, err = svc.Register(ctx, "three@mailbox.com", "Password123")
	require.ErrorIs(t, err, service.ErrRegistrationIPLimit)
	require.NoError(t, svc.RollbackOAuthEmailAccountCreation(ctx, second.ID, ""))
	require.NoError(t, settings.Set(ctx, key, "1"))
	_, _, err = svc.Register(ctx, "three@mailbox.com", "Password123")
	require.ErrorIs(t, err, service.ErrRegistrationIPLimit)
	require.NoError(t, settings.Set(ctx, key, "2"))
	_, _, err = svc.Register(ctx, "three@mailbox.com", "Password123")
	require.NoError(t, err)
	require.NoError(t, repo.Delete(ctx, first.ID))
	_, _, err = svc.Register(ctx, "four@mailbox.com", "Password123")
	require.ErrorIs(t, err, service.ErrRegistrationIPLimit)

	_, err = client.ExecContext(ctx, "UPDATE registration_ip_limits SET registered_on = '2000-01-01'")
	require.NoError(t, err)
	_, _, err = svc.Register(ctx, "four@mailbox.com", "Password123")
	require.NoError(t, err)
}

func TestRegistrationIPRollbackIsAtomic(t *testing.T) {
	svc, repo, client := newAuthServiceWithEnt(t, map[string]string{service.SettingKeyRegistrationEnabled: "true"}, nil)
	ctx := service.WithSessionBinding(context.Background(), &service.SessionBinding{IP: "192.0.2.1"})
	_, user, err := svc.LoginOrRegisterOAuth(ctx, "rollback@mailbox.com", "rollback")
	require.NoError(t, err)
	_, err = client.ExecContext(ctx, "CREATE TRIGGER reject_release BEFORE DELETE ON registration_ip_limits BEGIN SELECT RAISE(ABORT, 'release failed'); END")
	require.NoError(t, err)
	require.ErrorContains(t, svc.RollbackOAuthEmailAccountCreation(ctx, user.ID, ""), "release failed")
	_, err = repo.GetByID(ctx, user.ID)
	require.NoError(t, err)
	require.ErrorIs(t, svc.SendVerifyCode(ctx, "new@mailbox.com"), service.ErrRegistrationIPLimit)
	_, err = client.ExecContext(ctx, "DROP TRIGGER reject_release")
	require.NoError(t, err)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	require.NoError(t, svc.RollbackOAuthEmailAccountCreation(canceled, user.ID, ""))
	_, _, err = svc.Register(ctx, "new@mailbox.com", "Password123")
	require.NoError(t, err)
}

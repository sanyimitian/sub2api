package repository

import (
	"context"
	"fmt"
	"testing"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestRegistrationIPConcurrentClaimsAndRollback(t *testing.T) {
	ctx := context.Background()
	repo, client := newUserEntRepo(t)
	_, err := client.ExecContext(ctx, "CREATE TABLE registration_ip_limits (ip_hash TEXT NOT NULL, registered_on DATE NOT NULL, user_id BIGINT PRIMARY KEY)")
	require.NoError(t, err)
	require.NoError(t, NewSettingRepository(client).Set(ctx, service.SettingKeyRegistrationIPDailyLimit, "2"))
	newUser := func(i int) *service.User {
		return &service.User{
			Email: fmt.Sprintf("user%d@mailbox.com", i), RegistrationIPHash: "same-ip",
			PasswordHash: "hash", Role: service.RoleUser, Status: service.StatusActive,
		}
	}
	tx, err := client.Tx(ctx)
	require.NoError(t, err)
	require.NoError(t, repo.Create(dbent.NewTxContext(ctx, tx), newUser(0)))
	require.NoError(t, tx.Rollback())

	start := make(chan struct{})
	results := make(chan error, 6)
	for i := 1; i <= cap(results); i++ {
		go func() {
			<-start
			results <- repo.CreateWithEmailAliasGuard(ctx, newUser(i))
		}()
	}
	close(start)
	successes := 0
	for range cap(results) {
		if err := <-results; err == nil {
			successes++
		} else {
			require.ErrorIs(t, err, service.ErrRegistrationIPLimit)
		}
	}
	require.Equal(t, 2, successes)
	require.Equal(t, 2, client.User.Query().CountX(ctx))
}

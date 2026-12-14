package repository

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestSupportPresenceSharedRenewalAndExpiry(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	customer, admin := NewSupportPresenceCache(client), NewSupportPresenceCache(client)
	ctx := context.Background()

	require.NoError(t, customer.Touch(ctx, 7))
	require.NoError(t, customer.Touch(ctx, 8))
	server.FastForward(2 * time.Minute)
	require.NoError(t, customer.Touch(ctx, 7))
	server.FastForward(time.Minute)
	got, err := admin.Online(ctx, 7)
	require.NoError(t, err)
	require.True(t, got)
	got, err = admin.Online(ctx, 8)
	require.NoError(t, err)
	require.False(t, got)

	// An administrator checking the customer does not extend their presence.
	server.FastForward(2 * time.Minute)
	got, err = admin.Online(ctx, 7)
	require.NoError(t, err)
	require.False(t, got)
	require.Empty(t, server.Keys())
}

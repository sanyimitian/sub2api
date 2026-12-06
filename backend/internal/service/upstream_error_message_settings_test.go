//go:build unit

package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type upstreamMessageSettingsRepo struct {
	SettingRepository
	mu                sync.Mutex
	raw               string
	readErr, writeErr error
	reads, writes     int
}

func (r *upstreamMessageSettingsRepo) GetValue(context.Context, string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads++
	if r.readErr != nil {
		return "", r.readErr
	}
	if r.raw == "" {
		return "", ErrSettingNotFound
	}
	return r.raw, nil
}

func (r *upstreamMessageSettingsRepo) Set(_ context.Context, _ string, raw string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.writes++
	if r.writeErr != nil {
		return r.writeErr
	}
	r.raw = raw
	return nil
}

type upstreamMessageNotifier struct {
	ErrorPassthroughCache
	handler       func()
	err           error
	notifications int
}

func (n *upstreamMessageNotifier) SubscribeUpdates(_ context.Context, handler func()) {
	n.handler = handler
}
func (n *upstreamMessageNotifier) NotifyUpdate(context.Context) error {
	n.notifications++
	return n.err
}

func TestUpstreamErrorSettingsSaveAppliesImmediatelyAndSurvivesRestart(t *testing.T) {
	preserveUpstreamErrorAllowlistForTest(t)
	ctx := context.Background()
	message := "当前请求因上游 CYB 被拒绝"
	cfg := &config.Config{Gateway: config.GatewayConfig{UpstreamErrorMessageAllowlist: []string{message}}}
	repo := &upstreamMessageSettingsRepo{}
	notifier := &upstreamMessageNotifier{}
	svc := NewUpstreamErrorMessageService(repo, notifier, cfg)
	initial, err := svc.Get(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{message}, initial.Messages)
	require.Zero(t, repo.writes, "reading file defaults must not persist them")

	other := "当前对话因上游 CYB 已锁定"
	saved, err := svc.Save(ctx, []string{"  " + other + "  ", other, ""})
	require.NoError(t, err)
	require.Equal(t, []string{other}, saved.Messages)
	saved.Messages[0] = message // returned arrays cannot mutate the active snapshot
	for i := 0; i < 100; i++ {
		require.Equal(t, other, SanitizeUpstreamErrorMessageForClient(other))
		require.Equal(t, upstreamClientErrorMessage, SanitizeUpstreamErrorMessageForClient(message))
	}
	require.Equal(t, 1, repo.reads, "forwarding errors must never access the repository")
	require.Equal(t, 1, notifier.notifications)

	restarted := NewUpstreamErrorMessageService(repo, nil, cfg)
	restored, err := restarted.Get(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{other}, restored.Messages)
	require.Equal(t, other, SanitizeUpstreamErrorMessageForClient(other))
	_, err = restarted.Save(ctx, []string{})
	require.NoError(t, err)
	require.Equal(t, "[]", repo.raw)
	restarted = NewUpstreamErrorMessageService(repo, nil, cfg)
	restored, err = restarted.Get(ctx)
	require.NoError(t, err)
	require.Empty(t, restored.Messages, "an explicitly empty DB value must override file defaults")
	require.Equal(t, upstreamClientErrorMessage, SanitizeUpstreamErrorMessageForClient(message))
}

func TestUpstreamErrorSettingsFailuresKeepLastGoodSnapshot(t *testing.T) {
	preserveUpstreamErrorAllowlistForTest(t)
	message := "当前请求因上游 CYB 被拒绝"
	repo := &upstreamMessageSettingsRepo{}
	svc := NewUpstreamErrorMessageService(repo, nil, nil)
	_, err := svc.Save(context.Background(), []string{message})
	require.NoError(t, err)
	repo.writeErr = errors.New("write failed")
	_, err = svc.Save(context.Background(), nil)
	require.Error(t, err)
	require.Equal(t, message, SanitizeUpstreamErrorMessageForClient(message))
	repo.readErr = errors.New("read failed")
	_, err = svc.Get(context.Background())
	require.Error(t, err)
	require.Equal(t, message, SanitizeUpstreamErrorMessageForClient(message))
	repo.readErr = nil
	for _, raw := range []string{"null", "{}", `{"messages":[]}`, `[`, `[1]`, `["line\nbreak"]`} {
		repo.raw = raw
		_, err = svc.Get(context.Background())
		require.Error(t, err, raw)
		require.Equal(t, message, SanitizeUpstreamErrorMessageForClient(message))
	}
}

func TestUpstreamErrorSettingsRejectInvalidInputBeforeWriting(t *testing.T) {
	preserveUpstreamErrorAllowlistForTest(t)
	repo := &upstreamMessageSettingsRepo{}
	svc := NewUpstreamErrorMessageService(repo, nil, nil)
	for _, messages := range [][]string{make([]string, 201), {strings.Repeat("中", 2001)}, {"第一行\n第二行"}, {"第一行\r第二行"}} {
		_, err := svc.Save(context.Background(), messages)
		require.Error(t, err)
	}
	require.Zero(t, repo.writes)
}

func TestUpstreamErrorSettingsNotificationsAndMissedNotificationRecovery(t *testing.T) {
	preserveUpstreamErrorAllowlistForTest(t)
	repo := &upstreamMessageSettingsRepo{raw: "[]"}
	notifier := &upstreamMessageNotifier{err: errors.New("Redis offline")}
	svc := NewUpstreamErrorMessageService(repo, notifier, nil)
	svc.start(10 * time.Millisecond)
	t.Cleanup(svc.Stop)
	message := "当前对话因上游 CYB 已锁定"
	// Simulate another instance saving, then sending a Pub/Sub notification.
	require.NoError(t, repo.Set(context.Background(), "", `["`+message+`"]`))
	notifier.handler()
	require.Equal(t, message, SanitizeUpstreamErrorMessageForClient(message))
	// A lost notification must still converge in the background.
	require.NoError(t, repo.Set(context.Background(), "", "[]"))
	require.Eventually(t, func() bool {
		return SanitizeUpstreamErrorMessageForClient(message) == upstreamClientErrorMessage
	}, time.Second, time.Millisecond)
	// Redis failure does not undo a durable save or prevent immediate local effect.
	_, err := svc.Save(context.Background(), []string{message})
	require.NoError(t, err)
	require.Equal(t, message, SanitizeUpstreamErrorMessageForClient(message))
}

func BenchmarkUpstreamErrorMessageFilter(b *testing.B) {
	original := upstreamClientErrorAllowlist.Load()
	b.Cleanup(func() { upstreamClientErrorAllowlist.Store(original) })
	storeUpstreamErrorMessageAllowlist([]string{"当前请求因上游 CYB 被拒绝"})
	for _, message := range []string{"Upstream request failed", "站点出错了，请稍后重试", "当前请求因上游 CYB 被拒绝"} {
		b.Run(message, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				SanitizeUpstreamErrorMessageForClient(message)
			}
		})
	}
}

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

const upstreamErrorMessageAllowlistSettingKey = "upstream_error_message_allowlist"

type UpstreamErrorMessageSettings struct {
	Messages []string `json:"messages"`
}

// UpstreamErrorMessageService manages persistence and background synchronization.
// Only the immutable atomic snapshot is used while forwarding client errors.
type UpstreamErrorMessageService struct {
	repo     SettingRepository
	notifier ErrorPassthroughCache
	defaults []string
	mu       sync.Mutex // Serialize reads + publication with saves to prevent stale overwrites.
	cancel   context.CancelFunc
	done     chan struct{}
}

func NewUpstreamErrorMessageService(repo SettingRepository, notifier ErrorPassthroughCache, cfg *config.Config) *UpstreamErrorMessageService {
	s := &UpstreamErrorMessageService{repo: repo, notifier: notifier}
	if cfg != nil {
		s.defaults = append([]string{}, cfg.Gateway.UpstreamErrorMessageAllowlist...)
	}
	storeUpstreamErrorMessageAllowlist(s.defaults)
	return s
}

func normalizeUpstreamErrorMessageAllowlist(messages []string) ([]string, error) {
	invalid := func() ([]string, error) {
		return nil, infraerrors.BadRequest("INVALID_UPSTREAM_ERROR_ALLOWLIST", "Use at most 200 messages, each on one line and at most 2000 characters")
	}
	if len(messages) > 200 {
		return invalid()
	}
	result := make([]string, 0, len(messages))
	seen := make(map[string]struct{}, len(messages))
	for _, message := range messages {
		message = strings.TrimSpace(message)
		if message == "" {
			continue
		}
		if !utf8.ValidString(message) || utf8.RuneCountInString(message) > 2000 || strings.ContainsAny(message, "\r\n") {
			return invalid()
		}
		if _, exists := seen[message]; !exists {
			seen[message] = struct{}{}
			result = append(result, message)
		}
	}
	return result, nil
}

// Get also reconciles the local snapshot. A failed read leaves the last good
// snapshot intact, and must not appear to the admin as a successful empty list.
func (s *UpstreamErrorMessageService) Get(ctx context.Context) (*UpstreamErrorMessageSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := s.repo.GetValue(ctx, upstreamErrorMessageAllowlistSettingKey)
	var messages []string
	if errors.Is(err, ErrSettingNotFound) {
		messages = s.defaults
	} else if err != nil {
		return nil, err
	} else if err := json.Unmarshal([]byte(raw), &messages); err != nil || messages == nil {
		return nil, fmt.Errorf("invalid stored upstream error message allowlist")
	}
	messages, err = normalizeUpstreamErrorMessageAllowlist(messages)
	if err != nil {
		return nil, err
	}
	storeUpstreamErrorMessageAllowlist(messages)
	return &UpstreamErrorMessageSettings{Messages: messages}, nil
}

func (s *UpstreamErrorMessageService) Save(ctx context.Context, messages []string) (*UpstreamErrorMessageSettings, error) {
	messages, err := normalizeUpstreamErrorMessageAllowlist(messages)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(messages)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	err = s.repo.Set(ctx, upstreamErrorMessageAllowlistSettingKey, string(raw))
	if err == nil {
		storeUpstreamErrorMessageAllowlist(messages)
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	// Reuse the error-policy notification channel; no Redis access on requests.
	if s.notifier != nil {
		notifyCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := s.notifier.NotifyUpdate(notifyCtx); err != nil {
			logger.LegacyPrintf("service.upstream_error_message", "Notify failed; background reconciliation will retry: %v", err)
		}
	}
	return &UpstreamErrorMessageSettings{Messages: messages}, nil
}

func (s *UpstreamErrorMessageService) refresh(ctx context.Context) {
	readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if _, err := s.Get(readCtx); err != nil && ctx.Err() == nil {
		logger.LegacyPrintf("service.upstream_error_message", "Refresh failed; keeping current allowlist: %v", err)
	}
}

// start is called once by the provider. Periodic reconciliation repairs missed
// Pub/Sub notifications and failed startup reads without delaying client traffic.
func (s *UpstreamErrorMessageService) start(interval time.Duration) {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.done = make(chan struct{})
	if s.notifier != nil {
		s.notifier.SubscribeUpdates(ctx, func() { s.refresh(ctx) })
	}
	s.refresh(ctx)
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.refresh(ctx)
			}
		}
	}()
}

func (s *UpstreamErrorMessageService) Stop() {
	if s.cancel != nil {
		s.cancel()
		<-s.done
	}
}

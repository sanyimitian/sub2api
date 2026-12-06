package service

import (
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const upstreamClientErrorMessage = "Upstream request failed"

type upstreamErrorMessageAllowlist struct {
	messages map[string]struct{}
}

// Client error writers share an immutable process-wide snapshot. Admin saves
// atomically replace it; the request path never reads the database or Redis.
var upstreamClientErrorAllowlist atomic.Pointer[upstreamErrorMessageAllowlist]

func configureUpstreamErrorMessageAllowlist(cfg *config.Config) {
	var messages []string
	if cfg != nil {
		messages = cfg.Gateway.UpstreamErrorMessageAllowlist
	}
	storeUpstreamErrorMessageAllowlist(messages)
}

func storeUpstreamErrorMessageAllowlist(messages []string) {
	allowlist := &upstreamErrorMessageAllowlist{messages: make(map[string]struct{})}
	for _, message := range messages {
		if message = strings.TrimSpace(message); message != "" {
			allowlist.messages[message] = struct{}{}
		}
	}
	upstreamClientErrorAllowlist.Store(allowlist)
}

// SanitizeUpstreamErrorMessageForClient hides upstream messages containing Han
// characters unless the entire message matches the configured allowlist (only
// surrounding whitespace is ignored). Apply only to client-bound errors, after
// logging and retry classification: language is a display filter, not an error
// classification. An allowlist match preserves the original message.
func SanitizeUpstreamErrorMessageForClient(message string) string {
	for _, r := range message {
		if unicode.Is(unicode.Han, r) {
			if allowlist := upstreamClientErrorAllowlist.Load(); allowlist != nil {
				if _, allowed := allowlist.messages[strings.TrimSpace(message)]; allowed {
					return message
				}
			}
			return upstreamClientErrorMessage
		}
	}
	return message
}

// sanitizeUpstreamErrorJSONForClient edits only known error message fields in
// a confirmed error payload. SetBytes allocates a copy, preserving the original
// for diagnostics. The bool reports whether all edits succeeded.
func sanitizeUpstreamErrorJSONForClient(payload []byte) ([]byte, bool) {
	if !gjson.ValidBytes(payload) {
		return payload, true
	}
	updated := payload
	for _, path := range []string{"response.error.message", "error.message", "message", "response.error", "error"} {
		value := gjson.GetBytes(updated, path)
		if value.Type != gjson.String {
			continue
		}
		message := SanitizeUpstreamErrorMessageForClient(value.Str)
		if message == value.Str {
			continue
		}
		next, err := sjson.SetBytes(updated, path, message)
		if err != nil {
			return payload, false
		}
		updated = next
	}
	return updated, true
}

// sanitizeOpenAIErrorEventForClient is shared by HTTP SSE and WebSocket output.
// Normal response text, tool results and successful events are never filtered.
func sanitizeOpenAIErrorEventForClient(payload []byte, eventType string) ([]byte, bool) {
	if eventType != "response.failed" && eventType != "error" {
		return payload, true
	}
	updated, ok := stripOpenAISafetyReviewDetailsForClientEvent(payload, eventType)
	if !ok {
		return payload, false
	}
	return sanitizeUpstreamErrorJSONForClient(updated)
}

func sanitizeOpenAIFailedResponseForClient(payload []byte) []byte {
	if gjson.GetBytes(payload, "status").String() != "failed" {
		return payload
	}
	updated := stripOpenAISafetyReviewDetailsFromFailedResponseForClient(payload)
	if sanitized, ok := sanitizeUpstreamErrorJSONForClient(updated); ok {
		return sanitized
	}
	return updated
}

package service

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const OpenAIForceUpstreamStreamExtraKey = "openai_force_upstream_stream"

// IsOpenAIForceUpstreamStreamEnabled opts an API-key account into streaming
// HTTP Responses upstreams. The client's requested response format is retained.
func (a *Account) IsOpenAIForceUpstreamStreamEnabled() bool {
	return a != nil && a.IsOpenAIApiKey() && a.Extra[OpenAIForceUpstreamStreamExtraKey] == true
}

func shouldForceOpenAIUpstreamStream(account *Account, c *gin.Context) bool {
	// Compact uses a unary protocol even when the ordinary Responses endpoint
	// on the same account only accepts streaming requests.
	return account.IsOpenAIForceUpstreamStreamEnabled() && !isOpenAIResponsesCompactPath(c)
}

func forceOpenAIUpstreamStreamBody(account *Account, c *gin.Context, body []byte) ([]byte, error) {
	if !shouldForceOpenAIUpstreamStream(account, c) || gjson.GetBytes(body, "stream").Bool() {
		return body, nil
	}
	updated, err := sjson.SetBytes(body, "stream", true)
	if err != nil {
		return nil, fmt.Errorf("enable upstream Responses streaming: %w", err)
	}
	return updated, nil
}

// A buffered client response is complete at the SSE terminal frame, even if
// the upstream leaves its connection open or resets it immediately afterwards.
// ReadUpstreamResponseBody still enforces the existing total body limit.
type openAIForcedStreamReader struct {
	body       io.ReadCloser
	parser     openAICompatSSEFrameParser
	line       []byte
	idle       time.Duration
	terminal   bool
	formatSeen bool
	jsonBody   bool
}

func (r *openAIForcedStreamReader) Read(p []byte) (int, error) {
	if r.terminal {
		return 0, io.EOF
	}
	var timedOut atomic.Bool
	var timer *time.Timer
	if r.idle > 0 {
		timer = time.AfterFunc(r.idle, func() {
			timedOut.Store(true)
			_ = r.body.Close()
		})
	}
	n, err := r.body.Read(p)
	if timer != nil {
		timer.Stop()
	}
	if timedOut.Load() {
		return 0, fmt.Errorf("upstream Responses stream idle timeout")
	}
	if !r.formatSeen {
		if prefix := bytes.TrimSpace(p[:n]); len(prefix) > 0 {
			r.formatSeen = true
			r.jsonBody = prefix[0] == '{' || prefix[0] == '['
		}
	}
	if r.jsonBody {
		return n, err
	}
	start := 0
	for i, value := range p[:n] {
		if value != '\n' {
			continue
		}
		r.line = append(r.line, p[start:i]...)
		frame, ok := r.parser.AddLine(strings.TrimRight(string(r.line), "\r"))
		r.line = r.line[:0]
		start = i + 1
		if ok && openAIForcedStreamFrameIsTerminal(frame) {
			r.terminal = true
			return start, nil
		}
	}
	r.line = append(r.line, p[start:n]...)
	return n, err
}

func openAIForcedStreamFrameIsTerminal(frame openAICompatSSEFrame) bool {
	isTerminal := func(data string) bool {
		if strings.TrimSpace(data) == "[DONE]" {
			return true
		}
		switch effectiveOpenAISSEEventType([]byte(data), frame.EventType) {
		case "response.completed", "response.done", "response.failed", "response.incomplete", "response.cancelled", "response.canceled":
			return true
		default:
			return false
		}
	}
	if gjson.Valid(frame.Data) {
		return isTerminal(frame.Data)
	}
	// Match forEachOpenAISSEFrame's compatibility with providers that place
	// several independent JSON data lines in one frame.
	for _, data := range strings.Split(frame.Data, "\n") {
		if isTerminal(data) {
			return true
		}
	}
	return false
}

func (s *OpenAIGatewayService) readOpenAINonStreamingResponseBody(resp *http.Response, c *gin.Context, account *Account) ([]byte, error) {
	if !shouldForceOpenAIUpstreamStream(account, c) {
		return ReadUpstreamResponseBody(resp.Body, s.cfg, c, openAITooLargeError)
	}
	reader := &openAIForcedStreamReader{body: resp.Body}
	if s.cfg != nil && s.cfg.Gateway.StreamDataIntervalTimeout > 0 {
		reader.idle = time.Duration(s.cfg.Gateway.StreamDataIntervalTimeout) * time.Second
	}
	body, err := ReadUpstreamResponseBody(reader, s.cfg, c, openAITooLargeError)
	if err != nil && !errors.Is(err, ErrUpstreamResponseBodyTooLarge) {
		return nil, s.writeOpenAINonStreamingProtocolError(resp, c, account, nil, "Upstream stream disconnected before a final response")
	}
	return body, err
}

func validOpenAIForcedStreamFinalResponse(body []byte) bool {
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		return false
	}
	// Missing status is accepted for compatible providers; an explicitly
	// nonterminal status must never become a successful synchronous reply.
	status := gjson.GetBytes(body, "status")
	if !status.Exists() {
		return true
	}
	switch status.String() {
	case "completed", "incomplete", "cancelled", "canceled":
		return true
	default:
		return false
	}
}

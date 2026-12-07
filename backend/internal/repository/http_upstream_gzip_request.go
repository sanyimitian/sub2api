package repository

import (
	"log/slog"
	"net/http"
	"strings"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
)

const (
	upstreamGzipMinBodyBytes = 16 << 10
	upstreamGzipMaxBodyBytes = 64 << 20
	upstreamGzipConcurrency  = 4
)

// Bound temporary copies and encoder work. Busy requests bypass compression.
var upstreamGzipSlots = make(chan struct{}, upstreamGzipConcurrency)

// Compress at the transport boundary so redirects and provider fallbacks retain
// the original replayable body and re-evaluate the destination's policy.
type upstreamRequestGzipTransport struct {
	base     http.RoundTripper
	upstream *httpUpstreamService
}

func (t *upstreamRequestGzipTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	out := t.upstream.gzipUpstreamRequestBody(req)
	// Capture the final payload on every round trip, including redirects and
	// uncompressed fallbacks. Request-level timing sees the original body.
	recordUpstreamRequestBodyBytes(out)
	return t.base.RoundTrip(out)
}

// Install one final-body boundary for account preferences, host defaults and
// payload metrics. The transport and original connection pool are shared.
func (s *httpUpstreamService) httpClientWithGzip(client *http.Client) *http.Client {
	if client == nil {
		return client
	}
	if _, ok := client.Transport.(*upstreamRequestGzipTransport); ok {
		return client
	}
	clone := *client
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	clone.Transport = &upstreamRequestGzipTransport{base: base, upstream: s}
	return &clone
}

// Account preferences override host defaults, preserving the existing account
// toggle's thresholds. The original body is never consumed on a skip.
func (s *httpUpstreamService) gzipUpstreamRequestBody(req *http.Request) *http.Request {
	if req == nil || req.URL == nil || req.Body == nil || req.GetBody == nil {
		return req
	}
	enabled, accountPreference := pkghttputil.RequestGzipPreference(req)
	if accountPreference && !enabled {
		return req
	}
	if !accountPreference && (s == nil || s.cfg == nil || !upstreamGzipHostAllowed(req.URL.Hostname(), s.cfg.Gateway.UpstreamGzipRequestHosts)) {
		return req
	}

	select {
	case upstreamGzipSlots <- struct{}{}:
	default:
		return req
	}
	defer func() { <-upstreamGzipSlots }()

	out := req.Clone(req.Context())
	var compressed bool
	if accountPreference {
		compressed = pkghttputil.GzipJSONRequest(out)
	} else {
		compressed = pkghttputil.GzipJSONRequestWithOptions(out, pkghttputil.GzipRequestOptions{
			MinBytes: upstreamGzipMinBodyBytes, MaxBytes: upstreamGzipMaxBodyBytes, MinSavingsPercent: 10,
		})
	}
	if !compressed {
		return req
	}
	slog.Info("upstream_request_gzip_compressed",
		"host", req.URL.Host,
		"raw_bytes", pkghttputil.OriginalRequestBodyBytes(out),
		"wire_bytes", out.ContentLength,
	)
	return out
}

// Match exact hostnames and "*.example.com" wildcards.
func upstreamGzipHostAllowed(host string, patterns []string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	for _, pattern := range patterns {
		pattern = strings.ToLower(strings.TrimSpace(pattern))
		if pattern == "" {
			continue
		}
		if strings.HasPrefix(pattern, "*.") {
			if strings.HasSuffix(host, pattern[1:]) {
				return true
			}
			continue
		}
		if host == pattern {
			return true
		}
	}
	return false
}

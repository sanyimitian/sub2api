package service

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

const generationTestMaxRetries = 3

func isGenerationRetryStatus(status int) bool {
	return status == http.StatusBadRequest || status == http.StatusBadGateway || status == http.StatusServiceUnavailable
}

// Retry only before parsing the stream, so callers see a single response and
// never replay a partially generated answer. All attempts share the plan deadline.
func doGenerationTestRequest(req *http.Request, send func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	ctx := req.Context()
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Transports can rewrite headers and compress the body. Keep the
		// original request as a template for subsequent attempts.
		current := req.Clone(ctx)
		if attempt > 1 {
			body, err := req.GetBody()
			if err != nil {
				return nil, err
			}
			current.Body = body
		}
		resp, err := send(current)
		if err != nil || resp == nil || !isGenerationRetryStatus(resp.StatusCode) || attempt > generationTestMaxRetries || req.GetBody == nil {
			return resp, err
		}
		_ = resp.Body.Close()
		if err := sleepWithContext(ctx, retryBackoffDelay(attempt)); err != nil {
			return nil, err
		}
	}
}

// Account connectivity probes use the same transports but must remain single-shot.
func doAccountTestRequest(c *gin.Context, req *http.Request, send func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	if accountTestGenerationPrompt(c) == "" {
		return send(req)
	}
	return doGenerationTestRequest(req, send)
}

func (s *AccountTestService) doAccountTestWithTLS(c *gin.Context, req *http.Request, account *Account) (*http.Response, error) {
	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	return doAccountTestRequest(c, req, func(r *http.Request) (*http.Response, error) {
		return s.httpUpstream.DoWithTLS(r, proxyURL, account.ID, account.Concurrency, s.tlsFPProfileService.ResolveTLSProfile(account))
	})
}

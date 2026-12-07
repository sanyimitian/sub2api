package service

import (
	"net/http"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
)

// Carry the account preference to the transport without rewriting the body.
// Missing/false is an explicit opt-out and overrides the host allowlist.
func prepareOpenAIRequestGzip(request *http.Request, account *Account) {
	if request == nil || account == nil || account.Platform != PlatformOpenAI || account.Type != AccountTypeAPIKey {
		return
	}
	*request = *pkghttputil.WithRequestGzipPreference(request, account.Extra["openai_request_gzip"] == true)
}

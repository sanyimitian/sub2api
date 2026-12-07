package httputil

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"mime"
	"net/http"
	"strings"
)

const (
	minGzipRequestBytes = 128 << 10
	maxGzipRequestBytes = 32 << 20
)

type requestOriginalBytesKey struct{}
type requestGzipPreferenceKey struct{}

type requestGzipPreference struct {
	enabled bool
	origin  string
}

// WithRequestGzipPreference gives an account's explicit setting precedence over
// host defaults. An opt-in is bound to this origin, not redirect destinations.
func WithRequestGzipPreference(req *http.Request, enabled bool) *http.Request {
	if req == nil || req.URL == nil {
		return req
	}
	preference := requestGzipPreference{enabled: enabled, origin: req.URL.Scheme + "://" + req.URL.Host}
	return req.WithContext(context.WithValue(req.Context(), requestGzipPreferenceKey{}, preference))
}

func RequestGzipPreference(req *http.Request) (enabled, configured bool) {
	if req == nil || req.URL == nil {
		return false, false
	}
	preference, ok := req.Context().Value(requestGzipPreferenceKey{}).(requestGzipPreference)
	return ok && preference.enabled && strings.EqualFold(preference.origin, req.URL.Scheme+"://"+req.URL.Host), ok
}

type GzipRequestOptions struct {
	MinBytes          int64
	MaxBytes          int64
	MinSavingsPercent int64
	PostOnly          bool
}

// GzipJSONRequest compresses a replayable JSON request in place. Callers must
// explicitly opt in only for upstreams known to accept Content-Encoding: gzip.
// It never changes JSON content or retries a request. Small, oversized, already
// encoded, signed/digested, or poorly compressible bodies are left untouched.
// Failures leave the original body readable so this optimization is optional.
func GzipJSONRequest(req *http.Request) bool {
	return GzipJSONRequestWithOptions(req, GzipRequestOptions{
		MinBytes: minGzipRequestBytes, MaxBytes: maxGzipRequestBytes, MinSavingsPercent: 5, PostOnly: true,
	})
}

// GzipJSONRequestWithOptions is shared by account opt-ins and host defaults.
func GzipJSONRequestWithOptions(req *http.Request, options GzipRequestOptions) bool {
	if options.MinBytes < 0 || options.MaxBytes <= 0 || options.MinBytes > options.MaxBytes ||
		options.MinSavingsPercent < 0 || options.MinSavingsPercent > 100 {
		return false
	}
	if req == nil || (options.PostOnly && req.Method != http.MethodPost) || req.Body == nil || req.GetBody == nil ||
		req.ContentLength < options.MinBytes || req.ContentLength > options.MaxBytes ||
		len(req.TransferEncoding) != 0 || len(req.Trailer) != 0 || req.Context().Err() != nil {
		return false
	}
	if !compressibleRequestJSON(req.Header) {
		return false
	}

	source, err := req.GetBody()
	if err != nil || source == nil {
		return false
	}
	defer func() { _ = source.Close() }()
	var compressed bytes.Buffer
	writer, err := gzip.NewWriterLevel(&compressed, gzip.BestSpeed)
	if err != nil {
		return false
	}
	// Bound work even if a custom GetBody does not match ContentLength.
	n, copyErr := io.Copy(writer, io.LimitReader(source, req.ContentLength+1))
	closeErr := writer.Close()
	if copyErr != nil || closeErr != nil || n != req.ContentLength || req.Context().Err() != nil ||
		int64(compressed.Len()) > req.ContentLength*(100-options.MinSavingsPercent)/100 {
		return false
	}

	originalBytes := req.ContentLength
	payload := compressed.Bytes()
	_ = req.Body.Close()
	req.Body = io.NopCloser(bytes.NewReader(payload))
	req.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(payload)), nil
	}
	req.ContentLength = int64(len(payload))
	req.Header = req.Header.Clone()
	for key := range req.Header {
		if strings.EqualFold(key, "Content-Length") || strings.EqualFold(key, "Content-Encoding") {
			delete(req.Header, key)
		}
	}
	req.Header.Set("Content-Encoding", "gzip")
	SetOriginalRequestBodyBytes(req, originalBytes)
	return true
}

func SetOriginalRequestBodyBytes(req *http.Request, originalBytes int64) {
	*req = *req.WithContext(context.WithValue(req.Context(), requestOriginalBytesKey{}, originalBytes))
}

// OriginalRequestBodyBytes returns the original size for diagnostics without
// retaining request content. Unknown lengths remain -1.
func OriginalRequestBodyBytes(req *http.Request) int64 {
	if req == nil {
		return -1
	}
	// A 301/302/303 redirect may drop a compressed body while retaining its context.
	if req.Body == nil || req.Body == http.NoBody {
		return 0
	}
	if size, ok := req.Context().Value(requestOriginalBytesKey{}).(int64); ok {
		return size
	}
	// Outbound requests use ContentLength=0 for an unknown non-empty Body too.
	if req.ContentLength == 0 && req.Body != nil && req.Body != http.NoBody {
		return -1
	}
	return req.ContentLength
}

// Header maps may preserve wire casing, so inspect all keys case-insensitively.
func compressibleRequestJSON(headers http.Header) bool {
	var isJSON bool
	for name, values := range headers {
		switch strings.ToLower(name) {
		case "content-type":
			if len(values) != 1 || isJSON {
				return false
			}
			mediaType, _, err := mime.ParseMediaType(values[0])
			isJSON = err == nil && (mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"))
			if !isJSON {
				return false
			}
		case "content-encoding":
			for _, value := range values {
				if value != "" && !strings.EqualFold(strings.TrimSpace(value), "identity") {
					return false
				}
			}
		case "content-md5", "digest", "content-digest", "signature", "signature-input", "x-amz-content-sha256":
			return false
		case "authorization":
			for _, value := range values {
				if strings.HasPrefix(value, "AWS4-") {
					return false
				}
			}
		}
	}
	return isJSON
}

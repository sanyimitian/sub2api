package repository

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func TestHTTPUpstreamCompressionPolicyHTTP2SSEAndSizes(t *testing.T) {
	for _, tc := range []struct {
		name       string
		preference string
		allowHost  bool
		small      bool
		zstd       bool
		encoding   string
	}{
		{name: "account opt in without host config", preference: "on", encoding: "gzip"},
		{name: "account and host opt in compress once", preference: "on", allowHost: true, encoding: "gzip"},
		{name: "account off overrides host", preference: "off", allowHost: true},
		{name: "account threshold overrides host", preference: "on", allowHost: true, small: true},
		{name: "host default", allowHost: true, small: true, encoding: "gzip"},
		{name: "no opt in"},
		{name: "zstd is not gzipped again", allowHost: true, zstd: true, encoding: "zstd"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"input":"` + strings.Repeat("complete context ", 16000) + `"}`)
			if tc.small {
				body = []byte(`{"input":"` + strings.Repeat("complete context ", 2000) + `"}`)
			}
			type observation struct {
				encoding string
				wire     int
				length   int64
				protocol int
				body     []byte
				err      error
			}
			observed := make(chan observation, 1)
			finish := make(chan struct{})
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				wire, err := io.ReadAll(r.Body)
				decoded := wire
				if err == nil && r.Header.Get("Content-Encoding") == "gzip" {
					var gz *gzip.Reader
					gz, err = gzip.NewReader(bytes.NewReader(wire))
					if err == nil {
						decoded, err = io.ReadAll(gz)
						_ = gz.Close()
					}
				} else if err == nil && r.Header.Get("Content-Encoding") == "zstd" {
					var decoder *zstd.Decoder
					decoder, err = zstd.NewReader(nil)
					if err == nil {
						decoded, err = decoder.DecodeAll(wire, nil)
						decoder.Close()
					}
				}
				observed <- observation{r.Header.Get("Content-Encoding"), len(wire), r.ContentLength, r.ProtoMajor, decoded, err}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: first\n\n")
				if err := http.NewResponseController(w).Flush(); err != nil {
					t.Errorf("flush first SSE event: %v", err)
					return
				}
				select {
				case <-finish:
					_, _ = io.WriteString(w, "data: done\n\n")
				case <-r.Context().Done():
				}
			}))
			server.EnableHTTP2 = true
			server.StartTLS()
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			recorder := service.NewRequestTimingRecorder()
			req, err := http.NewRequestWithContext(service.WithRequestTimingRecorder(ctx, recorder), http.MethodPost, server.URL, bytes.NewReader(body))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			if tc.preference != "" {
				req = pkghttputil.WithRequestGzipPreference(req, tc.preference == "on")
			}
			if tc.zstd {
				encoder, err := zstd.NewWriter(nil)
				require.NoError(t, err)
				wire := encoder.EncodeAll(body, nil)
				require.NoError(t, encoder.Close())
				req.Body = io.NopCloser(bytes.NewReader(wire))
				req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(wire)), nil }
				req.ContentLength = int64(len(wire))
				req.Header.Set("Content-Encoding", "zstd")
				pkghttputil.SetOriginalRequestBodyBytes(req, int64(len(body)))
			}
			svc := &httpUpstreamService{}
			if tc.allowHost {
				svc = newGzipTestService(req.URL.Hostname())
			}
			resp, err := doUpstreamRequest(svc.httpClientWithGzip(server.Client()), req)
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			var got observation
			select {
			case got = <-observed:
			case <-ctx.Done():
				t.Fatal("upstream did not receive the request")
			}
			require.NoError(t, got.err)
			require.Equal(t, 2, got.protocol)
			require.Equal(t, tc.encoding, got.encoding)
			require.Equal(t, body, got.body)
			require.Equal(t, int64(got.wire), got.length)
			require.Equal(t, int64(len(body)), *recorder.Snapshot().UpstreamRequestBodyBytes)
			require.Equal(t, int64(got.wire), *recorder.Snapshot().UpstreamRequestWireBytes)
			first := make([]byte, len("data: first\n\n"))
			_, err = io.ReadFull(resp.Body, first)
			require.NoError(t, err)
			require.Equal(t, "data: first\n\n", string(first))
			close(finish)
			rest, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, "data: done\n\n", string(rest))
		})
	}
}

func TestHTTPUpstreamAccountGzipRedirectRechecksOrigin(t *testing.T) {
	body := `{"input":"` + strings.Repeat("complete context ", 12000) + `"}`
	type observation struct {
		encoding string
		body     string
		err      error
	}
	observed := make(chan observation, 3)
	observe := func(r *http.Request) {
		var reader io.Reader = r.Body
		if r.Header.Get("Content-Encoding") == "gzip" {
			gz, err := gzip.NewReader(r.Body)
			if err != nil {
				observed <- observation{err: err}
				return
			}
			defer func() { _ = gz.Close() }()
			reader = gz
		}
		decoded, err := io.ReadAll(reader)
		observed <- observation{r.Header.Get("Content-Encoding"), string(decoded), err}
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observe(r)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observe(r)
		location := "/same-origin"
		if r.URL.Path == location {
			location = target.URL
		}
		http.Redirect(w, r, location, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	recorder := service.NewRequestTimingRecorder()
	req, err := http.NewRequestWithContext(service.WithRequestTimingRecorder(ctx, recorder), http.MethodPost, source.URL, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req = pkghttputil.WithRequestGzipPreference(req, true)
	svc := &httpUpstreamService{}
	resp, err := doUpstreamRequest(svc.httpClientWithGzip(source.Client()), req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	for _, encoding := range []string{"gzip", "gzip", ""} {
		select {
		case got := <-observed:
			require.NoError(t, got.err)
			require.Equal(t, encoding, got.encoding)
			require.Equal(t, body, got.body)
		case <-ctx.Done():
			t.Fatal("redirect did not replay the request")
		}
	}
	require.Empty(t, req.Header.Get("Content-Encoding"), "transport must not mutate the replay request")
	require.Equal(t, int64(len(body)), *recorder.Snapshot().UpstreamRequestWireBytes, "record the final uncompressed redirect")
}

func TestUpstreamGzipBusyLeavesBodyReadable(t *testing.T) {
	svc := newGzipTestService("example.com")
	for range cap(upstreamGzipSlots) {
		upstreamGzipSlots <- struct{}{}
	}
	defer func() {
		for range cap(upstreamGzipSlots) {
			<-upstreamGzipSlots
		}
	}()
	body := gzipRepeatableJSON()
	req := newGzipJSONRequest(t, "example.com", body)
	require.Same(t, req, svc.gzipUpstreamRequestBody(req))
	got, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.Equal(t, body, string(got))
}

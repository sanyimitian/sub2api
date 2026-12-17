package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIForceUpstreamStreamReview_TerminalDoesNotWaitForEOF(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, terminal := range []string{"completed", "incomplete", "cancelled", "done_without_response"} {
			t.Run(terminal+"/passthrough="+map[bool]string{true: "true", false: "false"}[passthrough], func(t *testing.T) {
				c, rec := forceUpstreamStreamContext()
				reader, writer := io.Pipe()
				defer reader.Close()
				defer writer.Close()
				wire := "data: [DONE]\n\n"
				if terminal != "done_without_response" {
					response := strings.Replace(forceUpstreamStreamFinal, `"status":"completed"`, `"status":"`+terminal+`"`, 1)
					wire = "event: response." + terminal + "\ndata: {\"type\":\"response." + terminal + "\",\"response\":" + response + "}\n\n"
				}
				go func() { _, _ = io.WriteString(writer, wire) }()
				upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: reader}}
				cfg := &config.Config{}
				svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, responseHeaderFilter: compileResponseHeaderFilter(cfg)}
				done := make(chan error, 1)
				go func() {
					_, err := svc.Forward(context.Background(), c, forceUpstreamStreamAccount(true, passthrough), []byte(`{"model":"gpt-6.1-sol","input":"test","stream":false}`))
					done <- err
				}()
				select {
				case err := <-done:
					if terminal == "done_without_response" {
						require.Error(t, err)
						require.Equal(t, http.StatusBadGateway, rec.Code)
					} else {
						require.NoError(t, err)
						require.Equal(t, terminal, gjson.GetBytes(rec.Body.Bytes(), "status").String())
					}
				case <-time.After(time.Second):
					_ = writer.Close()
					<-done
					t.Fatal("finished upstream response still waits for connection EOF")
				}
			})
		}
	}
}

type forceStreamReviewTailErrorBody struct {
	*strings.Reader
}

func (b *forceStreamReviewTailErrorBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	if errors.Is(err, io.EOF) {
		return 0, io.ErrUnexpectedEOF
	}
	return n, err
}

func (*forceStreamReviewTailErrorBody) Close() error { return nil }

func TestOpenAIForceUpstreamStreamReview_DisconnectAfterTerminalKeepsResponse(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		c, rec := forceUpstreamStreamContext()
		wire := "data: {\"type\":\"response.completed\",\"response\":" + forceUpstreamStreamFinal + "}\n\n"
		body := &forceStreamReviewTailErrorBody{Reader: strings.NewReader(wire)}
		upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body}}
		cfg := &config.Config{}
		svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, responseHeaderFilter: compileResponseHeaderFilter(cfg)}
		result, err := svc.Forward(context.Background(), c, forceUpstreamStreamAccount(true, passthrough), []byte(`{"model":"gpt-6.1-sol","input":"test","stream":false}`))
		require.NoError(t, err)
		require.NotNil(t, result)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "resp_force_stream", gjson.GetBytes(rec.Body.Bytes(), "id").String())
	}
}

func TestOpenAIForceUpstreamStreamReview_RejectsMalformedFinalObject(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, response := range []string{`[]`, `{"id":"partial","status":"in_progress","output":[]}`, `{"id":"partial","status":"queued","output":[]}`} {
			t.Run(response+"/passthrough="+map[bool]string{true: "true", false: "false"}[passthrough], func(t *testing.T) {
				c, rec := forceUpstreamStreamContext()
				wire := "data: {\"type\":\"response.completed\",\"response\":" + response + "}\n\n"
				upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(wire))}}
				cfg := &config.Config{}
				svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, responseHeaderFilter: compileResponseHeaderFilter(cfg)}
				result, err := svc.Forward(context.Background(), c, forceUpstreamStreamAccount(true, passthrough), []byte(`{"model":"gpt-6.1-sol","input":"test","stream":false}`))
				require.Error(t, err)
				require.Nil(t, result)
				require.Equal(t, http.StatusBadGateway, rec.Code)
				require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
			})
		}
	}
}

func TestOpenAIForceUpstreamStreamReview_ReportsReadFailureAsJSON(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		c, rec := forceUpstreamStreamContext()
		wire := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n"
		body := &forceStreamReviewTailErrorBody{Reader: strings.NewReader(wire)}
		upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body}}
		cfg := &config.Config{}
		svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, responseHeaderFilter: compileResponseHeaderFilter(cfg)}
		result, err := svc.Forward(context.Background(), c, forceUpstreamStreamAccount(true, passthrough), []byte(`{"model":"gpt-6.1-sol","input":"test","stream":false}`))
		require.Error(t, err)
		require.Nil(t, result)
		require.Equal(t, http.StatusBadGateway, rec.Code)
		require.Equal(t, "upstream_error", gjson.GetBytes(rec.Body.Bytes(), "error.type").String())
		require.NotContains(t, rec.Body.String(), "partial")
	}
}

type forceStreamReviewAccountRepo struct {
	AccountRepository
	account *Account
}

func (r *forceStreamReviewAccountRepo) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}

func (r *forceStreamReviewAccountRepo) Update(_ context.Context, account *Account) error {
	r.account = account
	return nil
}

func TestOpenAIForceUpstreamStreamReview_UpdateRetainsOmittedSwitch(t *testing.T) {
	for _, explicitOff := range []bool{false, true} {
		repo := &forceStreamReviewAccountRepo{account: forceUpstreamStreamAccount(true, false)}
		svc := &adminServiceImpl{accountRepo: repo}
		extra := map[string]any{"unrelated": "keep"}
		if explicitOff {
			extra[OpenAIForceUpstreamStreamExtraKey] = false
		}
		account, err := svc.UpdateAccount(context.Background(), repo.account.ID, &UpdateAccountInput{Extra: extra})
		require.NoError(t, err)
		require.Equal(t, !explicitOff, account.IsOpenAIForceUpstreamStreamEnabled(), "omitting the flag must preserve its current value; explicit false disables it")
		require.Equal(t, "keep", account.Extra["unrelated"])
	}
}

func TestOpenAIForceUpstreamStreamReview_StalledStreamHasIdleTimeout(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		c, rec := forceUpstreamStreamContext()
		reader, writer := io.Pipe()
		defer reader.Close()
		defer writer.Close()
		go func() { _, _ = io.WriteString(writer, "data: {\"type\":\"response.created\"}\n\n") }()
		upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: reader}}
		cfg := &config.Config{Gateway: config.GatewayConfig{StreamDataIntervalTimeout: 1}}
		svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, responseHeaderFilter: compileResponseHeaderFilter(cfg)}
		done := make(chan error, 1)
		go func() {
			_, err := svc.Forward(context.Background(), c, forceUpstreamStreamAccount(true, passthrough), []byte(`{"model":"gpt-6.1-sol","input":"test","stream":false}`))
			done <- err
		}()
		select {
		case err := <-done:
			require.Error(t, err)
			require.Equal(t, http.StatusBadGateway, rec.Code)
			require.Equal(t, "upstream_error", gjson.GetBytes(rec.Body.Bytes(), "error.type").String())
		case <-time.After(2 * time.Second):
			_ = writer.Close()
			<-done
			t.Fatal("stalled forced upstream stream ignored the configured idle timeout")
		}
	}
}

func TestOpenAIForceUpstreamStreamReview_RespectsBodyLimit(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		c, rec := forceUpstreamStreamContext()
		wire := "data: {\"type\":\"response.completed\",\"response\":" + forceUpstreamStreamFinal + "}\n\n"
		upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(wire))}}
		cfg := &config.Config{Gateway: config.GatewayConfig{UpstreamResponseReadMaxBytes: 100}}
		svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, responseHeaderFilter: compileResponseHeaderFilter(cfg)}
		result, err := svc.Forward(context.Background(), c, forceUpstreamStreamAccount(true, passthrough), []byte(`{"model":"gpt-6.1-sol","input":"test","stream":false}`))
		require.ErrorIs(t, err, ErrUpstreamResponseBodyTooLarge)
		require.Nil(t, result)
		require.Equal(t, http.StatusBadGateway, rec.Code)
		require.Contains(t, rec.Body.String(), "too large")
	}
}

func TestOpenAIForceUpstreamStreamReview_JSONFallbackPreservesFullOutput(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, contentType := range []string{"application/json", "text/event-stream", "", "text/plain"} {
			c, rec := forceUpstreamStreamContext()
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(forceUpstreamStreamFinal))}}
			cfg := &config.Config{}
			svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, responseHeaderFilter: compileResponseHeaderFilter(cfg)}
			result, err := svc.Forward(context.Background(), c, forceUpstreamStreamAccount(true, passthrough), []byte(`{"model":"gpt-6.1-sol","input":"test","stream":false}`))
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
			require.JSONEq(t, gjson.Get(forceUpstreamStreamFinal, "output").Raw, gjson.GetBytes(rec.Body.Bytes(), "output").Raw)
			require.JSONEq(t, gjson.Get(forceUpstreamStreamFinal, "usage").Raw, gjson.GetBytes(rec.Body.Bytes(), "usage").Raw)
			require.Equal(t, 21, result.Usage.InputTokens)
		}
	}
}

type forceStreamReviewChunkedBody struct {
	io.Reader
	chunkSize int
}

func (b forceStreamReviewChunkedBody) Read(p []byte) (int, error) {
	return b.Reader.Read(p[:min(len(p), b.chunkSize)])
}

func TestOpenAIForceUpstreamStreamReview_ReaderHandlesChunkAndFrameBoundaries(t *testing.T) {
	wires := []string{
		"data: {\"type\":\"response.completed\",\"response\":" + forceUpstreamStreamFinal + "}\n\n",
		"event: response.completed\r\ndata: {\"response\":" + forceUpstreamStreamFinal + "}\r\n\r\n",
		"event: response.completed\ndata: {\ndata: \"response\":" + forceUpstreamStreamFinal + "}\n\n",
		"data: {\"type\":\"response.created\"}\ndata: {\"type\":\"response.completed\",\"response\":" + forceUpstreamStreamFinal + "}\n\n",
	}
	for _, chunk := range []int{1, 7, 1024} {
		for _, wire := range wires {
			// Bytes after the terminal frame must not be read into the reply.
			reader := &openAIForcedStreamReader{body: io.NopCloser(forceStreamReviewChunkedBody{Reader: strings.NewReader(wire + ": keepalive forever\n\n"), chunkSize: chunk})}
			body, err := io.ReadAll(reader)
			require.NoError(t, err)
			require.Equal(t, wire, string(body))
			final, ok := extractCodexFinalResponse(string(body))
			require.True(t, ok)
			require.JSONEq(t, forceUpstreamStreamFinal, string(final))
		}
	}
}

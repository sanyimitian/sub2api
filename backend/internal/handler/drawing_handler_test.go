package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestDrawingGatewayRetainsSelectedKeyAndClientIP(t *testing.T) {
	h := &DrawingHandler{gateway: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer selected-key", r.Header.Get("Authorization"))
		require.Equal(t, "203.0.113.10:1234", r.RemoteAddr)
		require.Equal(t, "198.51.100.1", r.Header.Get("X-Forwarded-For"))
		require.Empty(t, r.Header.Get("Cookie"))
		require.Equal(t, "/v1/models", r.URL.Path)
		w.Write([]byte(`{"data":[]}`))
	})}
	source := httptest.NewRequest("GET", "http://localhost/api/v1/drawing/models", nil)
	source.RemoteAddr = "203.0.113.10:1234"
	source.Header.Set("X-Forwarded-For", "198.51.100.1")
	source.Header.Set("Cookie", "panel-session=private")
	raw, err := h.call(context.Background(), &service.APIKey{Key: "selected-key"}, source, "GET", "/v1/models", "", nil, 1024)
	require.NoError(t, err)
	require.JSONEq(t, `{"data":[]}`, string(raw))
}
func TestDrawingGatewayResponseLimitAndFailure(t *testing.T) {
	for _, code := range []int{200, 403} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			h := &DrawingHandler{gateway: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(code)
				w.Write([]byte(`{"error":{"message":"rejected"}}`))
			})}
			limit := int64(100)
			if code == 200 {
				limit = 5
			}
			_, err := h.call(context.Background(), &service.APIKey{}, httptest.NewRequest("GET", "/", nil), "GET", "/v1/models", "", nil, limit)
			require.Error(t, err)
		})
	}
}
func TestDrawingModelsOnlyExposeSupportedImageFamilies(t *testing.T) {
	for _, id := range []string{"gpt-image-2.6-flare", "gpt-image-1.5", "gemini-3.1-flash-image", "grok-imagine", "grok-imagine-image-2.0"} {
		_, ok := drawingCapabilities(id, "openai", id)
		require.True(t, ok, id)
	}
	for _, id := range []string{"gpt-5.5", "gemini-3-pro-imageless", "imagen-4", "image-embedding", "grok-imagine-video"} {
		_, ok := drawingCapabilities(id, "openai", id)
		require.False(t, ok, id)
	}
}
func TestDrawingCapabilityValidationRejectsUnsupportedParameters(t *testing.T) {
	m, _ := drawingCapabilities("grok-imagine-image", "grok", "grok-imagine-image")
	r := service.DrawingRequest{Options: service.DrawingOptions{Ratio: "1:1", Resolution: "4K", Quality: "auto"}}
	require.Error(t, validateDrawingModel(m, r))
	r.Options.Resolution = "2K"
	require.NoError(t, validateDrawingModel(m, r))
	r.Options.Quality = "high"
	require.Error(t, validateDrawingModel(m, r))
}
func TestDrawingEditPayloadCarriesUploadedBytesAndControls(t *testing.T) {
	m, _ := drawingCapabilities("gpt-image-2", "openai", "gpt-image-2")
	r := service.DrawingRequest{Mode: "edit", Options: service.DrawingOptions{Ratio: "4:7", Resolution: "2K", Quality: "high", Count: 2}}
	path, mime, body, err := drawingPayload(r, m, "make it blue", []service.DrawingImage{{Data: []byte("image-bytes"), ContentType: "image/png", Width: 3, Height: 2}})
	require.NoError(t, err)
	require.Equal(t, "/v1/images/edits", path)
	req := httptest.NewRequest("POST", path, strings.NewReader(string(body)))
	req.Header.Set("Content-Type", mime)
	require.NoError(t, req.ParseMultipartForm(1<<20))
	defer req.MultipartForm.RemoveAll()
	require.Equal(t, "1168x2048", req.FormValue("size"))
	require.Equal(t, "2", req.FormValue("n"))
	require.Equal(t, "high", req.FormValue("quality"))
	require.NotContains(t, req.MultipartForm.Value, "response_format")
	f, _, err := req.FormFile("image[]")
	require.NoError(t, err)
	defer f.Close()
	data, err := io.ReadAll(f)
	require.NoError(t, err)
	require.Equal(t, "image-bytes", string(data))
}

func TestDrawingLegacyAutoEditUsesSupportedDimensions(t *testing.T) {
	m, _ := drawingCapabilities("gpt-image-1.5", "openai", "gpt-image-1.5")
	for _, tc := range []struct {
		width, height int
		want          string
	}{
		{1600, 900, "1536x1024"}, {900, 1600, "1024x1536"}, {800, 800, "1024x1024"},
	} {
		r := service.DrawingRequest{Mode: "edit", Options: service.DrawingOptions{Ratio: "auto", Resolution: "1K", Quality: "auto", Count: 1}}
		path, mime, body, err := drawingPayload(r, m, "edit", []service.DrawingImage{{Data: []byte("image"), ContentType: "image/png", Width: tc.width, Height: tc.height}})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", mime)
		require.NoError(t, req.ParseMultipartForm(1<<20))
		require.Equal(t, tc.want, req.FormValue("size"))
		require.NoError(t, req.MultipartForm.RemoveAll())
	}
}
func TestDrawingGenerationResponseFormatMatchesProtocol(t *testing.T) {
	for _, tc := range []struct {
		model    string
		platform string
		format   string
	}{
		{"gpt-image-2.6", "openai", ""},
		{"grok-imagine-image", "grok", "b64_json"},
	} {
		t.Run(tc.model, func(t *testing.T) {
			m, ok := drawingCapabilities(tc.model, tc.platform, tc.model)
			require.True(t, ok)
			r := service.DrawingRequest{Mode: "generate", Options: service.DrawingOptions{Ratio: "1:1", Resolution: "1K", Quality: "auto", Count: 1}}
			path, _, body, err := drawingPayload(r, m, "draw a cat", nil)
			require.NoError(t, err)
			require.Equal(t, "/v1/images/generations", path)
			var decoded map[string]any
			require.NoError(t, json.Unmarshal(body, &decoded))
			if tc.format == "" {
				require.NotContains(t, decoded, "response_format")
			} else {
				require.Equal(t, tc.format, decoded["response_format"])
			}
		})
	}
}
func TestDrawingGeminiPayloadOmitsUnsupportedQuality(t *testing.T) {
	m, _ := drawingCapabilities("gemini-3.1-flash-image", "gemini", "gemini-3.1-flash-image")
	r := service.DrawingRequest{Mode: "generate", Options: service.DrawingOptions{Ratio: "3:2", Resolution: "2K", Quality: "auto", Count: 1}}
	path, _, body, err := drawingPayload(r, m, "draw a cat", nil)
	require.NoError(t, err)
	require.Equal(t, "/v1beta/models/gemini-3.1-flash-image:generateContent", path)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(body, &decoded))
	require.NotContains(t, string(body), "quality")
	require.Contains(t, string(body), `"imageSize":"2K"`)
}
func TestDrawingConversationContextSkipsFailures(t *testing.T) {
	prompt := drawingPrompt([]service.DrawingMessage{{Status: "failed", Request: service.DrawingRequest{Prompt: "ignore failure"}}, {Status: "completed", Request: service.DrawingRequest{Prompt: "red bicycle"}}}, "make the sky blue")
	require.Contains(t, prompt, "red bicycle")
	require.Contains(t, prompt, "make the sky blue")
	require.NotContains(t, prompt, "ignore failure")
}

func TestDrawingFormatAndBackgroundReachGenerationAndEdit(t *testing.T) {
	m, ok := drawingCapabilities("custom-image-alias", "openai", "gpt-image-2.6")
	require.True(t, ok)
	for _, mode := range []string{"generate", "edit"} {
		t.Run(mode, func(t *testing.T) {
			r := service.DrawingRequest{Mode: mode, Options: service.DrawingOptions{Ratio: "1:1", Resolution: "1K", Quality: "auto", Count: 1, OutputFormat: "webp", Background: "transparent"}}
			require.NoError(t, validateDrawingModel(m, r))
			path, mime, body, err := drawingPayload(r, m, "product cutout", []service.DrawingImage{{Data: []byte("image"), ContentType: "image/png", Width: 10, Height: 10}})
			require.NoError(t, err)
			if mode == "generate" {
				var payload map[string]any
				require.NoError(t, json.Unmarshal(body, &payload))
				require.Equal(t, "webp", payload["output_format"])
				require.Equal(t, "transparent", payload["background"])
				require.NotContains(t, payload, "response_format")
			} else {
				req := httptest.NewRequest("POST", path, strings.NewReader(string(body)))
				req.Header.Set("Content-Type", mime)
				require.NoError(t, req.ParseMultipartForm(1<<20))
				defer req.MultipartForm.RemoveAll()
				require.Equal(t, "webp", req.FormValue("output_format"))
				require.Equal(t, "transparent", req.FormValue("background"))
			}
		})
	}
}

func TestDrawingOutputCapabilitiesDoNotLeakAcrossProviders(t *testing.T) {
	for _, tc := range []struct{ id, platform string }{
		{"gemini-3.1-flash-image", "gemini"}, {"gemini-3.1-flash-image", "openai"}, {"grok-imagine-image", "grok"},
	} {
		m, ok := drawingCapabilities(tc.id, tc.platform, tc.id)
		require.True(t, ok)
		require.Empty(t, m.OutputFormats)
		require.Empty(t, m.Backgrounds)
		r := service.DrawingRequest{Mode: "generate", Options: service.DrawingOptions{Ratio: "1:1", Resolution: "1K", Quality: "auto", Count: 1}}
		require.NoError(t, validateDrawingModel(m, r))
		r.Options.OutputFormat = "png"
		require.Error(t, validateDrawingModel(m, r))
		r.Options.OutputFormat = ""
		r.Options.Background = "transparent"
		require.Error(t, validateDrawingModel(m, r))
		_, _, payload, err := drawingPayload(r, m, "test", nil)
		require.NoError(t, err)
		require.NotContains(t, string(payload), `"background"`)
		require.NotContains(t, string(payload), `"output_format"`)
	}
}

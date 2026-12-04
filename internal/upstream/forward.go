package upstream

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// ChatCompletionURL returns the raw outbound URL for /v1/chat/completions (contains secrets in query).
func ChatCompletionURL(p config.ResolvedProvider) (string, bool) {
	switch p.Kind {
	case "openai", "xai":
		u := OpenAIChatCompletionsURL(p.BaseURL)
		u = MergeProviderQuery(u, p)
		return u, true
	case "google":
		u := GoogleOpenAIChatCompletionsURL(p.BaseURL)
		u = MergeProviderQuery(u, p)
		return u, true
	case "vertexai":
		u := VertexAIChatCompletionsURL(p.BaseURL, p.ProjectID, p.Location)
		u = MergeProviderQuery(u, p)
		u = mergeQueryMap(u, map[string]string{"key": p.APIKey})
		return u, true
	default:
		return "", false
	}
}

// ResponsesURL returns the raw outbound URL for /v1/responses.
func ResponsesURL(p config.ResolvedProvider) (string, bool) {
	if p.Kind != "openai" && p.Kind != "xai" {
		return "", false
	}
	u := OpenAIResponsesURL(p.BaseURL)
	u = MergeProviderQuery(u, p)
	return u, true
}

// ImagesGenerationsURL returns the raw outbound URL for /v1/images/generations.
func ImagesGenerationsURL(p config.ResolvedProvider) (string, bool) {
	if p.Kind != "openai" && p.Kind != "xai" {
		return "", false
	}
	u := OpenAIImagesGenerationsURL(p.BaseURL)
	u = MergeProviderQuery(u, p)
	return u, true
}

// ImagesEditsURL returns the raw outbound URL for /v1/images/edits.
func ImagesEditsURL(p config.ResolvedProvider) (string, bool) {
	if p.Kind != "openai" && p.Kind != "xai" {
		return "", false
	}
	u := OpenAIImagesEditsURL(p.BaseURL)
	u = MergeProviderQuery(u, p)
	return u, true
}

// AudioSpeechURL returns the raw outbound URL for /v1/audio/speech (openai kind only).
// For xai and inworld, use the kind-specific Forward function which builds the URL internally.
func AudioSpeechURL(p config.ResolvedProvider) (string, bool) {
	switch p.Kind {
	case "openai":
		u := OpenAIAudioSpeechURL(p.BaseURL)
		u = MergeProviderQuery(u, p)
		return u, true
	case "xai":
		return xaiTTSURLRaw(p)
	case "inworld":
		return inworldTTSVoiceURL(p), true
	case "elevenlabs":
		// The real URL embeds the per-request voice_id and is built inside
		// ForwardElevenLabsSpeech; return the base path for logging.
		return MergeProviderQuery(elevenHTTPRoot(p)+"/v1/text-to-speech", p), true
	case "fish":
		return MergeProviderQuery(fishHTTPRoot(p)+"/v1/tts", p), true
	case config.KindVolcengine, config.KindVolcengineArk:
		return volcTTSURL(p), true
	default:
		return "", false
	}
}

// AudioTranscriptionURL returns the raw outbound URL for /v1/audio/transcriptions.
// For xai and inworld, the adapter Forward functions build the URL internally.
func AudioTranscriptionURL(p config.ResolvedProvider) (string, bool) {
	switch p.Kind {
	case "openai":
		u := OpenAIAudioTranscriptionsURL(p.BaseURL)
		u = MergeProviderQuery(u, p)
		return u, true
	case "xai":
		return xaiSTTURLRaw(p)
	case "inworld":
		return inworldSTTTranscribeURL(p), true
	default:
		return "", false
	}
}

// EmbeddingsURL returns the raw outbound URL for /v1/embeddings (openai kind only).
// Vertex embeddings need the model from the request body; use ForwardEmbeddings which returns urlForLog.
func EmbeddingsURL(p config.ResolvedProvider) (string, bool) {
	if p.Kind != "openai" {
		return "", false
	}
	u := OpenAIEmbeddingsURL(p.BaseURL)
	u = MergeProviderQuery(u, p)
	return u, true
}

// MessagesURL returns the raw outbound URL for Anthropic /v1/messages.
func MessagesURL(p config.ResolvedProvider) (string, bool) {
	if p.Kind != "anthropic" {
		return "", false
	}
	u := AnthropicMessagesURL(p.BaseURL)
	u = MergeProviderQuery(u, p)
	return u, true
}

// GeminiOutboundURL returns the raw outbound URL for Gemini generate/stream.
func GeminiOutboundURL(p config.ResolvedProvider, model string, stream, altSSE bool) (string, bool) {
	if stream {
		return geminiStreamGenerateContentURLRaw(p, model, altSSE)
	}
	return geminiGenerateContentURLRaw(p, model)
}

func geminiGenerateContentURLRaw(p config.ResolvedProvider, model string) (string, bool) {
	switch p.Kind {
	case "google-native":
		return GeminiGenerateContentURL(p.BaseURL, model) + "?key=" + p.APIKey, true
	case "vertexai-native":
		return VertexAIGenerateContentURL(p.BaseURL, model) + "?key=" + p.APIKey, true
	default:
		return "", false
	}
}

func geminiStreamGenerateContentURLRaw(p config.ResolvedProvider, model string, altSSE bool) (string, bool) {
	var u string
	switch p.Kind {
	case "google-native":
		u = GeminiStreamGenerateContentURL(p.BaseURL, model) + "?key=" + p.APIKey
	case "vertexai-native":
		u = VertexAIStreamGenerateContentURL(p.BaseURL, model) + "?key=" + p.APIKey
	default:
		return "", false
	}
	if altSSE {
		u += "&alt=sse"
	}
	return u, true
}

// VertexLROURL returns the raw outbound URL for Vertex predictLongRunning or fetchPredictOperation.
func VertexLROURL(p config.ResolvedProvider, model, action string) (string, bool) {
	switch action {
	case "predictLongRunning":
		return vertexPredictLongRunningURLRaw(p, model)
	case "fetchPredictOperation":
		return vertexFetchPredictOperationURLRaw(p, model)
	default:
		return "", false
	}
}

func vertexPredictLongRunningURLRaw(p config.ResolvedProvider, model string) (string, bool) {
	if p.Kind != "vertexai-native" {
		return "", false
	}
	u := VertexAIPredictLongRunningURL(p.BaseURL, p.ProjectID, p.Location, model)
	if u == "" {
		return "", false
	}
	return u + "?key=" + p.APIKey, true
}

func vertexFetchPredictOperationURLRaw(p config.ResolvedProvider, model string) (string, bool) {
	if p.Kind != "vertexai-native" {
		return "", false
	}
	u := VertexAIFetchPredictOperationURL(p.BaseURL, p.ProjectID, p.Location, model)
	if u == "" {
		return "", false
	}
	return u + "?key=" + p.APIKey, true
}

// LTXURL returns the raw outbound URL for LTX native.
func LTXURL(p config.ResolvedProvider, segment string) (string, bool) {
	if strings.ToLower(strings.TrimSpace(p.Kind)) != "ltx" {
		return "", false
	}
	base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	suf := strings.Trim(strings.TrimSpace(segment), "/")
	if suf == "" {
		return "", false
	}
	u := base + "/" + suf
	u = MergeProviderQuery(u, p)
	return u, true
}

// MiniMaxURL returns the outbound URL for MiniMax H3 v2 (path after provider base_url).
func MiniMaxURL(p config.ResolvedProvider, suffix string) (string, bool) {
	if !KindSupportsMiniMax(p.Kind) {
		return "", false
	}
	base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	suf := strings.Trim(strings.TrimSpace(suffix), "/")
	if base == "" || suf == "" {
		return "", false
	}
	u := base + "/" + suf
	u = MergeProviderQuery(u, p)
	return u, true
}
func MistralOCRURL(p config.ResolvedProvider) (string, bool) {
	if !KindSupportsMistralOCR(p, p.Kind) {
		return "", false
	}
	u := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	u = MergeProviderQuery(u, p)
	return u, true
}

// XAIVideoGenerationsURL returns the raw outbound URL for xAI video generation.
func XAIVideoGenURL(p config.ResolvedProvider) (string, bool) {
	if strings.ToLower(strings.TrimSpace(p.Kind)) != "xai" {
		return "", false
	}
	u := XAIVideoGenerationsURL(p.BaseURL)
	u = MergeProviderQuery(u, p)
	return u, true
}

// XAIVideoRetrieveURL returns the raw outbound URL for xAI video status retrieval.
func XAIVideoGetURL(p config.ResolvedProvider, requestID string) (string, bool) {
	if strings.ToLower(strings.TrimSpace(p.Kind)) != "xai" {
		return "", false
	}
	u := XAIVideoRetrieveURL(p.BaseURL, requestID)
	if u == "" {
		return "", false
	}
	u = MergeProviderQuery(u, p)
	return u, true
}

// ForwardChatCompletion sends an OpenAI-shaped body to the upstream (openai, google, or vertexai kinds).
func ForwardChatCompletion(ctx context.Context, client *http.Client, p config.ResolvedProvider, rawURL string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.Kind != "vertexai" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	return client.Do(req)
}

// ForwardResponses sends an OpenAI Responses API-shaped body to the upstream (openai kind only).
func ForwardResponses(ctx context.Context, client *http.Client, p config.ResolvedProvider, rawURL string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.APIKey)
	return client.Do(req)
}

// ForwardImagesGenerations sends an OpenAI Images generations JSON body to the upstream (openai kind only).
func ForwardImagesGenerations(ctx context.Context, client *http.Client, p config.ResolvedProvider, rawURL string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.APIKey)
	return client.Do(req)
}

// ForwardImagesEdits proxies multipart OpenAI Images edits (preserve Content-Type with boundary).
func ForwardImagesEdits(ctx context.Context, client *http.Client, p config.ResolvedProvider, rawURL string, body []byte, contentType string) (*http.Response, error) {
	if strings.TrimSpace(contentType) == "" {
		return nil, fmt.Errorf("missing Content-Type for images edits proxy")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+p.APIKey)
	return client.Do(req)
}

// SpeechRouteOptions carries per-model context an adapter may need beyond the
// inbound body. speechParams holds the model row's vendor-scoped YAML defaults
// (config.Model.SpeechParams); adapters read only their own vendor block.
type SpeechRouteOptions struct {
	SpeechParams config.SpeechParams
}

// ForwardAudioSpeech sends an OpenAI audio speech (TTS) JSON body to the upstream.
// For openai kind, uses rawURL directly. For xai/inworld/elevenlabs/fish/volcengine,
// delegates to adapter functions.
func ForwardAudioSpeech(ctx context.Context, client *http.Client, p config.ResolvedProvider, rawURL string, body []byte, opts SpeechRouteOptions) (*http.Response, error) {
	switch p.Kind {
	case "openai":
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
		return client.Do(req)
	case "xai":
		resp, _, err := ForwardXAISpeech(ctx, client, p, body)
		return resp, err
	case "inworld":
		resp, _, err := ForwardInworldSpeech(ctx, client, p, body)
		return resp, err
	case "elevenlabs":
		resp, _, err := ForwardElevenLabsSpeech(ctx, client, p, body)
		return resp, err
	case "fish":
		resp, _, err := ForwardFishSpeech(ctx, client, p, body)
		return resp, err
	case config.KindVolcengine, config.KindVolcengineArk:
		resp, _, err := ForwardVolcengineSpeech(ctx, client, p, body, opts.SpeechParams.Vendor(config.SpeechParamVendorVolcengine))
		return resp, err
	default:
		return nil, fmt.Errorf("provider kind %q cannot serve /v1/audio/speech (use openai, xai, inworld, elevenlabs, fish, %s, or %s)", p.Kind, config.KindVolcengine, config.KindVolcengineArk)
	}
}

// ForwardAudioTranscription forwards multipart/form-data for speech-to-text.
// For openai kind, uses rawURL directly. For xai/inworld, delegates to adapter functions.
func ForwardAudioTranscription(ctx context.Context, client *http.Client, p config.ResolvedProvider, rawURL string, body []byte, contentType string) (*http.Response, error) {
	switch p.Kind {
	case "openai":
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
		return client.Do(req)
	case "xai":
		resp, _, err := ForwardXAITranscription(ctx, client, p, body, contentType)
		return resp, err
	case "inworld":
		resp, _, err := ForwardInworldTranscription(ctx, client, p, body, contentType)
		return resp, err
	default:
		return nil, fmt.Errorf("provider kind %q cannot serve /v1/audio/transcriptions (use openai, xai, or inworld)", p.Kind)
	}
}

// ForwardEmbeddings sends an OpenAI-shaped embeddings request.
// For openai kind, uses rawURL. For vertexai-native, builds URL internally from the body (needs model).
// Returns urlForLog as second value only for vertexai-native path; for openai, caller already has it.
func ForwardEmbeddings(ctx context.Context, client *http.Client, p config.ResolvedProvider, rawURL string, body []byte) (*http.Response, string, error) {
	switch p.Kind {
	case "openai":
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
		if err != nil {
			return nil, "", err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
		resp, err := client.Do(req)
		return resp, "", err
	case "vertexai-native":
		return forwardVertexAIEmbeddings(ctx, client, p, body)
	default:
		return nil, "", fmt.Errorf("provider kind %q cannot serve /v1/embeddings (use openai or vertexai-native)", p.Kind)
	}
}

// ForwardMessages sends an Anthropic messages body upstream.
func ForwardMessages(ctx context.Context, client *http.Client, p config.ResolvedProvider, rawURL string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	applyAnthropicHTTPAuth(req, p)
	req.Header.Set("anthropic-version", "2023-06-01")
	return client.Do(req)
}

func applyAnthropicHTTPAuth(req *http.Request, p config.ResolvedProvider) {
	switch strings.ToLower(strings.TrimSpace(p.AuthHeader)) {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	default:
		req.Header.Set("x-api-key", p.APIKey)
	}
}

// ForwardGeminiGenerateContent transparently proxies a native Gemini generateContent request.
// When the JSON body omits top-level safetySettings, permissive defaults are injected.
func ForwardGeminiGenerateContent(ctx context.Context, client *http.Client, rawURL string, body []byte) (*http.Response, error) {
	body = InjectGeminiSafetyDefaults(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return client.Do(req)
}

// ForwardGeminiStreamGenerateContent transparently proxies a native Gemini streamGenerateContent request.
// When the JSON body omits top-level safetySettings, permissive defaults are injected.
func ForwardGeminiStreamGenerateContent(ctx context.Context, client *http.Client, rawURL string, body []byte) (*http.Response, error) {
	body = InjectGeminiSafetyDefaults(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return client.Do(req)
}

// ForwardVertexPredictLongRunning proxies Veo predictLongRunning.
// When parameters.personGeneration is omitted, defaults to allow_adult.
func ForwardVertexPredictLongRunning(ctx context.Context, client *http.Client, rawURL string, body []byte) (*http.Response, error) {
	body = InjectVeoPredictDefaults(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return client.Do(req)
}

// ForwardVertexFetchPredictOperation proxies Veo fetchPredictOperation.
func ForwardVertexFetchPredictOperation(ctx context.Context, client *http.Client, rawURL string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return client.Do(req)
}

// ForwardLTX proxies POST /{segment} to Lightricks LTX (kind ltx only).
func ForwardLTX(ctx context.Context, client *http.Client, p config.ResolvedProvider, rawURL string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	switch strings.ToLower(strings.TrimSpace(p.AuthHeader)) {
	case "api-key":
		req.Header.Set("api-key", p.APIKey)
	case "basic":
		return nil, fmt.Errorf("ltx provider does not support auth_header basic")
	default:
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	return client.Do(req)
}

// ForwardMiniMax proxies MiniMax H3 v2 (POST create, GET query/file, DELETE cancel) to kind minimax.
func ForwardMiniMax(ctx context.Context, client *http.Client, p config.ResolvedProvider, method, rawURL string, body []byte) (*http.Response, error) {
	var rdr io.Reader
	if len(body) > 0 {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rdr)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(method, http.MethodPost) {
		req.Header.Set("Content-Type", "application/json")
	}
	if strings.TrimSpace(p.APIKey) != "" {
		applyProviderHTTPAuth(req, p)
	}
	return client.Do(req)
}

// ForwardMistralOCR proxies POST /v1/ocr to Azure Mistral Document AI (configured openai provider).
func ForwardMistralOCR(ctx context.Context, client *http.Client, p config.ResolvedProvider, rawURL string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	switch strings.ToLower(strings.TrimSpace(p.AuthHeader)) {
	case "api-key":
		req.Header.Set("api-key", p.APIKey)
	case "basic":
		return nil, fmt.Errorf("mistral OCR provider does not support auth_header basic")
	default:
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	return client.Do(req)
}

// ForwardXAIVideoGenerations POSTs an xAI-shaped JSON body to /v1/videos/generations.
func ForwardXAIVideoGenerations(ctx context.Context, client *http.Client, p config.ResolvedProvider, rawURL string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	applyProviderHTTPAuth(req, p)
	return client.Do(req)
}

// ForwardXAIVideoRetrieve GETs /v1/videos/{requestID} for async video status.
func ForwardXAIVideoRetrieve(ctx context.Context, client *http.Client, p config.ResolvedProvider, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	applyProviderHTTPAuth(req, p)
	return client.Do(req)
}

// ShouldRetryUpstream returns true for retryable HTTP status codes.
func ShouldRetryUpstream(status int) bool {
	if status == http.StatusTooManyRequests {
		return true
	}
	return status >= 500 && status <= 599
}

// IsRetryableTransportError reports whether err is a transient transport failure
// where no upstream HTTP response was received (e.g. connection reset on a reused
// idle connection). Context cancellation and deadlines are not retryable.
func IsRetryableTransportError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	if errors.Is(err, net.ErrClosed) {
		return true
	}
	if errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ECONNABORTED) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	var syscallErr *os.SyscallError
	if errors.As(err, &syscallErr) {
		return true
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "connection reset"),
		strings.Contains(msg, "broken pipe"),
		strings.Contains(msg, "server closed idle connection"),
		strings.Contains(msg, "use of closed network connection"),
		strings.Contains(msg, "http2:"),
		strings.Contains(msg, "stream error"),
		strings.Contains(msg, "goaway"),
		strings.Contains(msg, "connection refused"),
		strings.Contains(msg, "i/o timeout"),
		strings.Contains(msg, "tls handshake timeout"):
		return true
	default:
		return false
	}
}

// ParseRetryAfter returns the server-suggested wait duration from a Retry-After header (RFC 7231), or 0 if absent/invalid.
// Supports delay-seconds and HTTP-date forms.
func ParseRetryAfter(resp *http.Response) time.Duration {
	if resp == nil {
		return 0
	}
	h := resp.Header.Get("Retry-After")
	if h == "" {
		return 0
	}
	if sec, err := strconv.Atoi(h); err == nil && sec >= 0 {
		return time.Duration(sec) * time.Second
	}
	t, err := time.Parse(time.RFC1123, h)
	if err != nil {
		return 0
	}
	if d := time.Until(t); d > 0 {
		return d
	}
	return 0
}

// DrainBody closes the response body after reading it (for errors).
func DrainBody(resp *http.Response) {
	if resp == nil || resp.Body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
}

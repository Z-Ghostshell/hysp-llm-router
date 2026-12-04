package upstream

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

const defaultOpenAIRealtimeBase = "wss://api.openai.com/v1/realtime"

func splitPathAndQuery(raw string) (pathPart, queryPart string) {
	i := strings.IndexByte(raw, '?')
	if i < 0 {
		return raw, ""
	}
	return raw[:i], raw[i+1:]
}

func joinPathAndQuery(pathNoQuery, rawQuery string) string {
	if rawQuery == "" {
		return pathNoQuery
	}
	return pathNoQuery + "?" + rawQuery
}

// mergeQueryMap parses rawURL and merges add into its query string. Keys in add overwrite existing keys.
// Empty keys or empty values in add are skipped. If rawURL is invalid, rawURL is returned unchanged.
func mergeQueryMap(rawURL string, add map[string]string) string {
	if len(add) == 0 {
		return rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	for k, v := range add {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// MergeProviderQuery merges provider Query into rawURL (e.g. Azure api-version on OpenAI-compatible HTTP calls).
func MergeProviderQuery(rawURL string, p config.ResolvedProvider) string {
	return mergeQueryMap(rawURL, p.Query)
}

// Path for Vertex AI Gemini Live API (BidiGenerateContent) over WSS.
// See: https://docs.cloud.google.com/vertex-ai/generative-ai/docs/live-api/start-manage-session
const vertexLiveBidiPath = "/ws/google.cloud.aiplatform.v1.LlmBidiService/BidiGenerateContent"

// RealtimeWebSocketURL builds the upstream WebSocket URL for a Realtime session.
// For OpenAI only. Prefer RealtimeWebSocketForProvider for multi-provider use.
// provider.RealtimeBaseURL takes precedence; otherwise a kind-specific default is used.
func RealtimeWebSocketURL(realtimeBase, kind, model string) (string, error) {
	if kind != "openai" {
		return "", fmt.Errorf("RealtimeWebSocketURL is only for openai; use RealtimeWebSocketForProvider for %q", kind)
	}
	return realtimeOpenAIWebSocketURL(realtimeBase, model)
}

func realtimeOpenAIWebSocketURL(realtimeBase, model string) (string, error) {
	base := realtimeBase
	if base == "" {
		base = defaultOpenAIRealtimeBase
	}
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + "model=" + url.QueryEscape(model), nil
}

// realtimeOpenAIConfiguredURL builds the WebSocket URL for OpenAI realtime when endpoint_mode is configured
// (e.g. Azure: https host + /openai/realtime + query api-version and deployment). Does not append model=.
func realtimeOpenAIConfiguredURL(p config.ResolvedProvider) (string, error) {
	base := strings.TrimSpace(p.RealtimeBaseURL)
	if base == "" {
		base = strings.TrimSpace(p.BaseURL)
	}
	if base == "" {
		return "", fmt.Errorf("configured realtime requires base_url or realtime_base_url on provider %q", p.ID)
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("parse realtime base for provider %q: %w", p.ID, err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("provider %q: realtime base must use http(s) or ws(s) scheme", p.ID)
	}
	return mergeQueryMap(u.String(), p.Query), nil
}

// RealtimeWebSocketForProvider builds the upstream WSS URL for the provider (OpenAI or Vertex Live).
// model is the upstream model id; for OpenAI it is appended as ?model=, for Vertex Live the model
// is chosen in the client's setup JSON, not the URL.
func RealtimeWebSocketForProvider(p config.ResolvedProvider, model string) (string, error) {
	switch p.Kind {
	case "openai":
		if config.EffectiveEndpointMode(&p.Provider) == "configured" {
			return realtimeOpenAIConfiguredURL(p)
		}
		return realtimeOpenAIWebSocketURL(p.RealtimeBaseURL, model)
	case "vertexai-native":
		return realtimeVertexLiveWebSocketURL(p)
	default:
		return "", fmt.Errorf("provider kind %q cannot serve WebSocket Realtime (use openai or vertexai-native)", p.Kind)
	}
}

func realtimeVertexLiveWebSocketURL(p config.ResolvedProvider) (string, error) {
	var u string
	if p.RealtimeBaseURL != "" {
		u = strings.TrimRight(p.RealtimeBaseURL, "/")
	} else {
		loc := strings.TrimSpace(p.Location)
		if loc == "" || strings.EqualFold(loc, "global") {
			return "", fmt.Errorf("vertexai-native Realtime: set a regional provider location (e.g. us-central1) or set realtime_base_url; global is not valid for the Live API WebSocket host")
		}
		u = fmt.Sprintf("wss://%s-aiplatform.googleapis.com%s", loc, vertexLiveBidiPath)
	}
	return appendVertexQueryKeyIfNeeded(u, p.APIKey), nil
}

func appendVertexQueryKeyIfNeeded(wssBase, apiKey string) string {
	if apiKey == "" {
		return wssBase
	}
	sep := "?"
	if strings.Contains(wssBase, "?") {
		sep = "&"
	}
	return wssBase + sep + "key=" + url.QueryEscape(apiKey)
}

// SupportsRealtime returns true if the provider kind can serve WebSocket Realtime sessions.
func SupportsRealtime(kind string) bool {
	switch kind {
	case "openai", "vertexai-native":
		return true
	default:
		return false
	}
}

// OpenAIChatCompletionsURL builds the chat completions URL (GIS-compatible base handling).
func OpenAIChatCompletionsURL(base string) string {
	if base == "" {
		return "https://api.openai.com/v1/chat/completions"
	}
	pathPart, queryPart := splitPathAndQuery(base)
	b := strings.TrimRight(pathPart, "/")
	var out string
	if strings.HasSuffix(b, "/chat/completions") {
		out = b
	} else {
		out = b + "/chat/completions"
	}
	return joinPathAndQuery(out, queryPart)
}

// OpenAIResponsesURL builds the OpenAI Responses API URL from an OpenAI-compatible provider base.
func OpenAIResponsesURL(base string) string {
	if base == "" {
		return "https://api.openai.com/v1/responses"
	}
	pathPart, queryPart := splitPathAndQuery(base)
	b := strings.TrimRight(pathPart, "/")
	var out string
	if strings.HasSuffix(b, "/responses") {
		out = b
	} else if strings.HasSuffix(b, "/chat/completions") {
		out = strings.TrimSuffix(b, "/chat/completions") + "/responses"
	} else {
		out = b + "/responses"
	}
	return joinPathAndQuery(out, queryPart)
}

// OpenAIImagesGenerationsURL builds the OpenAI Images API generations URL from an OpenAI-compatible provider base.
func OpenAIImagesGenerationsURL(base string) string {
	if base == "" {
		return "https://api.openai.com/v1/images/generations"
	}
	pathPart, queryPart := splitPathAndQuery(base)
	b := strings.TrimRight(pathPart, "/")
	var out string
	if strings.HasSuffix(b, "/images/generations") {
		out = b
	} else if strings.HasSuffix(b, "/images/edits") {
		out = strings.TrimSuffix(b, "/images/edits") + "/images/generations"
	} else if strings.HasSuffix(b, "/chat/completions") {
		out = strings.TrimSuffix(b, "/chat/completions") + "/images/generations"
	} else if strings.HasSuffix(b, "/responses") {
		out = strings.TrimSuffix(b, "/responses") + "/images/generations"
	} else {
		out = b + "/images/generations"
	}
	return joinPathAndQuery(out, queryPart)
}

// OpenAIImagesEditsURL builds the OpenAI Images API edits URL from an OpenAI-compatible provider base.
func OpenAIImagesEditsURL(base string) string {
	if base == "" {
		return "https://api.openai.com/v1/images/edits"
	}
	pathPart, queryPart := splitPathAndQuery(base)
	b := strings.TrimRight(pathPart, "/")
	var out string
	switch {
	case strings.HasSuffix(b, "/images/edits"):
		out = b
	case strings.HasSuffix(b, "/images/generations"):
		out = strings.TrimSuffix(b, "/images/generations") + "/images/edits"
	case strings.HasSuffix(b, "/chat/completions"):
		out = strings.TrimSuffix(b, "/chat/completions") + "/images/edits"
	case strings.HasSuffix(b, "/responses"):
		out = strings.TrimSuffix(b, "/responses") + "/images/edits"
	default:
		out = b + "/images/edits"
	}
	return joinPathAndQuery(out, queryPart)
}

// OpenAIAudioSpeechURL builds the OpenAI Audio TTS (speech) URL from an OpenAI-compatible provider base.
func OpenAIAudioSpeechURL(base string) string {
	if base == "" {
		return "https://api.openai.com/v1/audio/speech"
	}
	pathPart, queryPart := splitPathAndQuery(base)
	b := strings.TrimRight(pathPart, "/")
	var out string
	if strings.HasSuffix(b, "/audio/speech") {
		out = b
	} else if strings.HasSuffix(b, "/chat/completions") {
		out = strings.TrimSuffix(b, "/chat/completions") + "/audio/speech"
	} else if strings.HasSuffix(b, "/responses") {
		out = strings.TrimSuffix(b, "/responses") + "/audio/speech"
	} else {
		out = b + "/audio/speech"
	}
	return joinPathAndQuery(out, queryPart)
}

// XAITTSURL builds xAI Text-to-Speech URL (OpenAI /v1/audio/speech adapter target).
func XAITTSURL(base string) string {
	if base == "" {
		return "https://api.x.ai/v1/tts"
	}
	pathPart, queryPart := splitPathAndQuery(base)
	b := strings.TrimRight(pathPart, "/")
	out := b + "/tts"
	return joinPathAndQuery(out, queryPart)
}

// XAITTSWebSocketURL builds the xAI bidirectional streaming TTS WebSocket URL (same path as POST /v1/tts; GET + Upgrade enables streaming).
// See https://docs.x.ai/developers/rest-api-reference/inference/voice#text-to-speech---streaming
func XAITTSWebSocketURL(base string) string {
	httpU := XAITTSURL(base)
	u, err := url.Parse(httpU)
	if err != nil {
		return "wss://api.x.ai/v1/tts"
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	case "ws", "wss":
	default:
		u.Scheme = "wss"
	}
	return u.String()
}

// XAISTTURL builds xAI speech-to-text URL (OpenAI /v1/audio/transcriptions adapter target).
func XAISTTURL(base string) string {
	if base == "" {
		return "https://api.x.ai/v1/stt"
	}
	pathPart, queryPart := splitPathAndQuery(base)
	b := strings.TrimRight(pathPart, "/")
	out := b + "/stt"
	return joinPathAndQuery(out, queryPart)
}

// XAIVideoGenerationsURL builds xAI POST /videos/generations URL.
func XAIVideoGenerationsURL(base string) string {
	if base == "" {
		return "https://api.x.ai/v1/videos/generations"
	}
	pathPart, queryPart := splitPathAndQuery(base)
	b := strings.TrimRight(pathPart, "/")
	var out string
	if strings.HasSuffix(b, "/videos/generations") {
		out = b
	} else if strings.HasSuffix(b, "/chat/completions") {
		out = strings.TrimSuffix(b, "/chat/completions") + "/videos/generations"
	} else {
		out = b + "/videos/generations"
	}
	return joinPathAndQuery(out, queryPart)
}

// XAIVideoRetrieveURL builds xAI GET /videos/{id} URL.
func XAIVideoRetrieveURL(base, requestID string) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return ""
	}
	if base == "" {
		base = "https://api.x.ai/v1"
	}
	pathPart, queryPart := splitPathAndQuery(base)
	b := strings.TrimRight(pathPart, "/")
	out := fmt.Sprintf("%s/videos/%s", b, strings.Trim(requestID, "/"))
	return joinPathAndQuery(out, queryPart)
}

// OpenAIAudioTranscriptionsURL builds the OpenAI Audio STT (transcriptions) URL from an OpenAI-compatible provider base.
func OpenAIAudioTranscriptionsURL(base string) string {
	if base == "" {
		return "https://api.openai.com/v1/audio/transcriptions"
	}
	pathPart, queryPart := splitPathAndQuery(base)
	b := strings.TrimRight(pathPart, "/")
	var out string
	if strings.HasSuffix(b, "/audio/transcriptions") {
		out = b
	} else if strings.HasSuffix(b, "/chat/completions") {
		out = strings.TrimSuffix(b, "/chat/completions") + "/audio/transcriptions"
	} else if strings.HasSuffix(b, "/responses") {
		out = strings.TrimSuffix(b, "/responses") + "/audio/transcriptions"
	} else {
		out = b + "/audio/transcriptions"
	}
	return joinPathAndQuery(out, queryPart)
}

// OpenAIEmbeddingsURL builds the embeddings URL (same base pattern as OpenAIChatCompletionsURL).
func OpenAIEmbeddingsURL(base string) string {
	if base == "" {
		return "https://api.openai.com/v1/embeddings"
	}
	pathPart, queryPart := splitPathAndQuery(base)
	b := strings.TrimRight(pathPart, "/")
	var out string
	if strings.HasSuffix(b, "/embeddings") {
		out = b
	} else if strings.HasSuffix(b, "/chat/completions") {
		out = strings.TrimSuffix(b, "/chat/completions") + "/embeddings"
	} else {
		out = b + "/embeddings"
	}
	return joinPathAndQuery(out, queryPart)
}

// VertexAITextEmbeddingPredictURL builds the Vertex AI text embeddings :predict URL (API key on ?key=).
// See: https://docs.cloud.google.com/vertex-ai/generative-ai/docs/embeddings/get-text-embeddings
func VertexAITextEmbeddingPredictURL(baseURL, model string) string {
	if baseURL != "" {
		b := strings.TrimRight(baseURL, "/")
		if strings.HasSuffix(b, ":predict") {
			return b
		}
		return fmt.Sprintf("%s/%s:predict", b, model)
	}
	return fmt.Sprintf("https://aiplatform.googleapis.com/v1/publishers/google/models/%s:predict", model)
}

// AnthropicMessagesURL builds the Messages API URL (GIS-compatible).
func AnthropicMessagesURL(base string) string {
	if base == "" {
		return "https://api.anthropic.com/v1/messages"
	}
	pathPart, queryPart := splitPathAndQuery(base)
	b := strings.TrimRight(pathPart, "/")
	var out string
	if strings.HasSuffix(b, "/messages") {
		out = b
	} else if strings.HasSuffix(b, "/v1") {
		out = b + "/messages"
	} else {
		out = b + "/v1/messages"
	}
	return joinPathAndQuery(out, queryPart)
}

// GoogleOpenAIChatCompletionsURL is the Gemini OpenAI-compatible Chat Completions endpoint.
func GoogleOpenAIChatCompletionsURL(base string) string {
	if base == "" {
		return "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions"
	}
	pathPart, queryPart := splitPathAndQuery(base)
	b := strings.TrimRight(pathPart, "/")
	var out string
	if strings.HasSuffix(b, "/chat/completions") {
		out = b
	} else {
		out = b + "/chat/completions"
	}
	return joinPathAndQuery(out, queryPart)
}

const defaultGeminiNativeModelsBase = "https://generativelanguage.googleapis.com/v1beta/models"

// VertexAIChatCompletionsURL builds the Vertex AI OpenAI-compatible chat completions endpoint.
// Uses the project-scoped endpoint with API key authentication (?key= query param).
// If baseURL is provided it takes full precedence (allows overriding to a regional endpoint).
// projectID is the GCP project ID; location defaults to "global" when empty.
func VertexAIChatCompletionsURL(baseURL, projectID, location string) string {
	if baseURL != "" {
		pathPart, queryPart := splitPathAndQuery(baseURL)
		b := strings.TrimRight(pathPart, "/")
		var out string
		if strings.HasSuffix(b, "/chat/completions") {
			out = b
		} else {
			out = b + "/chat/completions"
		}
		return joinPathAndQuery(out, queryPart)
	}
	if location == "" {
		location = "global"
	}
	return fmt.Sprintf("https://aiplatform.googleapis.com/v1/projects/%s/locations/%s/endpoints/openapi/chat/completions", projectID, location)
}

// VertexAIGenerateContentURL builds the Vertex AI native generateContent endpoint.
// With API key auth, uses the global endpoint (no project/location required).
func VertexAIGenerateContentURL(baseURL, model string) string {
	if baseURL != "" {
		return fmt.Sprintf("%s/%s:generateContent", strings.TrimRight(baseURL, "/"), model)
	}
	return fmt.Sprintf("https://aiplatform.googleapis.com/v1/publishers/google/models/%s:generateContent", model)
}

// VertexAIStreamGenerateContentURL builds the Vertex AI native streamGenerateContent endpoint.
// With API key auth, uses the global endpoint (no project/location required).
func VertexAIStreamGenerateContentURL(baseURL, model string) string {
	if baseURL != "" {
		return fmt.Sprintf("%s/%s:streamGenerateContent", strings.TrimRight(baseURL, "/"), model)
	}
	return fmt.Sprintf("https://aiplatform.googleapis.com/v1/publishers/google/models/%s:streamGenerateContent", model)
}

// GeminiGenerateContentURL builds the native Generative Language API URL for generateContent.
func GeminiGenerateContentURL(base, model string) string {
	if base == "" {
		base = defaultGeminiNativeModelsBase
	}
	return fmt.Sprintf("%s/%s:generateContent", strings.TrimRight(base, "/"), model)
}

// GeminiStreamGenerateContentURL builds the native Generative Language API URL for streamGenerateContent.
func GeminiStreamGenerateContentURL(base, model string) string {
	if base == "" {
		base = defaultGeminiNativeModelsBase
	}
	return fmt.Sprintf("%s/%s:streamGenerateContent", strings.TrimRight(base, "/"), model)
}

// VertexAIPredictLongRunningURL builds the Vertex AI Veo predictLongRunning endpoint (regional).
// Requires projectID and location when baseURL is empty (uses https://{location}-aiplatform.googleapis.com/...).
// If baseURL is set, it must be the project-scoped base up to .../models (trailing model segment is appended).
func VertexAIPredictLongRunningURL(baseURL, projectID, location, model string) string {
	if baseURL != "" {
		b := strings.TrimRight(baseURL, "/")
		if strings.HasSuffix(b, ":predictLongRunning") {
			return b
		}
		return fmt.Sprintf("%s/%s:predictLongRunning", b, model)
	}
	if projectID == "" || location == "" {
		return ""
	}
	return fmt.Sprintf("https://%s-aiplatform.googleapis.com/v1/projects/%s/locations/%s/publishers/google/models/%s:predictLongRunning",
		location, projectID, location, model)
}

// VertexAIFetchPredictOperationURL builds the Vertex AI fetchPredictOperation endpoint (regional).
func VertexAIFetchPredictOperationURL(baseURL, projectID, location, model string) string {
	if baseURL != "" {
		b := strings.TrimRight(baseURL, "/")
		if strings.HasSuffix(b, ":fetchPredictOperation") {
			return b
		}
		return fmt.Sprintf("%s/%s:fetchPredictOperation", b, model)
	}
	if projectID == "" || location == "" {
		return ""
	}
	return fmt.Sprintf("https://%s-aiplatform.googleapis.com/v1/projects/%s/locations/%s/publishers/google/models/%s:fetchPredictOperation",
		location, projectID, location, model)
}

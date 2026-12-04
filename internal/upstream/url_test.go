package upstream

import (
	"strings"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func TestOpenAIEmbeddingsURL(t *testing.T) {
	if g := OpenAIEmbeddingsURL(""); g != "https://api.openai.com/v1/embeddings" {
		t.Fatalf("empty base: %q", g)
	}
	if g := OpenAIEmbeddingsURL("https://api.openai.com/v1"); g != "https://api.openai.com/v1/embeddings" {
		t.Fatalf("v1 base: %q", g)
	}
	if g := OpenAIEmbeddingsURL("https://example.com/v1/chat/completions"); g != "https://example.com/v1/embeddings" {
		t.Fatalf("from chat url: %q", g)
	}
	if g := OpenAIEmbeddingsURL("https://example.com/custom/embeddings"); !strings.HasSuffix(g, "embeddings") {
		t.Fatalf("already embeddings path: %q", g)
	}
}

func TestOpenAIResponsesURL(t *testing.T) {
	if g := OpenAIResponsesURL(""); g != "https://api.openai.com/v1/responses" {
		t.Fatalf("empty base: %q", g)
	}
	if g := OpenAIResponsesURL("https://api.openai.com/v1"); g != "https://api.openai.com/v1/responses" {
		t.Fatalf("v1 base: %q", g)
	}
	if g := OpenAIResponsesURL("https://example.com/v1/chat/completions"); g != "https://example.com/v1/responses" {
		t.Fatalf("from chat url: %q", g)
	}
	if g := OpenAIResponsesURL("https://example.com/custom/responses"); !strings.HasSuffix(g, "/responses") {
		t.Fatalf("already responses path: %q", g)
	}
}

func TestOpenAIImagesGenerationsURL(t *testing.T) {
	if g := OpenAIImagesGenerationsURL(""); g != "https://api.openai.com/v1/images/generations" {
		t.Fatalf("empty base: %q", g)
	}
	if g := OpenAIImagesGenerationsURL("https://api.openai.com/v1"); g != "https://api.openai.com/v1/images/generations" {
		t.Fatalf("v1 base: %q", g)
	}
	if g := OpenAIImagesGenerationsURL("https://example.com/v1/chat/completions"); g != "https://example.com/v1/images/generations" {
		t.Fatalf("from chat url: %q", g)
	}
	wantAzure := "https://example.com/openai/deployments/gpt-image-2/images/generations?api-version=2024-02-01"
	if g := OpenAIImagesGenerationsURL("https://example.com/openai/deployments/gpt-image-2?api-version=2024-02-01"); g != wantAzure {
		t.Fatalf("deployment base with query: got %q want %q", g, wantAzure)
	}
}

func TestOpenAIImagesEditsURL(t *testing.T) {
	if g := OpenAIImagesEditsURL(""); g != "https://api.openai.com/v1/images/edits" {
		t.Fatalf("empty base: %q", g)
	}
	if g := OpenAIImagesEditsURL("https://api.openai.com/v1"); g != "https://api.openai.com/v1/images/edits" {
		t.Fatalf("v1 base: %q", g)
	}
	wantAzure := "https://example.com/openai/deployments/gpt-image-2/images/edits?api-version=2024-02-01"
	if g := OpenAIImagesEditsURL("https://example.com/openai/deployments/gpt-image-2?api-version=2024-02-01"); g != wantAzure {
		t.Fatalf("deployment base with query: got %q want %q", g, wantAzure)
	}
	wantFromGen := "https://example.com/openai/deployments/gpt-image-2/images/edits?q=1"
	if g := OpenAIImagesEditsURL("https://example.com/openai/deployments/gpt-image-2/images/generations?q=1"); g != wantFromGen {
		t.Fatalf("from generations path: got %q want %q", g, wantFromGen)
	}
}

func TestOpenAIAudioSpeechURL(t *testing.T) {
	if g := OpenAIAudioSpeechURL(""); g != "https://api.openai.com/v1/audio/speech" {
		t.Fatalf("empty base: %q", g)
	}
	if g := OpenAIAudioSpeechURL("https://api.openai.com/v1"); g != "https://api.openai.com/v1/audio/speech" {
		t.Fatalf("v1 base: %q", g)
	}
	if g := OpenAIAudioSpeechURL("https://example.com/v1/chat/completions"); g != "https://example.com/v1/audio/speech" {
		t.Fatalf("from chat url: %q", g)
	}
	wantAzure := "https://example.com/openai/deployments/tts/audio/speech?api-version=2025-03-01-preview"
	if g := OpenAIAudioSpeechURL("https://example.com/openai/deployments/tts?api-version=2025-03-01-preview"); g != wantAzure {
		t.Fatalf("deployment base with query: got %q want %q", g, wantAzure)
	}
}

func TestXAITTSWebSocketURL(t *testing.T) {
	if g := XAITTSWebSocketURL(""); g != "wss://api.x.ai/v1/tts" {
		t.Fatalf("empty base: %q", g)
	}
	if g := XAITTSWebSocketURL("https://api.x.ai/v1"); g != "wss://api.x.ai/v1/tts" {
		t.Fatalf("v1 base: %q", g)
	}
	if g := XAITTSWebSocketURL("https://example.com/v1/chat/completions"); g != "wss://example.com/v1/chat/completions/tts" {
		t.Fatalf("from chat url: %q", g)
	}
	if g := XAITTSWebSocketURL("https://example.com/v1/tts?api-version=1"); !strings.HasPrefix(g, "wss://") || !strings.Contains(g, "api-version=1") {
		t.Fatalf("query preserved: %q", g)
	}
}

func TestMergeProviderQuery(t *testing.T) {
	p := config.ResolvedProvider{
		Provider: config.Provider{
			Query: map[string]string{"api-version": "2025-03-01-preview", "": "x", "skip": ""},
		},
	}
	got := MergeProviderQuery("https://x/y/audio/speech", p)
	if !strings.Contains(got, "api-version=2025-03-01-preview") {
		t.Fatalf("missing api-version: %q", got)
	}
}

func TestOpenAIAudioTranscriptionsURL(t *testing.T) {
	if g := OpenAIAudioTranscriptionsURL(""); g != "https://api.openai.com/v1/audio/transcriptions" {
		t.Fatalf("empty base: %q", g)
	}
	if g := OpenAIAudioTranscriptionsURL("https://api.openai.com/v1"); g != "https://api.openai.com/v1/audio/transcriptions" {
		t.Fatalf("v1 base: %q", g)
	}
	if g := OpenAIAudioTranscriptionsURL("https://example.com/v1/chat/completions"); g != "https://example.com/v1/audio/transcriptions" {
		t.Fatalf("from chat url: %q", g)
	}
	wantAzure := "https://example.com/openai/deployments/gpt-4o-transcribe/audio/transcriptions?api-version=2025-03-01-preview"
	if g := OpenAIAudioTranscriptionsURL("https://example.com/openai/deployments/gpt-4o-transcribe?api-version=2025-03-01-preview"); g != wantAzure {
		t.Fatalf("deployment base with query: got %q want %q", g, wantAzure)
	}
}

func TestVertexAITextEmbeddingPredictURL(t *testing.T) {
	want := "https://aiplatform.googleapis.com/v1/publishers/google/models/gemini-embedding-001:predict"
	if g := VertexAITextEmbeddingPredictURL("", "gemini-embedding-001"); g != want {
		t.Fatalf("default: got %q want %q", g, want)
	}
	if g := VertexAITextEmbeddingPredictURL("https://example.com/v1/publishers/google/models", "m1"); g != "https://example.com/v1/publishers/google/models/m1:predict" {
		t.Fatalf("custom base: %q", g)
	}
}

func TestVertexAIPredictLongRunningURL_Regional(t *testing.T) {
	want := "https://us-central1-aiplatform.googleapis.com/v1/projects/p1/locations/us-central1/publishers/google/models/m1:predictLongRunning"
	got := VertexAIPredictLongRunningURL("", "p1", "us-central1", "m1")
	if got != want {
		t.Fatalf("predictLongRunning URL: got %q want %q", got, want)
	}
}

func TestVertexAIFetchPredictOperationURL_Regional(t *testing.T) {
	want := "https://us-central1-aiplatform.googleapis.com/v1/projects/p1/locations/us-central1/publishers/google/models/m1:fetchPredictOperation"
	got := VertexAIFetchPredictOperationURL("", "p1", "us-central1", "m1")
	if got != want {
		t.Fatalf("fetchPredictOperation URL: got %q want %q", got, want)
	}
}

func TestVertexAIPredictLongRunningURL_EmptyProject(t *testing.T) {
	if VertexAIPredictLongRunningURL("", "", "us-central1", "m") != "" {
		t.Fatal("expected empty URL when projectID missing")
	}
	if VertexAIPredictLongRunningURL("", "p", "", "m") != "" {
		t.Fatal("expected empty URL when location missing")
	}
}

func TestVertexAIPredictLongRunningURL_BaseURL(t *testing.T) {
	base := "https://example.com/v1/projects/p/locations/l/publishers/google/models"
	want := base + "/my-model:predictLongRunning"
	got := VertexAIPredictLongRunningURL(base, "", "", "my-model")
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestVertexAIFetchPredictOperationURL_BaseURL(t *testing.T) {
	base := "https://example.com/v1/projects/p/locations/l/publishers/google/models"
	want := base + "/my-model:fetchPredictOperation"
	got := VertexAIFetchPredictOperationURL(base, "", "", "my-model")
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestRealtimeWebSocketURL_OpenAIDefault(t *testing.T) {
	got, err := RealtimeWebSocketURL("", "openai", "gpt-realtime-1.5")
	if err != nil {
		t.Fatal(err)
	}
	want := "wss://api.openai.com/v1/realtime?model=gpt-realtime-1.5"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestRealtimeWebSocketURL_CustomBase(t *testing.T) {
	got, err := RealtimeWebSocketURL("wss://custom.example.com/v1/realtime", "openai", "gpt-realtime")
	if err != nil {
		t.Fatal(err)
	}
	want := "wss://custom.example.com/v1/realtime?model=gpt-realtime"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestRealtimeWebSocketURL_CustomBaseWithExistingQuery(t *testing.T) {
	got, err := RealtimeWebSocketURL("wss://custom.example.com/v1/realtime?foo=1", "openai", "gpt-realtime")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "foo=1") || !strings.Contains(got, "model=gpt-realtime") {
		t.Fatalf("got %q", got)
	}
}

func TestRealtimeWebSocketForProvider_OpenAIConfiguredAzure(t *testing.T) {
	p := config.ResolvedProvider{
		Provider: config.Provider{
			ID:           "az-rt",
			Kind:         "openai",
			EndpointMode: "configured",
			BaseURL:      "https://example.cognitiveservices.azure.com/openai/realtime",
			Query: map[string]string{
				"api-version": "2024-10-01-preview",
				"deployment":  "gpt-realtime",
			},
		},
	}
	got, err := RealtimeWebSocketForProvider(p, "should-not-appear")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "wss://example.cognitiveservices.azure.com/openai/realtime") {
		t.Fatalf("got %q", got)
	}
	if strings.Contains(got, "model=") {
		t.Fatalf("configured realtime must not append model=: %q", got)
	}
	if !strings.Contains(got, "api-version=2024-10-01-preview") || !strings.Contains(got, "deployment=gpt-realtime") {
		t.Fatalf("missing expected query: %q", got)
	}
}

func TestRealtimeWebSocketForProvider_OpenAIConfiguredPrefersRealtimeBaseURL(t *testing.T) {
	p := config.ResolvedProvider{
		Provider: config.Provider{
			ID:              "az-rt2",
			Kind:            "openai",
			EndpointMode:    "configured",
			BaseURL:         "https://ignored.example/openai/realtime",
			RealtimeBaseURL: "https://preferred.example/openai/realtime",
			Query:           map[string]string{"api-version": "2024-10-01-preview"},
		},
	}
	got, err := RealtimeWebSocketForProvider(p, "m")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "wss://preferred.example/openai/realtime") {
		t.Fatalf("got %q", got)
	}
}

func TestRealtimeWebSocketURL_UnsupportedKind(t *testing.T) {
	_, err := RealtimeWebSocketURL("", "anthropic", "some-model")
	if err == nil {
		t.Fatal("expected error for unsupported kind")
	}
}

func TestSupportsRealtime(t *testing.T) {
	if !SupportsRealtime("openai") {
		t.Fatal("openai should support realtime")
	}
	if !SupportsRealtime("vertexai-native") {
		t.Fatal("vertexai-native should support realtime")
	}
	if SupportsRealtime("google") {
		t.Fatal("google should not support realtime yet")
	}
	if SupportsRealtime("anthropic") {
		t.Fatal("anthropic should not support realtime")
	}
}

func TestRealtimeWebSocketForProvider_VertexDefault(t *testing.T) {
	p := config.ResolvedProvider{
		Provider: config.Provider{
			Kind:     "vertexai-native",
			Location: "us-central1",
		},
		APIKey: "k+1",
	}
	got, err := RealtimeWebSocketForProvider(p, "ignored")
	if err != nil {
		t.Fatal(err)
	}
	want := "wss://us-central1-aiplatform.googleapis.com" + vertexLiveBidiPath + "?key=k%2B1"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestRealtimeWebSocketForProvider_VertexGlobalError(t *testing.T) {
	p := config.ResolvedProvider{
		Provider: config.Provider{Kind: "vertexai-native", Location: "global"},
		APIKey:   "k",
	}
	_, err := RealtimeWebSocketForProvider(p, "m")
	if err == nil {
		t.Fatal("expected error for global location")
	}
}

func TestRealtimeWebSocketForProvider_VertexOverrideBase(t *testing.T) {
	p := config.ResolvedProvider{
		Provider: config.Provider{
			Kind:            "vertexai-native",
			RealtimeBaseURL: "wss://example.com/ws/custom",
		},
		APIKey: "abc",
	}
	got, err := RealtimeWebSocketForProvider(p, "m")
	if err != nil {
		t.Fatal(err)
	}
	if got != "wss://example.com/ws/custom?key=abc" {
		t.Fatalf("got %q", got)
	}
}

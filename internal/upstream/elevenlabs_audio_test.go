package upstream

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func TestForwardElevenLabsSpeech_mapsRequest(t *testing.T) {
	var gotPath, gotAuth, gotOutput string
	var gotBody map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("xi-api-key")
		gotOutput = r.URL.Query().Get("output_format")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("AUDIOBYTES"))
	}))
	defer ts.Close()

	p := config.ResolvedProvider{
		Provider: config.Provider{Kind: "elevenlabs", BaseURL: ts.URL, AuthHeader: "xi-api-key"},
		APIKey:   "el-key",
	}
	resp, urlForLog, err := ForwardElevenLabsSpeech(context.Background(), ts.Client(), p, []byte(`{"model":"eleven_multilingual_v2","input":"hi","voice":"vox1","response_format":"mp3"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status: got %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "AUDIOBYTES" {
		t.Fatalf("body: got %q", body)
	}
	if !strings.Contains(gotPath, "/v1/text-to-speech/vox1") {
		t.Errorf("path: got %q, want voice_id in path", gotPath)
	}
	if gotAuth != "el-key" {
		t.Errorf("auth: got %q", gotAuth)
	}
	if gotOutput != "mp3_44100_128" {
		t.Errorf("output_format: got %q", gotOutput)
	}
	if gotBody["model_id"] != "eleven_multilingual_v2" {
		t.Errorf("model_id: got %v", gotBody["model_id"])
	}
	if gotBody["text"] != "hi" {
		t.Errorf("text: got %v", gotBody["text"])
	}
	if urlForLog == "" {
		t.Fatal("expected urlForLog")
	}
}

func TestKindSupportsOpenAIAudioSpeech_elevenlabs(t *testing.T) {
	if !KindSupportsOpenAIAudioSpeech("elevenlabs") {
		t.Fatal("expected elevenlabs to support openai audio speech")
	}
}

func TestAudioSpeechURL_elevenlabs(t *testing.T) {
	u, ok := AudioSpeechURL(config.ResolvedProvider{
		Provider: config.Provider{Kind: "elevenlabs", BaseURL: "https://api.elevenlabs.io"},
	})
	if !ok {
		t.Fatal("expected URL")
	}
	if u != "https://api.elevenlabs.io/v1/text-to-speech" {
		t.Fatalf("url: got %q", u)
	}
}

func TestApplyProviderHTTPAuth_xiAPIKey(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPost, "https://api.elevenlabs.io/v1/text-to-speech/x", nil)
	applyProviderHTTPAuth(req, config.ResolvedProvider{
		Provider: config.Provider{AuthHeader: "xi-api-key"},
		APIKey:   "el-key",
	})
	if got := req.Header.Get("xi-api-key"); got != "el-key" {
		t.Fatalf("xi-api-key header: got %q", got)
	}
}

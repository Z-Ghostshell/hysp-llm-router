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

func testProvider(baseURL string) config.ResolvedProvider {
	return config.ResolvedProvider{
		Provider: config.Provider{ID: "iw", Kind: "inworld", BaseURL: baseURL, AuthHeader: "basic"},
		APIKey:   "cred",
	}
}

func TestInworldCloneVoice_requestMapping(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		_, _ = w.Write([]byte(`{"voiceId":"vx-1","displayName":"Nova"}`))
	}))
	defer ts.Close()

	res, err := InworldCloneVoice(context.Background(), ts.Client(), testProvider(ts.URL), "ws-9", CloneVoiceParams{
		DisplayName: "Nova",
		Samples:     []VoiceSample{{Audio: []byte("RIFFxxxx"), Transcription: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.VendorVoiceID != "vx-1" {
		t.Errorf("VendorVoiceID = %q, want vx-1", res.VendorVoiceID)
	}
	if !strings.Contains(gotPath, "/voices/v1/workspaces/ws-9/voices:clone") {
		t.Errorf("path = %q, want workspace clone path", gotPath)
	}
	if gotAuth != "Basic cred" {
		t.Errorf("auth = %q, want Basic cred", gotAuth)
	}
	samples, _ := gotBody["voiceSamples"].([]any)
	if len(samples) != 1 {
		t.Fatalf("voiceSamples len = %d, want 1", len(samples))
	}
	first, _ := samples[0].(map[string]any)
	if _, ok := first["audioData"].(string); !ok {
		t.Error("sample missing base64 audioData")
	}
}

func TestInworldCloneVoice_upstreamError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"bad"}`))
	}))
	defer ts.Close()
	_, err := InworldCloneVoice(context.Background(), ts.Client(), testProvider(ts.URL), "ws", CloneVoiceParams{
		DisplayName: "x",
		Samples:     []VoiceSample{{Audio: []byte("a")}},
	})
	if err == nil {
		t.Fatal("expected error on non-2xx")
	}
}

func TestInworldDesignVoice_parsesCandidates(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/voices/v1/voices:design") {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"voices":[{"voiceId":"d1","audioContent":"AAAA","mediaType":"audio/mpeg"},{"voiceId":"d2","audioContent":"BBBB"}]}`))
	}))
	defer ts.Close()

	cands, err := InworldDesignVoice(context.Background(), ts.Client(), testProvider(ts.URL), DesignVoiceParams{Prompt: "warm"})
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 2 {
		t.Fatalf("candidates = %d, want 2", len(cands))
	}
	if cands[0].Handle != "d1" || cands[0].AudioBase64 != "AAAA" {
		t.Errorf("candidate[0] = %+v", cands[0])
	}
	if cands[1].MediaType != "audio/mpeg" {
		t.Errorf("candidate[1] default media type = %q, want audio/mpeg", cands[1].MediaType)
	}
}

func TestInworldPublishVoice(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/voices/v1/voices/d1:publish") {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"voiceId":"d1","displayName":"Published"}`))
	}))
	defer ts.Close()
	res, err := InworldPublishVoice(context.Background(), ts.Client(), testProvider(ts.URL), "d1", CloneVoiceParams{DisplayName: "Published"})
	if err != nil {
		t.Fatal(err)
	}
	if res.VendorVoiceID != "d1" || res.DisplayName != "Published" {
		t.Errorf("res = %+v", res)
	}
}

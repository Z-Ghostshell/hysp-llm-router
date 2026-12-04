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

func fishTestProvider(baseURL string) config.ResolvedProvider {
	return config.ResolvedProvider{
		Provider: config.Provider{ID: "fish", Kind: "fish", BaseURL: baseURL, AuthHeader: "bearer"},
		APIKey:   "fish-key",
	}
}

func TestFishCloneVoice(t *testing.T) {
	var gotAuth, gotCT, gotPath string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotCT = r.Header.Get("Content-Type")
		gotPath = r.URL.Path
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"_id":"model-1","title":"Nova","state":"training"}`))
	}))
	defer ts.Close()

	res, err := FishCloneVoice(context.Background(), ts.Client(), fishTestProvider(ts.URL), CloneVoiceParams{
		DisplayName: "Nova",
		Samples:     []VoiceSample{{Audio: []byte("WAVDATA"), Transcription: "hello"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.VendorVoiceID != "model-1" {
		t.Errorf("model id: got %q", res.VendorVoiceID)
	}
	if gotAuth != "Bearer fish-key" {
		t.Errorf("auth: got %q", gotAuth)
	}
	if !strings.HasPrefix(gotCT, "multipart/form-data") {
		t.Errorf("content-type: got %q", gotCT)
	}
	if gotPath != "/model" {
		t.Errorf("path: got %q", gotPath)
	}
}

func TestFishDesign_handleLess(t *testing.T) {
	var gotModelHeader string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotModelHeader = r.Header.Get("model")
		_, _ = w.Write([]byte(`{"candidates":[{"audio_base64":"QUJD","text":"hi"},{"audio_base64":"WFla"}]}`))
	}))
	defer ts.Close()

	cands, err := FishDesignVoice(context.Background(), ts.Client(), fishTestProvider(ts.URL), DesignVoiceParams{Prompt: "warm"})
	if err != nil {
		t.Fatal(err)
	}
	if gotModelHeader != "voice-design-1" {
		t.Errorf("model header: got %q, want voice-design-1", gotModelHeader)
	}
	if len(cands) != 2 {
		t.Fatalf("candidates: got %d", len(cands))
	}
	// Fish design is handle-less: no vendor id, only audio.
	if cands[0].Handle != "" {
		t.Errorf("expected empty handle, got %q", cands[0].Handle)
	}
	if cands[0].AudioBase64 != "QUJD" {
		t.Errorf("audio: got %q", cands[0].AudioBase64)
	}
}

func TestFishSaveDesign_reuploadsAudio(t *testing.T) {
	var hitModel bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/model" {
			hitModel = true
			w.WriteHeader(201)
			_, _ = w.Write([]byte(`{"_id":"saved-model","state":"trained"}`))
			return
		}
		w.WriteHeader(404)
	}))
	defer ts.Close()

	res, err := FishSaveDesign(context.Background(), ts.Client(), fishTestProvider(ts.URL),
		SavedPreview{Audio: []byte("PREVIEWWAV"), Transcription: "hi"},
		CloneVoiceParams{DisplayName: "Designed"})
	if err != nil {
		t.Fatal(err)
	}
	if !hitModel {
		t.Fatal("expected POST /model (re-upload)")
	}
	if res.VendorVoiceID != "saved-model" {
		t.Errorf("model id: got %q", res.VendorVoiceID)
	}
}

func TestFishSaveDesign_requiresAudio(t *testing.T) {
	_, err := FishSaveDesign(context.Background(), http.DefaultClient, fishTestProvider("http://x"),
		SavedPreview{Handle: "not-used"}, CloneVoiceParams{DisplayName: "x"})
	if err == nil {
		t.Fatal("expected error when preview audio is missing")
	}
}

func TestFishPollStatus(t *testing.T) {
	cases := map[string]VoiceLifecycleStatus{
		`{"state":"trained"}`:  VoiceStatusActive,
		`{"state":"training"}`: VoiceStatusTraining,
		`{"state":"created"}`:  VoiceStatusTraining,
		`{"state":"failed"}`:   VoiceStatusFailed,
	}
	for body, want := range cases {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		got, err := FishPollStatus(context.Background(), ts.Client(), fishTestProvider(ts.URL), "m1")
		ts.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("body %s: got %q want %q", body, got, want)
		}
	}
}

func TestForwardFishSpeech_headerModelAndReferenceID(t *testing.T) {
	var gotModelHeader, gotAuth string
	var gotBody map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotModelHeader = r.Header.Get("model")
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("FISHAUDIO"))
	}))
	defer ts.Close()

	resp, urlForLog, err := ForwardFishSpeech(context.Background(), ts.Client(), fishTestProvider(ts.URL),
		[]byte(`{"model":"s2.1-pro","input":"hello","voice":"model-xyz","response_format":"mp3"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status: got %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "FISHAUDIO" {
		t.Fatalf("body: got %q", body)
	}
	if gotModelHeader != "s2.1-pro" {
		t.Errorf("model header: got %q", gotModelHeader)
	}
	if gotAuth != "Bearer fish-key" {
		t.Errorf("auth: got %q", gotAuth)
	}
	if gotBody["reference_id"] != "model-xyz" {
		t.Errorf("reference_id: got %v", gotBody["reference_id"])
	}
	if gotBody["text"] != "hello" {
		t.Errorf("text: got %v", gotBody["text"])
	}
	if urlForLog == "" {
		t.Fatal("expected urlForLog")
	}
}

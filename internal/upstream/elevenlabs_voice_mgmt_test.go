package upstream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func elevenTestProvider(baseURL string) config.ResolvedProvider {
	return config.ResolvedProvider{
		Provider: config.Provider{ID: "el", Kind: "elevenlabs", BaseURL: baseURL, AuthHeader: "xi-api-key"},
		APIKey:   "el-key",
	}
}

func TestElevenLabsCloneVoice(t *testing.T) {
	var gotPath, gotAuth, gotCT string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("xi-api-key")
		gotCT = r.Header.Get("Content-Type")
		_, _ = w.Write([]byte(`{"voice_id":"vx1","requires_verification":false}`))
	}))
	defer ts.Close()

	res, err := ElevenLabsCloneVoice(context.Background(), ts.Client(), elevenTestProvider(ts.URL), CloneVoiceParams{
		DisplayName: "Nova",
		Samples:     []VoiceSample{{Audio: []byte("MP3DATA")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.VendorVoiceID != "vx1" {
		t.Errorf("voice id: got %q", res.VendorVoiceID)
	}
	if !strings.HasSuffix(gotPath, "/v1/voices/add") {
		t.Errorf("path: got %q", gotPath)
	}
	if gotAuth != "el-key" {
		t.Errorf("auth: got %q", gotAuth)
	}
	if !strings.HasPrefix(gotCT, "multipart/form-data") {
		t.Errorf("content-type: got %q", gotCT)
	}
}

func TestElevenLabsDesignAndSave(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/v1/text-to-voice/design"):
			_, _ = w.Write([]byte(`{"previews":[{"generated_voice_id":"gen1","audio_base_64":"QUJD","media_type":"audio/mpeg"}],"text":"hi"}`))
		case r.URL.Path == "/v1/text-to-voice":
			_, _ = w.Write([]byte(`{"voice_id":"saved1"}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer ts.Close()
	p := elevenTestProvider(ts.URL)

	cands, err := ElevenLabsDesignVoice(context.Background(), ts.Client(), p, DesignVoiceParams{Prompt: "warm"})
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 || cands[0].Handle != "gen1" || cands[0].AudioBase64 != "QUJD" {
		t.Fatalf("candidates: %+v", cands)
	}
	res, err := ElevenLabsSaveDesign(context.Background(), ts.Client(), p, cands[0].Handle, CloneVoiceParams{DisplayName: "Saved"})
	if err != nil {
		t.Fatal(err)
	}
	if res.VendorVoiceID != "saved1" {
		t.Errorf("saved voice id: got %q", res.VendorVoiceID)
	}
}

func TestElevenLabsPollStatus(t *testing.T) {
	cases := []struct {
		name string
		body string
		want VoiceLifecycleStatus
	}{
		{"fine_tuned", `{"fine_tuning":{"state":{"eleven_v2":"fine_tuned"}}}`, VoiceStatusActive},
		{"training", `{"fine_tuning":{"state":{"eleven_v2":"fine_tuning"}}}`, VoiceStatusTraining},
		{"failed", `{"fine_tuning_state":"failed"}`, VoiceStatusFailed},
		{"ivc_no_ft", `{"voice_id":"x"}`, VoiceStatusActive},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(c.body))
			}))
			defer ts.Close()
			got, err := ElevenLabsPollStatus(context.Background(), ts.Client(), elevenTestProvider(ts.URL), "vx")
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("status: got %q want %q", got, c.want)
			}
		})
	}
}

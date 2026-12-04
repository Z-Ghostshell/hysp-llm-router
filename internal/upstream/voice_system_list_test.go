package upstream

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func TestElevenLabsListSystemVoices_filtersPremade(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/voices" {
			http.Error(w, "bad path", http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"voices": []map[string]any{
				{"voice_id": "pre1", "name": "Rachel", "category": "premade", "description": "calm", "labels": map[string]string{"gender": "female", "language": "en"}},
				{"voice_id": "clone1", "name": "Mine", "category": "cloned"},
				{"voice_id": "gen1", "name": "Designed", "category": "generated"},
			},
		})
	}))
	t.Cleanup(ts.Close)

	p := config.ResolvedProvider{
		Provider: config.Provider{Kind: "elevenlabs", BaseURL: ts.URL, AuthHeader: "xi-api-key"},
		APIKey:   "k",
	}
	got, err := ElevenLabsListSystemVoices(context.Background(), http.DefaultClient, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].VendorVoiceID != "pre1" || got[0].Gender != "female" {
		t.Fatalf("%+v", got)
	}
}

func TestFishListSystemVoices_publicTTS(t *testing.T) {
	var sawSelf string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/model" {
			http.Error(w, "bad path", http.StatusNotFound)
			return
		}
		sawSelf = r.URL.Query().Get("self")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"total": 2,
			"items": []map[string]any{
				{"_id": "m1", "type": "tts", "title": "Public A", "description": "d", "languages": []string{"en"}},
				{"_id": "m2", "type": "svc", "title": "Skip SVC"},
			},
			"has_more": false,
		})
	}))
	t.Cleanup(ts.Close)

	p := config.ResolvedProvider{
		Provider: config.Provider{Kind: "fish", BaseURL: ts.URL, AuthHeader: "bearer"},
		APIKey:   "k",
	}
	got, err := FishListSystemVoices(context.Background(), http.DefaultClient, p)
	if err != nil {
		t.Fatal(err)
	}
	if sawSelf != "false" {
		t.Fatalf("self=%q", sawSelf)
	}
	if len(got) != 1 || got[0].VendorVoiceID != "m1" || got[0].Category != "public" {
		t.Fatalf("%+v", got)
	}
}

func TestInworldListSystemVoices_mapsFields(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/voices/v1/voices") {
			http.Error(w, "bad path", http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"voices": []map[string]string{
				{"voiceId": "Alex", "displayName": "Alex", "description": "Test"},
			},
		})
	}))
	t.Cleanup(ts.Close)

	p := config.ResolvedProvider{
		Provider: config.Provider{Kind: "inworld", BaseURL: ts.URL, AuthHeader: "basic"},
		APIKey:   "secret",
	}
	got, err := InworldListSystemVoices(context.Background(), http.DefaultClient, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].VendorVoiceID != "Alex" || got[0].DisplayName != "Alex" {
		t.Fatalf("%+v", got)
	}
}

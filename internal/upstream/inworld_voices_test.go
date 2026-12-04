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

func TestFetchInworldVoiceList_authQueryAndParse(t *testing.T) {
	var sawAuth string
	var sawPath string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		sawPath = r.URL.Path
		q := r.URL.Query()["languages"]
		if len(q) != 2 || q[0] != "EN_US" || q[1] != "es" {
			http.Error(w, "bad langs", http.StatusBadRequest)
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
		Provider: config.Provider{
			Kind:       "inworld",
			BaseURL:    ts.URL,
			AuthHeader: "basic",
		},
		APIKey: "secret",
	}
	v, err := FetchInworldVoiceList(context.Background(), http.DefaultClient, p, []string{"EN_US", "es"})
	if err != nil {
		t.Fatal(err)
	}
	if sawPath != "/voices/v1/voices" || !strings.HasPrefix(sawAuth, "Basic ") {
		t.Fatalf("path=%q auth=%q", sawPath, sawAuth)
	}
	if len(v) != 1 || v[0].VoiceID != "Alex" {
		t.Fatalf("%+v", v)
	}
}

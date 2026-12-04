package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

func TestVideos_createReturnsQueuedJob(t *testing.T) {
	t.Setenv("VTX_KEY", "test-key")

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.Contains(r.URL.Path, ":predictLongRunning") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"name":"projects/p/locations/us-central1/publishers/google/models/veo-m/operations/op1"}`))
	}))
	t.Cleanup(upstream.Close)

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: vtx
    kind: vertexai-native
    base_url: "` + upstream.URL + `/v1/projects/p/locations/us-central1/publishers/google/models"
    api_key_env: VTX_KEY
models:
  veo-m:
    capabilities: [chat, video]
    routing:
      strategy: round_robin
      accounts:
        - provider: vtx
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	payload := map[string]any{
		"model":   "veo-m",
		"prompt":  "A teal coupe on a desert highway.",
		"size":    "1280x720",
		"seconds": "8",
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Post(ts.URL+"/v1/videos", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status %d: %s", res.StatusCode, b)
	}
	var got map[string]any
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got["object"] != "video" {
		t.Fatalf("object: %#v", got["object"])
	}
	if got["status"] != "queued" {
		t.Fatalf("status: %#v", got["status"])
	}
	id, _ := got["id"].(string)
	if !strings.HasPrefix(id, "video_") {
		t.Fatalf("id: %q", id)
	}
	if got["model"] != "veo-m" {
		t.Fatalf("model: %#v", got["model"])
	}
}

func TestVideos_pollMapsCompleted(t *testing.T) {
	t.Setenv("VTX_KEY", "test-key")

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, ":predictLongRunning") {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"name":"projects/p/locations/us-central1/publishers/google/models/veo-m/operations/op2"}`))
			return
		}
		if strings.Contains(r.URL.Path, ":fetchPredictOperation") {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"done": true,
				"response": {
					"videos": [{"bytesBase64Encoded": "ZmFrZQ=="}]
				}
			}`))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(upstream.Close)

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: vtx
    kind: vertexai-native
    base_url: "` + upstream.URL + `/v1/projects/p/locations/us-central1/publishers/google/models"
    api_key_env: VTX_KEY
models:
  veo-m:
    capabilities: [chat, video]
    routing:
      strategy: round_robin
      accounts:
        - provider: vtx
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	start, err := json.Marshal(map[string]any{"model": "veo-m", "prompt": "x", "seconds": "4"})
	if err != nil {
		t.Fatal(err)
	}
	cr, err := http.Post(ts.URL+"/v1/videos", "application/json", bytes.NewReader(start))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(cr.Body)
	_ = cr.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if cr.StatusCode != http.StatusOK {
		t.Fatalf("create status %d: %s", cr.StatusCode, body)
	}
	var created map[string]any
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	vid, _ := created["id"].(string)

	pr, err := http.Get(ts.URL + "/v1/videos/" + vid)
	if err != nil {
		t.Fatal(err)
	}
	pollBody, err := io.ReadAll(pr.Body)
	_ = pr.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if pr.StatusCode != http.StatusOK {
		t.Fatalf("poll status %d: %s", pr.StatusCode, pollBody)
	}
	var polled map[string]any
	if err := json.Unmarshal(pollBody, &polled); err != nil {
		t.Fatal(err)
	}
	if polled["status"] != "completed" {
		t.Fatalf("poll status field: %#v", polled["status"])
	}

	co, err := http.Get(ts.URL + "/v1/videos/" + vid + "/content")
	if err != nil {
		t.Fatal(err)
	}
	cb, err := io.ReadAll(co.Body)
	_ = co.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if co.StatusCode != http.StatusOK {
		t.Fatalf("content status %d: %s", co.StatusCode, cb)
	}
	if string(cb) != "fake" {
		t.Fatalf("content bytes: %q", cb)
	}
}

package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/upstream"
)

// TestAudioSpeech_volcengineEndToEnd exercises the full inbound route: logical
// model rewrite into X-Api-Resource-Id, YAML speech_params, and stripping of the
// internal upstream-units header before the client sees the response.
func TestAudioSpeech_volcengineEndToEnd(t *testing.T) {
	t.Setenv("VOLC_TEST_KEY", "vk-secret")

	var sawResourceID, sawAPIKey string
	var sawBody map[string]any
	vendor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/tts/unidirectional" {
			http.NotFound(w, r)
			return
		}
		sawResourceID = r.Header.Get("X-Api-Resource-Id")
		sawAPIKey = r.Header.Get("X-Api-Key")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &sawBody)
		audio := base64.StdEncoding.EncodeToString([]byte("MP3DATA"))
		fmt.Fprintf(w, "{\"code\":0,\"message\":\"\",\"data\":%q}\n", audio)
		fmt.Fprint(w, "{\"code\":20000000,\"message\":\"ok\",\"usage\":{\"text_words\":4}}\n")
	}))
	t.Cleanup(vendor.Close)

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
speech_param_profiles:
  doubao_zh:
    volcengine:
      sample_rate: 48000
      additions:
        explicit_language: zh-cn
providers:
  - id: volc
    kind: volcengine
    base_url: "` + vendor.URL + `"
    api_key_env: VOLC_TEST_KEY
models:
  doubao-seed-tts-2.0:
    upstream_model: seed-tts-2.0
    capabilities: [audio]
    client_apis: [openai_audio_speech]
    speech_params_profile: doubao_zh
    routing:
      strategy: round_robin
      accounts:
        - provider: volc
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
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

	payload, err := json.Marshal(map[string]any{
		"model":        "doubao-seed-tts-2.0",
		"input":        "你好世界",
		"voice":        "zh_female_vv_uranus_bigtts",
		"emotion":      "happy",
		"instructions": "语速慢一点",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Post(ts.URL+"/v1/audio/speech", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status %d: %s", res.StatusCode, b)
	}
	got, _ := io.ReadAll(res.Body)
	if string(got) != "MP3DATA" {
		t.Fatalf("audio: got %q", got)
	}
	// The unit hint is an internal signal and must not leak to the client.
	if v := res.Header.Get(upstream.HeaderUpstreamUnits); v != "" {
		t.Errorf("internal units header leaked to client: %q", v)
	}
	if sawResourceID != "seed-tts-2.0" {
		t.Errorf("X-Api-Resource-Id: got %q, want the model's upstream_model", sawResourceID)
	}
	if sawAPIKey != "vk-secret" {
		t.Errorf("X-Api-Key: got %q", sawAPIKey)
	}

	reqParams, _ := sawBody["req_params"].(map[string]any)
	audioParams, _ := reqParams["audio_params"].(map[string]any)
	if audioParams["sample_rate"] != float64(48000) {
		t.Errorf("sample_rate from profile: got %v", audioParams["sample_rate"])
	}
	if audioParams["emotion"] != "happy" {
		t.Errorf("emotion from request: got %v", audioParams["emotion"])
	}
	raw, _ := reqParams["additions"].(string)
	var additions map[string]any
	if err := json.Unmarshal([]byte(raw), &additions); err != nil {
		t.Fatalf("additions should be a JSON string: %v", err)
	}
	if additions["explicit_language"] != "zh-cn" {
		t.Errorf("explicit_language from profile: got %v", additions["explicit_language"])
	}
	ctxTexts, _ := additions["context_texts"].([]any)
	if len(ctxTexts) != 1 || ctxTexts[0] != "语速慢一点" {
		t.Errorf("context_texts from instructions: got %v", additions["context_texts"])
	}
}

// TestAudioSpeech_voiceCatalogIsNotAFilter pins the contract that speech_voices is
// a discovery catalog only: a voice absent from it still reaches the vendor. This
// is what lets newly released vendor voices be used without a config change.
func TestAudioSpeech_voiceCatalogIsNotAFilter(t *testing.T) {
	t.Setenv("VOLC_CATALOG_KEY", "k")

	var sawSpeaker string
	vendor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		reqParams, _ := body["req_params"].(map[string]any)
		sawSpeaker, _ = reqParams["speaker"].(string)
		audio := base64.StdEncoding.EncodeToString([]byte("AUDIO"))
		fmt.Fprintf(w, "{\"code\":0,\"message\":\"\",\"data\":%q}\n", audio)
		fmt.Fprint(w, "{\"code\":20000000,\"message\":\"ok\"}\n")
	}))
	t.Cleanup(vendor.Close)

	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	// The catalog lists exactly one voice.
	yaml := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: volc
    kind: volcengine
    base_url: "` + vendor.URL + `"
    api_key_env: VOLC_CATALOG_KEY
models:
  doubao-seed-tts-2.0:
    upstream_model: seed-tts-2.0
    capabilities: [audio]
    speech_voices:
      - id: zh_female_vv_uranus_bigtts
        name: Vivi 2.0
    routing:
      strategy: round_robin
      accounts:
        - provider: volc
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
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

	// Synthesize with a voice that is NOT in the catalog.
	const uncatalogued = "zh_male_newly_released_uranus_bigtts"
	payload, err := json.Marshal(map[string]any{
		"model": "doubao-seed-tts-2.0",
		"input": "hi",
		"voice": uncatalogued,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Post(ts.URL+"/v1/audio/speech", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("uncatalogued voice was rejected: status %d: %s", res.StatusCode, b)
	}
	if sawSpeaker != uncatalogued {
		t.Errorf("speaker forwarded upstream: got %q, want the request value %q", sawSpeaker, uncatalogued)
	}

	// The catalog itself is unchanged — it advertises, it does not gate.
	vres, err := http.Get(ts.URL + "/v1/audio/voices?model=doubao-seed-tts-2.0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = vres.Body.Close() }()
	var listed struct {
		Data []struct{ ID string } `json:"data"`
	}
	if err := json.NewDecoder(vres.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Data) != 1 || listed.Data[0].ID != "zh_female_vv_uranus_bigtts" {
		t.Errorf("catalog: got %+v, want only the configured voice", listed.Data)
	}
}

func TestTakeUpstreamUnits(t *testing.T) {
	cases := []struct {
		name   string
		header string
		want   int64
		wantOK bool
		hasHdr bool
	}{
		{name: "valid count", header: "42", want: 42, wantOK: true, hasHdr: true},
		{name: "absent header", header: "", wantOK: false},
		{name: "non-numeric", header: "abc", wantOK: false, hasHdr: true},
		{name: "negative", header: "-1", wantOK: false, hasHdr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{Header: http.Header{}}
			if tc.hasHdr {
				resp.Header.Set(upstream.HeaderUpstreamUnits, tc.header)
			}
			got, ok := takeUpstreamUnits(resp)
			if ok != tc.wantOK {
				t.Fatalf("ok: got %v, want %v", ok, tc.wantOK)
			}
			if ok && *got != tc.want {
				t.Fatalf("units: got %d, want %d", *got, tc.want)
			}
			// The header is always consumed so it cannot reach the client.
			if v := resp.Header.Get(upstream.HeaderUpstreamUnits); tc.hasHdr && v != "" {
				t.Errorf("header not stripped: %q", v)
			}
		})
	}
}

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/usage"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/videotask"
)

func TestMiniMax_v2CreateQueryFileAndURLRewrite(t *testing.T) {
	var gotCreatePath, gotQueryPath, gotFilePath, gotDeletePath string
	var gotCreateAuth string
	var gotCreateBody []byte

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v2/video_generation":
			gotCreatePath = r.URL.Path
			gotCreateAuth = r.Header.Get("Authorization")
			var err error
			gotCreateBody, err = io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read body: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"task_id":"task-1","base_resp":{"status_code":0,"status_msg":"success"}}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v2/query/video_generation/"):
			gotQueryPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"task_id":"task-1","status":"Success","file_id":"task-1","content":{"url":"https://api.example.com/v2/files/task-1"},"base_resp":{"status_code":0,"status_msg":"success"}}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v2/video_generation/"):
			gotDeletePath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"task_id":"task-1","base_resp":{"status_code":0,"status_msg":"success"}}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v2/files/"):
			gotFilePath = r.URL.Path
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("mp4-bytes"))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(upstream.Close)

	ts := newMiniMaxRouter(t, upstream.URL)
	payload := []byte(`{"model":"minimax-h3-local","content":[{"type":"text","text":"cat"}],"duration":5,"resolution":"640x480","seed":77}`)
	res, err := http.Post(ts.URL+"/v2/video_generation", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("create status %d: %s", res.StatusCode, b)
	}
	if gotCreatePath != "/v2/video_generation" {
		t.Fatalf("create path %q", gotCreatePath)
	}
	if gotCreateAuth != "" {
		t.Fatalf("local h3-api should not receive Authorization, got %q", gotCreateAuth)
	}
	var forwarded struct {
		Model string `json:"model"`
		Seed  int    `json:"seed"`
	}
	if err := json.Unmarshal(gotCreateBody, &forwarded); err != nil {
		t.Fatal(err)
	}
	if forwarded.Model != "MiniMax-H3" {
		t.Fatalf("upstream model %q want MiniMax-H3", forwarded.Model)
	}
	if forwarded.Seed != 77 {
		t.Fatalf("seed %d want 77", forwarded.Seed)
	}

	q, err := http.Get(ts.URL + "/v2/query/video_generation/task-1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Body.Close() }()
	if q.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(q.Body)
		t.Fatalf("query status %d: %s", q.StatusCode, b)
	}
	if gotQueryPath != "/v2/query/video_generation/task-1" {
		t.Fatalf("query path %q", gotQueryPath)
	}
	var query map[string]any
	if err := json.NewDecoder(q.Body).Decode(&query); err != nil {
		t.Fatal(err)
	}
	content, _ := query["content"].(map[string]any)
	url, _ := content["url"].(string)
	wantURL := ts.URL + "/v2/files/task-1"
	if url != wantURL {
		t.Fatalf("rewritten content.url %q want %q", url, wantURL)
	}

	f, err := http.Get(ts.URL + "/v2/files/task-1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Body.Close() }()
	blob, _ := io.ReadAll(f.Body)
	if f.StatusCode != http.StatusOK || string(blob) != "mp4-bytes" {
		t.Fatalf("file status %d body %q", f.StatusCode, blob)
	}
	if gotFilePath != "/v2/files/task-1" {
		t.Fatalf("file path %q", gotFilePath)
	}

	delReq, err := http.NewRequest(http.MethodDelete, ts.URL+"/v2/video_generation/task-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	del, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = del.Body.Close() }()
	if del.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(del.Body)
		t.Fatalf("delete status %d: %s", del.StatusCode, b)
	}
	if gotDeletePath != "/v2/video_generation/task-1" {
		t.Fatalf("delete path %q", gotDeletePath)
	}
}

func TestMiniMax_createRetries429(t *testing.T) {
	orig := minimaxCreateRetryWait
	minimaxCreateRetryWait = time.Millisecond
	t.Cleanup(func() { minimaxCreateRetryWait = orig })

	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n < 3 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"base_resp":{"status_code":1004,"status_msg":"busy"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"task_id":"ok","base_resp":{"status_code":0,"status_msg":"success"}}`))
	}))
	t.Cleanup(upstream.Close)

	ts := newMiniMaxRouter(t, upstream.URL)
	res, err := http.Post(ts.URL+"/v2/video_generation", "application/json", strings.NewReader(`{"model":"minimax-h3-local","content":[{"type":"text","text":"x"}],"duration":5}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status %d: %s", res.StatusCode, b)
	}
	if hits.Load() != 3 {
		t.Fatalf("hits %d want 3", hits.Load())
	}
}

func TestMiniMax_doesNotRewriteResolution(t *testing.T) {
	var gotBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"task_id":"t","base_resp":{"status_code":0,"status_msg":"success"}}`))
	}))
	t.Cleanup(upstream.Close)
	ts := newMiniMaxRouter(t, upstream.URL)
	payload := []byte(`{"model":"minimax-h3-local","content":[{"type":"text","text":"x"}],"duration":5,"resolution":"864x480"}`)
	res, err := http.Post(ts.URL+"/v2/video_generation", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	var forwarded struct {
		Resolution string `json:"resolution"`
	}
	if err := json.Unmarshal(gotBody, &forwarded); err != nil {
		t.Fatal(err)
	}
	if forwarded.Resolution != "864x480" {
		t.Fatalf("resolution %q was rewritten", forwarded.Resolution)
	}
}

func newMiniMaxRouter(t *testing.T, upstreamURL string) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: h3
    kind: minimax
    base_url: "` + upstreamURL + `"
models:
  minimax-h3-local:
    upstream_model: MiniMax-H3
    capabilities: [video]
    client_apis: [minimax_video]
    routing:
      strategy: round_robin
      accounts:
        - provider: h3
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)
	return ts
}

func TestParseMiniMaxCreateMeta(t *testing.T) {
	t2v := parseMiniMaxCreateMeta([]byte(`{"content":[{"type":"text","text":"hi"}]}`))
	if t2v.Mode != "t2v" || t2v.Duration != 5 || t2v.Quality != "turbo" {
		t.Fatalf("t2v: %+v", t2v)
	}
	i2va := parseMiniMaxCreateMeta([]byte(`{"duration":8,"quality":"base","resolution":"864x480","content":[{"type":"image_url","image_url":{"url":"x"}}]}`))
	if i2va.Mode != "i2va" || i2va.Duration != 8 || i2va.Quality != "base" || i2va.Resolution != "864x480" {
		t.Fatalf("i2va: %+v", i2va)
	}
	frame := parseMiniMaxCreateMeta([]byte(`{"content":[{"type":"image_url","role":"first_frame"}]}`))
	if frame.Mode != "i2va" {
		t.Fatalf("frame: %+v", frame)
	}
	r2va := parseMiniMaxCreateMeta([]byte(`{"ratio":"16:9","content":[{"type":"text","text":"hello"},{"type":"image_url","role":"reference_image"},{"type":"video_url","role":"reference_video"},{"type":"audio_url","role":"reference_audio"}]}`))
	if r2va.Mode != "r2va" || r2va.PromptChars != 5 || r2va.RefImageCount != 1 || r2va.RefVideoCount != 1 || r2va.RefAudioCount != 1 || r2va.Ratio != "16:9" {
		t.Fatalf("r2va: %+v", r2va)
	}
}

func TestMiniMaxCreateSuccessRequiresBaseStatus(t *testing.T) {
	ok := parseMiniMaxCreateResult([]byte(`{"task_id":"t1","queue_ahead":2,"base_resp":{"status_code":0,"status_msg":"success"}}`))
	if ok.TaskID != "t1" || !miniMaxCreateSuccess(200, ok.BaseStatus) || ok.QueueAhead == nil || *ok.QueueAhead != 2 || ok.BaseMsg != "success" {
		t.Fatalf("success: %+v", ok)
	}
	bad := parseMiniMaxCreateResult([]byte(`{"task_id":"t2","base_resp":{"status_code":1002}}`))
	if miniMaxCreateSuccess(200, bad.BaseStatus) {
		t.Fatal("non-zero base_resp should fail")
	}
	if miniMaxCreateSuccess(200, nil) || miniMaxCreateSuccess(429, ok.BaseStatus) {
		t.Fatal("missing base status or non-2xx should fail")
	}
}

func TestMiniMaxUsageMetaIncludesCreateDetail(t *testing.T) {
	ahead := 3
	meta := miniMaxUsageMeta(miniMaxCreateMeta{
		Duration: 6, Resolution: "640x480", Quality: "turbo", Mode: "t2v", PromptChars: 12,
	}, miniMaxCreateResult{TaskID: "job", BaseStatus: intPtr(0), BaseMsg: "success", QueueAhead: &ahead}, 2, "h3")
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"create_retries":2`, `"queue_ahead":3`, `"prompt_chars":12`, `"provider":"h3"`, `"base_status_msg":"success"`} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Fatalf("missing %s in %s", want, raw)
		}
	}
}

func TestMiniMaxCreateRegistersAndDeleteCancels(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodPost:
			_, _ = w.Write([]byte(`{"task_id":"job-9","queue_ahead":1,"base_resp":{"status_code":0,"status_msg":"success"}}`))
		case http.MethodDelete:
			_, _ = w.Write([]byte(`{"task_id":"job-9","base_resp":{"status_code":0,"status_msg":"success"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(upstream.Close)

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: h3
    kind: minimax
    base_url: "` + upstream.URL + `"
models:
  minimax-h3-local:
    upstream_model: MiniMax-H3
    capabilities: [video]
    client_apis: [minimax_video]
    routing:
      strategy: round_robin
      accounts:
        - provider: h3
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
	mem := videotask.NewMemory()
	tracker := videotask.New(context.Background(), mem, func(context.Context, string, string, string, string, []byte) (int, []byte, error) {
		return http.StatusOK, []byte(`{"tasks":[],"missing":[]}`), nil
	}, videotask.Options{Interval: time.Hour})
	t.Cleanup(tracker.Close)
	srv.AttachVideoTasks(tracker)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	body := `{"model":"minimax-h3-local","content":[{"type":"text","text":"cat"}],"duration":5,"resolution":"640x480"}`
	res, err := http.Post(ts.URL+"/v2/video_generation", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("create %d %s", res.StatusCode, b)
	}
	created := waitVideoTask(t, mem, "h3", "job-9")
	if created.Status != videotask.StatusQueueing || created.LogicalModel != "minimax-h3-local" || created.QueueAheadAtSubmit == nil || *created.QueueAheadAtSubmit != 1 {
		t.Fatalf("registered %+v", created)
	}
	if created.ProviderKind != "minimax" || created.UpstreamModel != "MiniMax-H3" {
		t.Fatalf("route identity %+v", created)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"base_resp":{"status_code":1002,"status_msg":"bad"}}`))
	}))
	t.Cleanup(bad.Close)
	// A failed create must not register. Reuse the same tracker against a fresh router.
	cfg2, idx2 := loadMiniMaxCfg(t, bad.URL)
	eng2 := router.NewEngine(cfg2, idx2, http.DefaultClient)
	srv2 := NewServer(cfg2, idx2, eng2, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
	srv2.AttachVideoTasks(tracker)
	ts2 := httptest.NewServer(srv2.Router())
	t.Cleanup(ts2.Close)
	failRes, err := http.Post(ts2.URL+"/v2/video_generation", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = failRes.Body.Close() }()
	if failRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("fail status %d", failRes.StatusCode)
	}
	time.Sleep(700 * time.Millisecond)
	if _, ok := mem.Get("h3", ""); ok {
		t.Fatal("empty task id should not register")
	}
	page, err := mem.List(context.Background(), videotask.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 {
		t.Fatalf("failed create registered a task: %+v", page.Tasks)
	}

	del, err := http.NewRequest(http.MethodDelete, ts.URL+"/v2/video_generation/job-9", nil)
	if err != nil {
		t.Fatal(err)
	}
	delRes, err := http.DefaultClient.Do(del)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = delRes.Body.Close() }()
	if delRes.StatusCode != http.StatusOK {
		t.Fatalf("delete %d", delRes.StatusCode)
	}
	cancelled, _ := mem.Get("h3", "job-9")
	if cancelled.Status != videotask.StatusCancelled {
		t.Fatalf("cancel status %s", cancelled.Status)
	}
}

func loadMiniMaxCfg(t *testing.T, upstreamURL string) (*config.Config, *config.Index) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: h3
    kind: minimax
    base_url: "` + upstreamURL + `"
models:
  minimax-h3-local:
    upstream_model: MiniMax-H3
    capabilities: [video]
    client_apis: [minimax_video]
    routing:
      strategy: round_robin
      accounts:
        - provider: h3
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, idx, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, idx
}

func waitVideoTask(t *testing.T, mem *videotask.Memory, provider, id string) videotask.Task {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if task, ok := mem.Get(provider, id); ok {
			return task
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("task %s was not registered", id)
	return videotask.Task{}
}

func intPtr(n int) *int { return &n }

func TestBuildVideoUsageRecord(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/v2/video_generation", nil)
	sec := int64(8)
	rec := buildVideoUsageRecord(req, videoUsageInput{
		LogicalModel: "minimax-h3-local",
		Seconds:      &sec,
		StatusCode:   200,
		Success:      true,
		Meta:         map[string]any{"api": "minimax_v2", "mode": "r2va"},
	})
	if rec.Modality != usage.ModalityVideo || rec.Endpoint != usage.EndpointVideos {
		t.Fatalf("modality/endpoint: %+v", rec)
	}
	if rec.Units == nil || *rec.Units != 1 || rec.UnitSecondary == nil || *rec.UnitSecondary != 8 {
		t.Fatalf("units: %+v secondary %#v", rec.Units, rec.UnitSecondary)
	}
	if rec.AccountID != "" || rec.APIKeyID != 0 {
		t.Fatalf("identity should be empty without auth context: %+v", rec)
	}
	if !bytes.Contains(rec.UsageJSON, []byte(`"mode":"r2va"`)) {
		t.Fatalf("usage json %s", rec.UsageJSON)
	}
}

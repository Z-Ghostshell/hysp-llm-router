package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/videotask"
)

func TestAdminVideoTasks(t *testing.T) {
	cfg, idx := adminUsageTestConfig(t)
	cfg.Router.AdminAPIKeyEnv = ""
	eng := router.NewEngine(cfg, idx, http.DefaultClient)
	srv := NewServer(cfg, idx, eng, slog.Default(), nil, nil, nil, nil, nil, nil, nil, nil)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	disabled, err := http.Get(ts.URL + "/v1/admin/usage/video-tasks")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = disabled.Body.Close() }()
	if disabled.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("disabled status %d", disabled.StatusCode)
	}

	mem := videotask.NewMemory()
	now := time.Now()
	q, run, e2e := int64(4000), int64(16000), int64(20000)
	_ = mem.InsertIgnore(context.Background(), []videotask.Task{{
		TaskID: "job", ProviderID: "h3", LogicalModel: "minimax-h3-local", Mode: "t2v",
		Status: videotask.StatusSuccess, CreatedAt: now, QueueWaitMs: &q, RunMs: &run, E2EMs: &e2e,
	}})
	tracker := videotask.New(context.Background(), mem, func(context.Context, string, string, string, string, []byte) (int, []byte, error) {
		return http.StatusOK, nil, nil
	}, videotask.Options{Interval: time.Hour})
	t.Cleanup(tracker.Close)
	srv.AttachVideoTasks(tracker)

	bad, err := http.Get(ts.URL + "/v1/admin/usage/video-tasks?status=nope")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bad.Body.Close() }()
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad status filter %d", bad.StatusCode)
	}

	res, err := http.Get(ts.URL + "/v1/admin/usage/video-tasks?model=minimax-h3-local&from=now-1h&to=now")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("list %d %s", res.StatusCode, body)
	}
	var page videotask.ListPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Tasks) != 1 || page.Tasks[0].TaskID != "job" {
		t.Fatalf("page %+v", page)
	}

	sumRes, err := http.Get(ts.URL + "/v1/admin/usage/video-tasks/summary?from=now-1h&to=now&group_by=mode")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sumRes.Body.Close() }()
	sumBody, _ := io.ReadAll(sumRes.Body)
	if sumRes.StatusCode != http.StatusOK {
		t.Fatalf("summary %d %s", sumRes.StatusCode, sumBody)
	}
	var sum videotask.Summary
	if err := json.Unmarshal(sumBody, &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Counts[videotask.StatusSuccess] != 1 || sum.QueueWait.P50 == nil || *sum.QueueWait.P50 != 4000 {
		t.Fatalf("summary %+v", sum)
	}
	if len(sum.Groups) != 1 || sum.Groups[0].Key != "t2v" {
		t.Fatalf("groups %+v", sum.Groups)
	}

	grp, err := http.Get(ts.URL + "/v1/admin/usage/video-tasks/summary?group_by=nope")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = grp.Body.Close() }()
	if grp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad group %d", grp.StatusCode)
	}
}

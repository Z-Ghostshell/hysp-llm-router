package videotask

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestApplySnapUpstreamTiming(t *testing.T) {
	created := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	enqueued := created
	started := created.Add(10 * time.Second)
	finished := created.Add(40 * time.Second)
	task := Task{Status: StatusQueueing, CreatedAt: created, CreateMs: 250}
	snap := Snap{
		Found:      true,
		Status:     StatusSuccess,
		EnqueuedAt: &enqueued,
		StartedAt:  &started,
		FinishedAt: &finished,
		GPUExecMs:  int64Ptr(30000),
	}
	got, terminal := ApplySnap(task, snap, finished.Add(time.Second), time.Second)
	if !terminal || got.TimingSource != TimingUpstream {
		t.Fatalf("terminal=%v source=%s", terminal, got.TimingSource)
	}
	if *got.QueueWaitMs != 10000 || *got.RunMs != 30000 || *got.E2EMs != 40250 {
		t.Fatalf("timing q=%d run=%d e2e=%d", *got.QueueWaitMs, *got.RunMs, *got.E2EMs)
	}
}

func TestApplySnapObservedWhenTimestampsMissing(t *testing.T) {
	created := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	task := Task{Status: StatusQueueing, CreatedAt: created, CreateMs: 100}
	processingAt := created.Add(5 * time.Second)
	mid, terminal := ApplySnap(task, Snap{Found: true, Status: StatusProcessing}, processingAt, time.Second)
	if terminal || mid.ObservedProcessingAt == nil || !mid.ObservedProcessingAt.Equal(processingAt) {
		t.Fatalf("processing: %+v terminal=%v", mid.ObservedProcessingAt, terminal)
	}
	doneAt := created.Add(25 * time.Second)
	got, terminal := ApplySnap(mid, Snap{Found: true, Status: StatusSuccess}, doneAt, time.Second)
	if !terminal || got.TimingSource != TimingObserved {
		t.Fatalf("source=%s terminal=%v", got.TimingSource, terminal)
	}
	if *got.QueueWaitMs != 5000 || *got.RunMs != 20000 || *got.E2EMs != 25100 {
		t.Fatalf("timing q=%d run=%d e2e=%d", *got.QueueWaitMs, *got.RunMs, *got.E2EMs)
	}
}

func TestParseBatchMetricsAndErrorObject(t *testing.T) {
	body := []byte(`{
	  "tasks": [{
	    "task_id": "t1",
	    "status": "Success",
	    "enqueued_at": "2026-12-03T00:00:00+00:00",
	    "started_at": "2026-12-03T00:00:10+00:00",
	    "finished_at": "2026-12-03T00:00:40.5+00:00",
	    "file_id": "t1",
	    "video_width": 640,
	    "video_height": 480,
	    "metrics": {"elapsed_s": 30.5, "prepare_s": 1.25, "cold_start": true, "length": 124, "seconds": 5.16, "peak_vram": {"memory_used_mib": 12000}}
	  }],
	  "missing": ["gone"]
	}`)
	view, err := ParseBatch(body)
	if err != nil {
		t.Fatal(err)
	}
	if !view.Missing["gone"] {
		t.Fatal("missing")
	}
	snap := view.ByID["t1"]
	if snap.Status != StatusSuccess || *snap.GPUExecMs != 30500 || *snap.PrepareMs != 1250 || snap.ColdStart == nil || !*snap.ColdStart {
		t.Fatalf("metrics: %+v", snap)
	}
	if *snap.OutputFrames != 124 || *snap.VideoWidth != 640 || len(snap.PeakVRAM) == 0 {
		t.Fatalf("result: %+v", snap)
	}
	q, err := ParseQuery([]byte(`{"task_id":"t2","status":"Fail","error":{"message":"gpu exploded"}}`))
	if err != nil || q.ErrorMessage != "gpu exploded" {
		t.Fatalf("query: %+v %v", q, err)
	}
}

func TestTrackerBatchSuccessAndDuplicateRegister(t *testing.T) {
	mem := NewMemory()
	var mu sync.Mutex
	var calls int
	fetch := func(_ context.Context, _, _, method, suffix string, body []byte) (int, []byte, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		if method != http.MethodPost || suffix != "v1/tasks/query" {
			t.Errorf("unexpected %s %s", method, suffix)
		}
		return http.StatusOK, []byte(`{
		  "tasks":[{
		    "task_id":"job-1","status":"Success",
		    "enqueued_at":"2026-12-03T00:00:00+00:00",
		    "started_at":"2026-12-03T00:00:04+00:00",
		    "finished_at":"2026-12-03T00:00:20+00:00",
		    "metrics":{"elapsed_s":12,"cold_start":false}
		  }],
		  "missing":[]
		}`), nil
	}
	tr := New(context.Background(), mem, fetch, Options{Interval: time.Hour, MaxAge: 24 * time.Hour})
	defer tr.Close()
	created := time.Now().Add(-time.Minute)
	task := Task{
		TaskID: "job-1", ProviderID: "h3-api-nexus", LogicalModel: "minimax-h3-local",
		Status: StatusQueueing, CreatedAt: created, NextPollAt: created, CreateMs: 80, Mode: "t2v", Quality: "turbo",
	}
	if err := mem.InsertIgnore(context.Background(), []Task{task, task}); err != nil {
		t.Fatal(err)
	}
	page, err := mem.List(context.Background(), ListFilter{})
	if err != nil || page.Total != 1 {
		t.Fatalf("dedup total=%d err=%v", page.Total, err)
	}
	tr.Poll(context.Background())
	got, ok := mem.Get("h3-api-nexus", "job-1")
	if !ok || got.Status != StatusSuccess || got.TimingSource != TimingUpstream {
		t.Fatalf("got %+v ok=%v", got, ok)
	}
	if *got.QueueWaitMs != 4000 || *got.RunMs != 16000 || *got.E2EMs != 20080 {
		t.Fatalf("timing q=%d run=%d e2e=%d", *got.QueueWaitMs, *got.RunMs, *got.E2EMs)
	}
	if got.ColdStart == nil || *got.ColdStart || *got.GPUExecMs != 12000 {
		t.Fatalf("metrics cold=%v gpu=%v", got.ColdStart, got.GPUExecMs)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("calls=%d", calls)
	}
}

func TestTrackerFallsBackToSingleAndMarksLost(t *testing.T) {
	mem := NewMemory()
	fetch := func(_ context.Context, _, _, method, suffix string, _ []byte) (int, []byte, error) {
		if method == http.MethodPost {
			return http.StatusNotFound, []byte(`{"detail":"not found"}`), nil
		}
		if suffix == "v2/query/video_generation/gone" {
			return http.StatusNotFound, nil, nil
		}
		return http.StatusOK, []byte(`{"task_id":"live","status":"Queueing"}`), nil
	}
	tr := New(context.Background(), mem, fetch, Options{Interval: time.Hour})
	defer tr.Close()
	created := time.Now().Add(-time.Minute)
	_ = mem.InsertIgnore(context.Background(), []Task{
		{TaskID: "gone", ProviderID: "p", LogicalModel: "m", Status: StatusQueueing, CreatedAt: created, NextPollAt: created},
		{TaskID: "live", ProviderID: "p", LogicalModel: "m", Status: StatusQueueing, CreatedAt: created, NextPollAt: created},
	})
	tr.Poll(context.Background())
	gone, _ := mem.Get("p", "gone")
	live, _ := mem.Get("p", "live")
	if gone.Status != StatusLost || gone.TimingSource != TimingObserved {
		t.Fatalf("gone %+v", gone)
	}
	if live.Status != StatusQueueing || live.PollCount != 1 {
		t.Fatalf("live %+v", live)
	}
}

func TestTrackerBatchMissingAndMaxAgeAndBackoff(t *testing.T) {
	mem := NewMemory()
	fetch := func(_ context.Context, _, _, _, _ string, _ []byte) (int, []byte, error) {
		return 0, nil, context.DeadlineExceeded
	}
	tr := New(context.Background(), mem, fetch, Options{Interval: time.Hour, MaxAge: time.Hour})
	defer tr.Close()
	old := time.Now().Add(-2 * time.Hour)
	recent := time.Now().Add(-time.Minute)
	_ = mem.InsertIgnore(context.Background(), []Task{
		{TaskID: "old", ProviderID: "p", LogicalModel: "m", Status: StatusQueueing, CreatedAt: old, NextPollAt: old},
		{TaskID: "err", ProviderID: "p", LogicalModel: "m", Status: StatusProcessing, CreatedAt: recent, NextPollAt: recent},
	})
	tr.Poll(context.Background())
	aged, _ := mem.Get("p", "old")
	if aged.Status != StatusLost || aged.ErrorMessage != "tracked past max age" {
		t.Fatalf("aged %+v", aged)
	}
	failed, _ := mem.Get("p", "err")
	if failed.Status != StatusProcessing || failed.PollErrors != 1 || !failed.NextPollAt.After(time.Now()) {
		t.Fatalf("backoff %+v", failed)
	}

	mem2 := NewMemory()
	fetch2 := func(_ context.Context, _, _, _, _ string, _ []byte) (int, []byte, error) {
		return http.StatusOK, []byte(`{"tasks":[],"missing":["m1"]}`), nil
	}
	tr2 := New(context.Background(), mem2, fetch2, Options{Interval: time.Hour, MaxAge: 24 * time.Hour})
	defer tr2.Close()
	_ = mem2.InsertIgnore(context.Background(), []Task{
		{TaskID: "m1", ProviderID: "p", LogicalModel: "m", Status: StatusQueueing, CreatedAt: recent, NextPollAt: recent},
	})
	tr2.Poll(context.Background())
	missing, _ := mem2.Get("p", "m1")
	if missing.Status != StatusLost {
		t.Fatalf("missing %+v", missing)
	}
}

func TestTrackerCancelBeforeAndAfterInsert(t *testing.T) {
	mem := NewMemory()
	tr := New(context.Background(), mem, func(context.Context, string, string, string, string, []byte) (int, []byte, error) {
		return http.StatusOK, []byte(`{"tasks":[],"missing":[]}`), nil
	}, Options{Interval: time.Hour})
	defer tr.Close()

	tr.MarkCancelled("p", "early")
	tr.Register(Task{TaskID: "early", ProviderID: "p", LogicalModel: "m", CreatedAt: time.Now()})
	early := waitTask(t, mem, "p", "early")
	if early.Status != StatusCancelled {
		t.Fatalf("early %+v", early.Status)
	}

	created := time.Now()
	_ = mem.InsertIgnore(context.Background(), []Task{
		{TaskID: "late", ProviderID: "p", LogicalModel: "m", Status: StatusQueueing, CreatedAt: created, NextPollAt: created},
	})
	tr.MarkCancelled("p", "late")
	late, _ := mem.Get("p", "late")
	if late.Status != StatusCancelled || late.E2EMs == nil {
		t.Fatalf("late %+v", late)
	}
}

func TestSummaryDurations(t *testing.T) {
	mem := NewMemory()
	now := time.Now()
	q, run, e2e := int64(1000), int64(2000), int64(3000)
	q2, run2, e2e2 := int64(3000), int64(4000), int64(7000)
	cold := true
	warm := false
	_ = mem.InsertIgnore(context.Background(), []Task{
		{TaskID: "a", ProviderID: "p", LogicalModel: "m", Mode: "t2v", Status: StatusSuccess, CreatedAt: now, QueueWaitMs: &q, RunMs: &run, E2EMs: &e2e, ColdStart: &cold},
		{TaskID: "b", ProviderID: "p", LogicalModel: "m", Mode: "r2va", Status: StatusSuccess, CreatedAt: now, QueueWaitMs: &q2, RunMs: &run2, E2EMs: &e2e2, ColdStart: &warm},
		{TaskID: "c", ProviderID: "p", LogicalModel: "m", Mode: "t2v", Status: StatusQueueing, CreatedAt: now.Add(-2 * time.Minute), UpstreamEnqueuedAt: &now},
	})
	sum, err := mem.Summary(context.Background(), ListFilter{}, "mode")
	if err != nil {
		t.Fatal(err)
	}
	if sum.OpenCount != 1 || sum.Counts[StatusSuccess] != 2 {
		t.Fatalf("counts %+v open=%d", sum.Counts, sum.OpenCount)
	}
	if sum.QueueWait.N != 2 || sum.QueueWait.P50 == nil || *sum.QueueWait.P50 != 2000 {
		t.Fatalf("queue %+v", sum.QueueWait)
	}
	if sum.ColdStartRate == nil || *sum.ColdStartRate != 0.5 {
		t.Fatalf("cold %v", sum.ColdStartRate)
	}
	if len(sum.Groups) != 2 {
		t.Fatalf("groups %+v", sum.Groups)
	}
}

func waitTask(t *testing.T, mem *Memory, provider, id string) Task {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if task, ok := mem.Get(provider, id); ok {
			return task
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("task %s not inserted", id)
	return Task{}
}

func int64Ptr(n int64) *int64 { return &n }

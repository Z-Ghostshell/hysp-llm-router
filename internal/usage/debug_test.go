package usage

import (
	"testing"
	"time"
)

func TestCapDebugBody_NoTruncation(t *testing.T) {
	body := []byte("hello")
	got, trunc := capDebugBody(body, DefaultDebugMaxBodyBytes)
	if trunc {
		t.Fatal("unexpected truncation")
	}
	if string(got) != "hello" {
		t.Fatalf("got %q", got)
	}
}

func TestCapDebugBody_Truncates(t *testing.T) {
	body := []byte("abcdef")
	got, trunc := capDebugBody(body, 3)
	if !trunc {
		t.Fatal("expected truncation")
	}
	if string(got) != "abc" {
		t.Fatalf("got %q", got)
	}
}

func TestBuildDebugRecord_CopiesMetadata(t *testing.T) {
	base := UsageRecord{
		RequestID:     "req-1",
		Endpoint:      EndpointChat,
		ProviderID:    "p1",
		ProviderKind:  "openai",
		LogicalModel:  "gpt-4",
		UpstreamModel: "gpt-4-up",
		AccountID:     "acct",
		APIKeyID:      7,
		Stream:        true,
		StatusCode:    502,
		Success:       false,
	}
	rec := BuildDebugRecord(base, []byte(`{"model":"gpt-4"}`), []byte(`upstream error`), 1024, "")
	if rec.RequestID != "req-1" || rec.StatusCode != 502 {
		t.Fatalf("metadata mismatch: %+v", rec)
	}
	if string(rec.RequestBody) != `{"model":"gpt-4"}` {
		t.Fatalf("request=%q", rec.RequestBody)
	}
	if string(rec.ResponseBody) != "upstream error" {
		t.Fatalf("response=%q", rec.ResponseBody)
	}
}

func TestDebugRecorder_SubmitDropsWhenFull(t *testing.T) {
	rec := &DebugRecorder{ch: make(chan *DebugRecord, 1)}
	rec.Submit(&DebugRecord{RequestBody: []byte("a")})
	done := make(chan struct{})
	go func() {
		rec.Submit(&DebugRecord{RequestBody: []byte("b")})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Submit blocked on full channel")
	}
}

func TestDebugRecorder_SubmitDropsWhenByteBudgetExceeded(t *testing.T) {
	rec := &DebugRecorder{
		ch:           make(chan *DebugRecord, debugChanCap),
		maxBodyBytes: DefaultDebugMaxBodyBytes,
	}
	huge := make([]byte, debugMaxQueuedBytes+1)
	rec.Submit(&DebugRecord{RequestBody: huge})
	select {
	case <-rec.ch:
		t.Fatal("expected drop when byte budget exceeded")
	default:
	}
}

func TestDebugRecord_queuedByteSize(t *testing.T) {
	rec := &DebugRecord{
		RequestBody:  []byte("12345"),
		ResponseBody: []byte("ab"),
	}
	if got := rec.queuedByteSize(); got != 7 {
		t.Fatalf("queuedByteSize=%d want 7", got)
	}
}

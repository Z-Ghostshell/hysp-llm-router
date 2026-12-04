package usage

import (
	"io"
	"strings"
	"testing"
	"time"
)

type nopCloser struct{ io.Reader }

func (nopCloser) Close() error { return nil }

func TestWrapTap_SubmitsOnClose(t *testing.T) {
	ch := make(chan *UsageRecord, 1)
	rec := &Recorder{ch: ch, rawBodyMode: RawBodyOnFailure}
	body := `{"usage":{"prompt_tokens":1,"completion_tokens":2}}`
	inner := nopCloser{strings.NewReader(body)}
	start := time.Now()
	out := WrapTap(inner, rec, UsageRecord{Endpoint: EndpointChat}, start, nil, false, nil)
	_, _ = io.Copy(io.Discard, out)
	_ = out.Close()

	select {
	case got := <-ch:
		if got.UsageJSON == nil {
			t.Fatal("expected usage_json")
		}
		if got.InputTokens == nil || *got.InputTokens != 1 {
			t.Fatalf("input=%v", got.InputTokens)
		}
		if len(got.RawResponseBody) != 0 {
			t.Fatal("on_failure should not store raw on success")
		}
	default:
		t.Fatal("expected record submitted")
	}
}

func TestWrapTap_OnFailureStoresRaw(t *testing.T) {
	ch := make(chan *UsageRecord, 1)
	rec := &Recorder{ch: ch, rawBodyMode: RawBodyOnFailure}
	inner := nopCloser{strings.NewReader(`{"no":"usage"}`)}
	start := time.Now()
	out := WrapTap(inner, rec, UsageRecord{Endpoint: EndpointChat}, start, nil, false, nil)
	_, _ = io.Copy(io.Discard, out)
	_ = out.Close()

	got := <-ch
	if got.UsageJSON != nil {
		t.Fatal("expected nil usage_json")
	}
	if string(got.RawResponseBody) != `{"no":"usage"}` {
		t.Fatalf("raw=%q", got.RawResponseBody)
	}
}

type mockTiming struct {
	ttfb      int64
	firstByte time.Time
}

func (m *mockTiming) TTFBMs() int64          { return m.ttfb }
func (m *mockTiming) FirstByteAt() time.Time { return m.firstByte }

func TestWrapTap_UsesTimingForLatency(t *testing.T) {
	ch := make(chan *UsageRecord, 1)
	rec := &Recorder{ch: ch, rawBodyMode: RawBodyOnFailure}
	body := `{"usage":{"prompt_tokens":1,"completion_tokens":2}}`
	inner := nopCloser{strings.NewReader(body)}
	start := time.Now()
	fb := time.Now().Add(-80 * time.Millisecond)
	timing := &mockTiming{ttfb: 320, firstByte: fb}
	out := WrapTap(inner, rec, UsageRecord{Endpoint: EndpointChat}, start, timing, false, nil)
	_, _ = io.Copy(io.Discard, out)
	_ = out.Close()

	got := <-ch
	if got.TTFBMs != 320 {
		t.Fatalf("ttfb=%d want 320", got.TTFBMs)
	}
	if got.DecodeMs <= 0 {
		t.Fatalf("decode=%d want >0", got.DecodeMs)
	}
}

func TestRecorder_SubmitDropsWhenFull(t *testing.T) {
	rec := &Recorder{ch: make(chan *UsageRecord, 1)}
	rec.Submit(&UsageRecord{}) // fill buffer
	done := make(chan struct{})
	go func() {
		rec.Submit(&UsageRecord{}) // should drop, not block
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Submit blocked on full channel")
	}
}

func TestWrapTap_SubmitsDebugOnNon2xx(t *testing.T) {
	usageCh := make(chan *UsageRecord, 1)
	usageRec := &Recorder{ch: usageCh, rawBodyMode: RawBodyNever}
	debugCh := make(chan *DebugRecord, 1)
	debugRec := &DebugRecorder{ch: debugCh, maxBodyBytes: DefaultDebugMaxBodyBytes}

	inner := nopCloser{strings.NewReader(`{"error":"bad gateway"}`)}
	start := time.Now()
	sink := &DebugSink{
		Recorder:     debugRec,
		RequestBody:  []byte(`{"model":"gpt-4"}`),
		MaxBodyBytes: DefaultDebugMaxBodyBytes,
	}
	out := WrapTap(inner, usageRec, UsageRecord{
		Endpoint:   EndpointChat,
		StatusCode: 502,
		Success:    false,
	}, start, nil, false, sink)
	_, _ = io.Copy(io.Discard, out)
	_ = out.Close()

	gotUsage := <-usageCh
	if gotUsage.Success {
		t.Fatal("expected failed usage record")
	}
	gotDebug := <-debugCh
	if string(gotDebug.RequestBody) != `{"model":"gpt-4"}` {
		t.Fatalf("debug request=%q", gotDebug.RequestBody)
	}
	if string(gotDebug.ResponseBody) != `{"error":"bad gateway"}` {
		t.Fatalf("debug response=%q", gotDebug.ResponseBody)
	}
}

func TestWrapTap_DoesNotSubmitDebugOn2xx(t *testing.T) {
	usageCh := make(chan *UsageRecord, 1)
	usageRec := &Recorder{ch: usageCh, rawBodyMode: RawBodyOnFailure}
	debugCh := make(chan *DebugRecord, 1)
	debugRec := &DebugRecorder{ch: debugCh, maxBodyBytes: DefaultDebugMaxBodyBytes}

	body := `{"usage":{"prompt_tokens":1,"completion_tokens":2}}`
	inner := nopCloser{strings.NewReader(body)}
	start := time.Now()
	sink := &DebugSink{
		Recorder:     debugRec,
		RequestBody:  []byte(`{"model":"gpt-4"}`),
		MaxBodyBytes: DefaultDebugMaxBodyBytes,
	}
	out := WrapTap(inner, usageRec, UsageRecord{
		Endpoint:   EndpointChat,
		StatusCode: 200,
		Success:    true,
	}, start, nil, false, sink)
	_, _ = io.Copy(io.Discard, out)
	_ = out.Close()

	<-usageCh
	select {
	case <-debugCh:
		t.Fatal("did not expect debug record on success")
	default:
	}
}

type tokenObs struct {
	input, output int
	reported      bool
	calls         int
}

func (o *tokenObs) TTFBMs() int64          { return 0 }
func (o *tokenObs) FirstByteAt() time.Time { return time.Time{} }
func (o *tokenObs) ObserveTokens(input, output int, reported bool) {
	o.input, o.output, o.reported = input, output, reported
	o.calls++
}

func TestWrapTap_NotifiesTokenObserver(t *testing.T) {
	ch := make(chan *UsageRecord, 1)
	rec := &Recorder{ch: ch, rawBodyMode: RawBodyOnFailure}
	body := `{"usage":{"prompt_tokens":3,"completion_tokens":5}}`
	obs := &tokenObs{}
	out := WrapTap(nopCloser{strings.NewReader(body)}, rec, UsageRecord{Endpoint: EndpointChat}, time.Now(), obs, false, nil)
	_, _ = io.Copy(io.Discard, out)
	_ = out.Close()
	<-ch
	if obs.calls != 1 || obs.input != 3 || obs.output != 5 || !obs.reported {
		t.Fatalf("observer=%+v", obs)
	}
}

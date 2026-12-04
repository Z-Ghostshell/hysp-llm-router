package router

import (
	"context"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"
)

type delayedReader struct {
	delay time.Duration
	data  []byte
}

func (d *delayedReader) Read(p []byte) (int, error) {
	if d.delay > 0 {
		time.Sleep(d.delay)
		d.delay = 0
	}
	if len(d.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, d.data)
	d.data = d.data[n:]
	return n, nil
}

func (d *delayedReader) Close() error { return nil }

func TestFirstByteReader_recordsTTFB(t *testing.T) {
	rl := &RouteLog{}
	dispatch := time.Now().Add(-50 * time.Millisecond)
	body := &firstByteReader{
		inner:    io.NopCloser(&delayedReader{delay: 20 * time.Millisecond, data: []byte("x")}),
		dispatch: dispatch,
		rl:       rl,
	}
	buf := make([]byte, 1)
	if _, err := body.Read(buf); err != nil {
		t.Fatal(err)
	}
	if rl.TTFBMs() <= 0 {
		t.Fatalf("expected positive ttfb, got %d", rl.TTFBMs())
	}
	if rl.FirstByteAt().IsZero() {
		t.Fatal("expected FirstByteAt set")
	}
}

func TestRecordFirstByte_onlyOnce(t *testing.T) {
	rl := &RouteLog{}
	dispatch := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rl.recordFirstByte(dispatch)
		}()
	}
	wg.Wait()
	first := rl.TTFBMs()
	time.Sleep(5 * time.Millisecond)
	rl.recordFirstByte(dispatch)
	if rl.TTFBMs() != first {
		t.Fatalf("recordFirstByte should only set once: first=%d second=%d", first, rl.TTFBMs())
	}
}

func TestWrapStreamingBodyAfterOK_recordsFirstByteViaReader(t *testing.T) {
	ctx := WithRouteLog(context.Background(), &RouteLog{})
	dispatch := time.Now().Add(-10 * time.Millisecond)
	resp := &http.Response{
		StatusCode: 200,
		Body:       io.NopCloser(&delayedReader{delay: 15 * time.Millisecond, data: []byte("hello")}),
	}
	wrapFirstByteBody(resp, ctx, dispatch)
	out, err := WrapStreamingBodyAfterOK(resp, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = out.Body.Close() }()
	rl := RouteLogFrom(ctx)
	if rl.TTFBMs() <= 0 {
		t.Fatalf("expected ttfb after WrapStreamingBodyAfterOK pre-read, got %d", rl.TTFBMs())
	}
	rest, err := io.ReadAll(out.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(rest) != "hello" {
		t.Fatalf("body=%q", rest)
	}
}

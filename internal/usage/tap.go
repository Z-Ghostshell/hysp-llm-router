package usage

import (
	"bytes"
	"io"
	"sync"
	"time"
)

const maxCaptureBytes = 32 << 20

// Timing supplies upstream first-byte timing from the router (see router.RouteLog).
type Timing interface {
	TTFBMs() int64
	FirstByteAt() time.Time
}

// TokenObserver is an optional Timing extension. When implemented, WrapTap
// reports parsed token usage after the response body is consumed.
type TokenObserver interface {
	ObserveTokens(input, output int, reported bool)
}

type usageTapReader struct {
	inner       io.ReadCloser
	recorder    *Recorder
	base        UsageRecord
	start       time.Time
	timing      Timing
	stream      bool
	rawBodyMode RawBodyMode
	debug       *DebugSink

	mu          sync.Mutex
	buf         bytes.Buffer
	truncated   bool
	firstByteAt time.Time
	closed      bool
}

// WrapTap wraps inner for usage capture. When recorder is nil, returns inner unchanged.
func WrapTap(inner io.ReadCloser, recorder *Recorder, base UsageRecord, start time.Time, timing Timing, stream bool, debug *DebugSink) io.ReadCloser {
	if inner == nil || recorder == nil {
		return inner
	}
	return &usageTapReader{
		inner:       inner,
		recorder:    recorder,
		base:        base,
		start:       start,
		timing:      timing,
		stream:      stream,
		rawBodyMode: recorder.rawBodyMode,
		debug:       debug,
	}
}

func (t *usageTapReader) shouldBufferUsage() bool {
	return t.rawBodyMode.ShouldBuffer()
}

func (t *usageTapReader) shouldBufferDebug() bool {
	return t.debug != nil && t.debug.Recorder != nil && !t.base.Success
}

func (t *usageTapReader) debugMaxBytes() int64 {
	if t.debug == nil {
		return DefaultDebugMaxBodyBytes
	}
	if t.debug.MaxBodyBytes > 0 {
		return t.debug.MaxBodyBytes
	}
	return t.debug.Recorder.MaxBodyBytes()
}

func (t *usageTapReader) appendBuffer(p []byte, n int) {
	if n <= 0 || t.truncated {
		return
	}
	usageCap := maxCaptureBytes
	if t.shouldBufferDebug() {
		if dbg := int(t.debugMaxBytes()); dbg > usageCap {
			usageCap = dbg
		}
	}
	remain := usageCap - t.buf.Len()
	if remain <= 0 {
		t.truncated = true
		return
	}
	if n > remain {
		_, _ = t.buf.Write(p[:remain])
		t.truncated = true
		return
	}
	_, _ = t.buf.Write(p[:n])
}

func (t *usageTapReader) Read(p []byte) (int, error) {
	n, err := t.inner.Read(p)
	if n > 0 {
		t.mu.Lock()
		if t.firstByteAt.IsZero() {
			t.firstByteAt = time.Now()
		}
		if t.shouldBufferUsage() || t.shouldBufferDebug() {
			t.appendBuffer(p, n)
		}
		t.mu.Unlock()
	}
	return n, err
}

func (t *usageTapReader) Close() error {
	err := t.inner.Close()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return err
	}
	t.closed = true

	rec := t.base
	rec.CreatedAt = time.Now()
	rec.ParserVersion = ParserVersion
	rec.Modality = ModalityForEndpoint(rec.Endpoint)
	rec.UnitKind = UnitKindTokens

	firstByte := t.firstByteAt
	if t.timing != nil {
		rec.TTFBMs = t.timing.TTFBMs()
		if fb := t.timing.FirstByteAt(); !fb.IsZero() {
			firstByte = fb
		}
	}
	if !firstByte.IsZero() {
		rec.DecodeMs = time.Since(firstByte).Milliseconds()
	}
	rec.TotalMs = time.Since(t.start).Milliseconds()

	body := t.buf.Bytes()
	var parsed ParseResult
	if len(body) > 0 && !t.truncated {
		parsed = ParseBody(rec.Endpoint, body, t.stream)
	}
	if parsed.Extracted {
		rec.UsageJSON = parsed.UsageJSON
		rec.InputTokens = parsed.InputTokens
		rec.OutputTokens = parsed.OutputTokens
		rec.CacheReadTokens = parsed.CacheReadTokens
		rec.CacheWriteTokens = parsed.CacheWriteTokens
		rec.ReasoningTokens = parsed.ReasoningTokens
		rec.TotalTokens = parsed.TotalTokens
	}
	if obs, ok := t.timing.(TokenObserver); ok {
		obs.ObserveTokens(derefInt(parsed.InputTokens), derefInt(parsed.OutputTokens), parsed.Extracted)
	}
	if len(body) > 0 && t.rawBodyMode.ShouldStoreRaw(parsed.Extracted) {
		rec.RawResponseBody = append([]byte(nil), body...)
	}

	if !rec.Success && t.debug != nil && t.debug.Recorder != nil {
		var reqBody []byte
		if t.debug.RequestBody != nil {
			reqBody = t.debug.RequestBody
		}
		SubmitDebugFailure(t.debug.Recorder, rec, reqBody, body, "")
	}

	t.recorder.Submit(&rec)
	return err
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

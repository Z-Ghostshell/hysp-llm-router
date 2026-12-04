package usage

import (
	"bytes"
	"io"
	"sync"
	"time"
)

const (
	imageUsageHeadBytes = 16 << 10
	imageUsageTailBytes = 64 << 10
)

// proxyTapReader records timing and optional response byte count without buffering body.
type proxyTapReader struct {
	inner    io.ReadCloser
	recorder *Recorder
	base     UsageRecord
	start    time.Time
	timing   Timing
	debug    *DebugSink

	mu           sync.Mutex
	bytesRead    int64
	buf          bytes.Buffer
	truncated    bool
	firstByteAt  time.Time
	closed       bool
	captureUsage bool
	headBuf      []byte
	tailBuf      []byte
}

// WrapProxyTap wraps inner for multimodal usage capture without body buffering.
func WrapProxyTap(inner io.ReadCloser, recorder *Recorder, base UsageRecord, start time.Time, timing Timing, debug *DebugSink) io.ReadCloser {
	if inner == nil || recorder == nil {
		return inner
	}
	if base.Modality == "" {
		base.Modality = ModalityForEndpoint(base.Endpoint)
	}
	if base.UnitKind == "" {
		base.UnitKind = UnitKindForEndpoint(base.Endpoint)
	}
	tap := &proxyTapReader{
		inner:        inner,
		recorder:     recorder,
		base:         base,
		start:        start,
		timing:       timing,
		debug:        debug,
		captureUsage: base.Success && capturesImageUsage(base.Endpoint),
	}
	if tap.captureUsage {
		tap.headBuf = make([]byte, 0, imageUsageHeadBytes)
		tap.tailBuf = make([]byte, 0, imageUsageTailBytes)
	}
	return tap
}

func capturesImageUsage(ep Endpoint) bool {
	return ep == EndpointImages || ep == EndpointImagesEdits
}

func (t *proxyTapReader) shouldBufferDebug() bool {
	return t.debug != nil && t.debug.Recorder != nil && !t.base.Success
}

func (t *proxyTapReader) debugMaxBytes() int64 {
	if t.debug == nil {
		return DefaultDebugMaxBodyBytes
	}
	if t.debug.MaxBodyBytes > 0 {
		return t.debug.MaxBodyBytes
	}
	return t.debug.Recorder.MaxBodyBytes()
}

func (t *proxyTapReader) appendDebugBuffer(p []byte, n int) {
	if n <= 0 || t.truncated {
		return
	}
	maxBytes := int(t.debugMaxBytes())
	remain := maxBytes - t.buf.Len()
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

// appendImageUsage keeps the first 16KiB and the last 64KiB so usage can be
// parsed without buffering a multi-megabyte base64 image body.
func (t *proxyTapReader) appendImageUsage(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	if len(t.headBuf) < imageUsageHeadBytes {
		need := imageUsageHeadBytes - len(t.headBuf)
		if need > len(chunk) {
			need = len(chunk)
		}
		t.headBuf = append(t.headBuf, chunk[:need]...)
	}
	if len(chunk) >= imageUsageTailBytes {
		t.tailBuf = append(t.tailBuf[:0], chunk[len(chunk)-imageUsageTailBytes:]...)
		return
	}
	overflow := len(t.tailBuf) + len(chunk) - imageUsageTailBytes
	if overflow > 0 {
		copy(t.tailBuf, t.tailBuf[overflow:])
		t.tailBuf = t.tailBuf[:len(t.tailBuf)-overflow]
	}
	t.tailBuf = append(t.tailBuf, chunk...)
}

func applyImageUsage(rec *UsageRecord, head, tail []byte) {
	parsed := ParseImageUsage(head, tail)
	if !parsed.Extracted {
		return
	}
	rec.InputTokens = parsed.InputTokens
	rec.OutputTokens = parsed.OutputTokens
	rec.CacheReadTokens = parsed.CacheReadTokens
	rec.TotalTokens = parsed.TotalTokens
	rec.ImageInputTokens = parsed.ImageInputTokens
	rec.ImageCachedTokens = parsed.ImageCachedTokens
	rec.ImageOutputTokens = parsed.ImageOutputTokens
	rec.UsageJSON = parsed.UsageJSON
}

func (t *proxyTapReader) Read(p []byte) (int, error) {
	n, err := t.inner.Read(p)
	if n > 0 {
		t.mu.Lock()
		if t.firstByteAt.IsZero() {
			t.firstByteAt = time.Now()
		}
		t.bytesRead += int64(n)
		if t.shouldBufferDebug() {
			t.appendDebugBuffer(p, n)
		}
		if t.captureUsage {
			t.appendImageUsage(p[:n])
		}
		t.mu.Unlock()
	}
	return n, err
}

func (t *proxyTapReader) Close() error {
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

	if rec.UnitSecondary == nil && t.bytesRead > 0 {
		br := t.bytesRead
		rec.UnitSecondary = &br
	}
	if t.captureUsage {
		applyImageUsage(&rec, t.headBuf, t.tailBuf)
	}

	if !rec.Success && t.debug != nil && t.debug.Recorder != nil {
		var reqBody []byte
		if t.debug.RequestBody != nil {
			reqBody = t.debug.RequestBody
		}
		SubmitDebugFailure(t.debug.Recorder, rec, reqBody, t.buf.Bytes(), "")
	}

	t.recorder.Submit(&rec)
	return err
}

// SubmitRecord builds defaults and enqueues a usage record (for non-streaming handlers).
func SubmitRecord(recorder *Recorder, rec UsageRecord) {
	if recorder == nil {
		return
	}
	if rec.Modality == "" {
		rec.Modality = ModalityForEndpoint(rec.Endpoint)
	}
	if rec.UnitKind == "" {
		rec.UnitKind = UnitKindForEndpoint(rec.Endpoint)
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now()
	}
	if rec.ParserVersion == 0 {
		rec.ParserVersion = ParserVersion
	}
	recorder.Submit(&rec)
}

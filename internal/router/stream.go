package router

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

type firstByteReader struct {
	inner    io.ReadCloser
	dispatch time.Time
	rl       *RouteLog
}

func (f *firstByteReader) Read(p []byte) (int, error) {
	n, err := f.inner.Read(p)
	if n > 0 && f.rl != nil {
		f.rl.recordFirstByte(f.dispatch)
	}
	return n, err
}

func (f *firstByteReader) Close() error { return f.inner.Close() }

// wrapFirstByteBody records dispatch-to-first-byte timing on the first upstream body read.
func wrapFirstByteBody(resp *http.Response, ctx context.Context, dispatch time.Time) {
	if resp == nil || resp.Body == nil {
		return
	}
	resp.Body = &firstByteReader{
		inner:    resp.Body,
		dispatch: dispatch,
		rl:       RouteLogFrom(ctx),
	}
}

// ErrFirstByteTimeout is returned when the upstream does not send the first byte within the limit.
var ErrFirstByteTimeout = errors.New("first byte timeout waiting for stream")

// WrapStreamingBodyAfterOK applies first-byte timeout for successful streaming responses.
// If timeout is zero, returns resp unchanged.
func WrapStreamingBodyAfterOK(resp *http.Response, firstByteTimeout time.Duration) (*http.Response, error) {
	if resp == nil || firstByteTimeout <= 0 || resp.Body == nil {
		return resp, nil
	}
	if resp.StatusCode >= 400 {
		return resp, nil
	}
	buf := make([]byte, 1)
	type result struct {
		n   int
		err error
	}
	ch := make(chan result, 1)
	go func() {
		n, err := io.ReadFull(resp.Body, buf)
		ch <- result{n: n, err: err}
	}()
	timer := time.NewTimer(firstByteTimeout)
	defer timer.Stop()
	select {
	case <-timer.C:
		_ = resp.Body.Close()
		return nil, ErrFirstByteTimeout
	case res := <-ch:
		if res.err != nil {
			_ = resp.Body.Close()
			return nil, res.err
		}
		if res.n != 1 {
			_ = resp.Body.Close()
			return nil, io.ErrUnexpectedEOF
		}
		rest := resp.Body
		resp.Body = io.NopCloser(io.MultiReader(bytes.NewReader(buf[:1]), rest))
		return resp, nil
	}
}

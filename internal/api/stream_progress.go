package api

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	streamStallThreshold = 5 * time.Second
	streamProgressTick   = 5 * time.Second
)

// maybeWrapStreamProgress wraps r for SSE streams: logs stream.progress every 5s (bytes, avg rate,
// stalled flag, idle time since last byte). reqID is optional correlation with http.request_* logs.
func maybeWrapStreamProgress(r io.ReadCloser, log *slog.Logger, path, model string, resp *http.Response, reqID string) io.ReadCloser {
	if r == nil || resp == nil || !isStreamingContentType(resp) {
		return r
	}
	if log == nil {
		log = slog.Default()
	}
	return newStreamProgressReader(r, log, path, model, newStreamID(), reqID)
}

// newStreamID returns a short random id for correlating stream logs (16 hex chars).
func newStreamID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b[:])
}

func isStreamingContentType(resp *http.Response) bool {
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	return strings.Contains(ct, "text/event-stream") ||
		strings.Contains(ct, "event-stream") ||
		strings.Contains(ct, "application/x-ndjson")
}

type streamProgressReader struct {
	inner    io.ReadCloser
	log      *slog.Logger
	streamID string
	reqID    string
	path     string
	model    string
	start    time.Time

	done      chan struct{}
	closeOnce sync.Once

	n                atomic.Uint64
	lastByteUnixNano atomic.Int64 // 0 = no payload byte read yet
}

func newStreamProgressReader(inner io.ReadCloser, log *slog.Logger, path, model, streamID, reqID string) *streamProgressReader {
	p := &streamProgressReader{
		inner:    inner,
		log:      log,
		streamID: streamID,
		reqID:    reqID,
		path:     path,
		model:    model,
		start:    time.Now(),
		done:     make(chan struct{}),
	}
	openArgs := []any{
		"stream_id", streamID,
		"path", path,
		"model", model,
	}
	if reqID != "" {
		openArgs = append(openArgs, "req_id", reqID)
	}
	log.Info("stream.open", openArgs...)
	go p.run()
	return p
}

func (p *streamProgressReader) Read(b []byte) (int, error) {
	n, err := p.inner.Read(b)
	if n > 0 {
		p.n.Add(uint64(n))
		p.lastByteUnixNano.Store(time.Now().UnixNano())
	}
	return n, err
}

func (p *streamProgressReader) Close() error {
	err := p.inner.Close()
	p.closeOnce.Do(func() {
		close(p.done)
		closeArgs := []any{
			"stream_id", p.streamID,
			"path", p.path,
			"model", p.model,
			"bytes_total", p.n.Load(),
			"duration_ms", time.Since(p.start).Milliseconds(),
		}
		if p.reqID != "" {
			closeArgs = append(closeArgs, "req_id", p.reqID)
		}
		p.log.Info("stream.close", closeArgs...)
	})
	return err
}

func (p *streamProgressReader) run() {
	t := time.NewTicker(streamProgressTick)
	defer t.Stop()
	for {
		select {
		case <-p.done:
			return
		case <-t.C:
			n := p.n.Load()
			elapsed := time.Since(p.start).Seconds()
			var bps float64
			if elapsed > 0 {
				bps = float64(n) / elapsed
			}
			ln := p.lastByteUnixNano.Load()
			var idleSecs float64
			if ln == 0 {
				idleSecs = time.Since(p.start).Seconds()
			} else {
				idleSecs = time.Since(time.Unix(0, ln)).Seconds()
			}
			stalled := p.stalled()
			progArgs := []any{
				"stream_id", p.streamID,
				"path", p.path,
				"model", p.model,
				"bytes_total", n,
				"bytes_per_sec_avg", bytesPerSecInt(bps),
				"bytes_per_sec_avg_human", formatBytesPerSec(bps),
				"stalled", stalled,
				"idle_secs", round1(idleSecs),
			}
			if p.reqID != "" {
				progArgs = append(progArgs, "req_id", p.reqID)
			}
			p.log.Info("stream.progress", progArgs...)
		}
	}
}

func (p *streamProgressReader) stalled() bool {
	ln := p.lastByteUnixNano.Load()
	if ln == 0 {
		return time.Since(p.start) >= streamStallThreshold
	}
	return time.Since(time.Unix(0, ln)) >= streamStallThreshold
}

// bytesPerSecInt rounds average bytes/s to the nearest whole byte per second for logs.
func bytesPerSecInt(bps float64) int64 {
	if bps < 0 || math.IsNaN(bps) || math.IsInf(bps, 0) {
		return 0
	}
	return int64(math.Round(bps))
}

// formatBytesPerSec renders average throughput with binary units (B/s, KiB/s, MiB/s, GiB/s), 2 decimal places.
func formatBytesPerSec(bps float64) string {
	if bps < 0 || math.IsNaN(bps) || math.IsInf(bps, 0) {
		return "0.00 B/s"
	}
	const (
		KiB = 1024
		MiB = 1024 * KiB
		GiB = 1024 * MiB
	)
	switch {
	case bps >= GiB:
		return fmt.Sprintf("%.2f GiB/s", bps/GiB)
	case bps >= MiB:
		return fmt.Sprintf("%.2f MiB/s", bps/MiB)
	case bps >= KiB:
		return fmt.Sprintf("%.2f KiB/s", bps/KiB)
	default:
		return fmt.Sprintf("%.2f B/s", bps)
	}
}

func round1(x float64) float64 {
	return float64(int(x*10+0.5)) / 10
}

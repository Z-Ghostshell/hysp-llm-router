package peersync

import (
	"sync"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// peerState tracks one peer's exchange health. Both directions of the exchange
// count as contact: an instance that can only be dialled is not stale just
// because it never dials.
type peerState struct {
	cfg config.Peer
	key string

	mu          sync.Mutex
	lastOK      time.Time
	lastAttempt time.Time
	lastErr     string
	consecutive int
	// everOK separates "not reachable yet" from "was reachable, now silent".
	everOK   bool
	sent     int64
	received int64
	failed   int64
	applied  int64
	unknown  int64
}

// dropUnknown records deltas this instance had no gate for. It is kept per peer
// because the fix is per peer: one config disagreeing about a quota key.
func (p *peerState) dropUnknown(n int64) {
	if n <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.unknown += n
}

func (p *peerState) succeed(now time.Time, applied int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastOK = now
	p.lastAttempt = now
	p.lastErr = ""
	p.consecutive = 0
	p.everOK = true
	p.sent++
	p.applied += applied
}

func (p *peerState) receive(now time.Time, applied int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastOK = now
	p.lastErr = ""
	p.consecutive = 0
	p.everOK = true
	p.received++
	p.applied += applied
}

func (p *peerState) fail(now time.Time, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastAttempt = now
	p.consecutive++
	p.failed++
	if err != nil {
		p.lastErr = err.Error()
	}
}

func (p *peerState) failures() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.consecutive
}

// staleAt reports whether contact has lapsed. The clock starts at process start
// rather than at zero, so a fresh instance is not clamped before its first tick
// has had a chance to land.
func (p *peerState) staleAt(now time.Time, after time.Duration) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return now.Sub(p.lastOK) > after
}

func (p *peerState) status(now time.Time, after time.Duration) PeerStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := PeerStatus{
		ID:              p.cfg.ID,
		BaseURL:         p.cfg.BaseURL,
		Enabled:         p.cfg.Enabled,
		Stale:           now.Sub(p.lastOK) > after,
		Reachable:       p.everOK,
		SilentSeconds:   now.Sub(p.lastOK).Seconds(),
		LastError:       p.lastErr,
		ConsecutiveFail: p.consecutive,
		SentTotal:       p.sent,
		ReceivedTotal:   p.received,
		FailedTotal:     p.failed,
		QuotasApplied:   p.applied,
		UnknownQuotas:   p.unknown,
	}
	if st.SilentSeconds < 0 {
		st.SilentSeconds = 0
	}
	if p.everOK {
		ok := p.lastOK
		st.LastSuccessAt = &ok
	}
	if !p.lastAttempt.IsZero() {
		at := p.lastAttempt
		st.LastAttemptAt = &at
	}
	return st
}

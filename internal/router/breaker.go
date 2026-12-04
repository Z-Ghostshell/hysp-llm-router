package router

import (
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	breakerTripsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "hysp_llm_router_breaker_trips_total",
			Help: "Total 429 responses that tripped the per-account circuit breaker.",
		},
		[]string{"model", "provider"},
	)
	breakerOpen = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "hysp_llm_router_breaker_open",
			Help: "1 while the per-account circuit breaker is open (skipping upstream), 0 when closed.",
		},
		[]string{"model", "provider"},
	)
)

// Breaker is a minimal open/closed guard for 429 rate-limit recovery: after a 429, skip this
// account for cooldown (optionally extended by upstream Retry-After) without sending traffic.
type Breaker struct {
	cooldown   time.Duration
	labelModel string
	labelProv  string

	openUntil atomic.Int64 // unix nanoseconds; 0 = not tripped / expired (IsOpen uses time comparison)
	trips     atomic.Int64 // cumulative trips, readable for quota sampling
}

// NewBreaker creates a Breaker. cooldown is the base duration; use EffectiveBreakerCooldown to resolve from config.
func NewBreaker(cooldown time.Duration, modelID, providerID string) *Breaker {
	if cooldown <= 0 {
		cooldown = 30 * time.Second
	}
	return &Breaker{
		cooldown:   cooldown,
		labelModel: modelID,
		labelProv:  providerID,
	}
}

// IsOpen returns true if this account should be skipped (cooldown in progress).
func (b *Breaker) IsOpen() bool {
	u := b.openUntil.Load()
	if u <= 0 {
		return false
	}
	return time.Now().UnixNano() < u
}

// Trip opens the breaker until now+max(cooldown, retryAfter), extending an existing open window if later.
func (b *Breaker) Trip(retryAfter time.Duration) {
	d := b.cooldown
	if retryAfter > d {
		d = retryAfter
	}
	deadline := time.Now().Add(d)
	unixNano := deadline.UnixNano()
	for {
		cur := b.openUntil.Load()
		next := unixNano
		if cur > next {
			next = cur
		}
		if cur == next {
			b.markTripped()
			return
		}
		if b.openUntil.CompareAndSwap(cur, next) {
			b.markTripped()
			return
		}
	}
}

func (b *Breaker) markTripped() {
	b.trips.Add(1)
	breakerTripsTotal.WithLabelValues(b.labelModel, b.labelProv).Inc()
	breakerOpen.WithLabelValues(b.labelModel, b.labelProv).Set(1)
	b.scheduleGaugeClear()
}

// Trips returns the cumulative number of times this breaker has tripped.
func (b *Breaker) Trips() int64 {
	if b == nil {
		return 0
	}
	return b.trips.Load()
}

// Reset clears the breaker immediately (for tests).
func (b *Breaker) Reset() {
	b.openUntil.Store(0)
	breakerOpen.WithLabelValues(b.labelModel, b.labelProv).Set(0)
}

func (b *Breaker) scheduleGaugeClear() {
	u := b.openUntil.Load()
	if u <= 0 {
		breakerOpen.WithLabelValues(b.labelModel, b.labelProv).Set(0)
		return
	}
	rem := time.Until(time.Unix(0, u))
	if rem <= 0 {
		if !b.IsOpen() {
			breakerOpen.WithLabelValues(b.labelModel, b.labelProv).Set(0)
		} else {
			b.scheduleGaugeClear()
		}
		return
	}
	time.AfterFunc(rem, func() {
		if b.IsOpen() {
			b.scheduleGaugeClear()
			return
		}
		breakerOpen.WithLabelValues(b.labelModel, b.labelProv).Set(0)
	})
}

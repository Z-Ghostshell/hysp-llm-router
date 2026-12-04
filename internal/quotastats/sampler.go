// Package quotastats samples the router's rate-limit windows and keeps the
// result available in memory and (optionally) in Postgres.
//
// Observability here is self-hosted on purpose: three router instances share
// the same upstream quotas but each runs its own small database, so the
// authoritative path is in-process sampling → own Postgres → admin API → UI.
// The Prometheus counters the gates already emit stay in place, but nothing
// depends on a scrape.
package quotastats

import (
	"context"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

// Source supplies live gate state. *router.Engine implements it.
type Source interface {
	GateSnapshots() []router.GateSnapshot
}

// PeerUsage is what one other instance has contributed to a window.
type PeerUsage struct {
	RPM int64 `json:"rpm"`
	TPM int64 `json:"tpm"`
}

// Member is one routing row attached to a quota.
type Member struct {
	Section  string `json:"section"`
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Kind     string `json:"kind,omitempty"`
}

// QuotaState is the live state of one quota key.
type QuotaState struct {
	QuotaKey string   `json:"quota_key"`
	Members  []Member `json:"members"`

	MaxRPM          int64 `json:"max_rpm"`
	EffectiveMaxRPM int64 `json:"effective_max_rpm"`
	RPMInWindow     int64 `json:"rpm_in_window"`

	MaxTPM          int64 `json:"max_tpm"`
	EffectiveMaxTPM int64 `json:"effective_max_tpm"`
	TPMInWindow     int64 `json:"tpm_in_window"`

	// The window split by who spent it. On a quota shared with other instances,
	// "nearly full but hardly any of it ours" is the common and confusing case,
	// so the two are reported apart as well as together.
	LocalRPMInWindow int64                `json:"local_rpm_in_window"`
	LocalTPMInWindow int64                `json:"local_tpm_in_window"`
	PeerRPMInWindow  int64                `json:"peer_rpm_in_window"`
	PeerTPMInWindow  int64                `json:"peer_tpm_in_window"`
	Peers            map[string]PeerUsage `json:"peers,omitempty"`

	MaxConcurrency int     `json:"max_concurrency"`
	QueueCapacity  int     `json:"queue_capacity"`
	Active         int     `json:"active"`
	Waiting        int     `json:"waiting"`
	QueueDepth     int     `json:"queue_depth"`
	ETASeconds     float64 `json:"eta_seconds"`

	BreakerOpen bool `json:"breaker_open"`

	RejectedTotal       int64 `json:"rejected_total"`
	RPMThrottledTotal   int64 `json:"rpm_throttled_total"`
	TPMThrottledTotal   int64 `json:"tpm_throttled_total"`
	QueueAbandonedTotal int64 `json:"queue_abandoned_total"`
	BreakerTripsTotal   int64 `json:"breaker_trips_total"`
}

// RPMUtilization is the fraction of the configured RPM limit in use; 0 when the
// quota does not limit request rate.
//
// It measures against the configured limit, not the effective one, so the number
// stays comparable over time: the effective limit moves with the cross-instance
// headroom and stale clamp, and dividing by it would make utilization jump for
// reasons that have nothing to do with traffic. Read them side by side to see
// when admission is tighter than the vendor allowance.
func (q QuotaState) RPMUtilization() float64 {
	if q.MaxRPM <= 0 {
		return 0
	}
	return float64(q.RPMInWindow) / float64(q.MaxRPM)
}

// TPMUtilization is the fraction of the configured TPM limit in use; 0 when the
// quota does not limit token rate.
func (q QuotaState) TPMUtilization() float64 {
	if q.MaxTPM <= 0 {
		return 0
	}
	return float64(q.TPMInWindow) / float64(q.MaxTPM)
}

// Utilization is the larger of the RPM and TPM utilizations — the one that will
// throttle first.
func (q QuotaState) Utilization() float64 {
	r, t := q.RPMUtilization(), q.TPMUtilization()
	if t > r {
		return t
	}
	return r
}

// Snapshot is one pass over every quota.
type Snapshot struct {
	At         time.Time    `json:"at"`
	InstanceID string       `json:"instance_id"`
	Interval   string       `json:"interval"`
	Persisted  bool         `json:"persisted"`
	Dropped    int64        `json:"samples_dropped_total"`
	Quotas     []QuotaState `json:"quotas"`
}

// Options configures a Sampler.
type Options struct {
	InstanceID string
	Interval   time.Duration
	SkipIdle   bool
}

// Sampler periodically reads gate state, keeps the latest pass in memory and
// hands non-idle rows to the Recorder.
type Sampler struct {
	src  Source
	rec  *Recorder
	opts Options

	mu     sync.RWMutex
	latest Snapshot

	// prev holds the previous pass's cumulative counters, used to decide whether
	// an otherwise-idle quota moved. Only touched by the Run goroutine.
	prev map[string]counterSet
}

type counterSet struct {
	rejected       int64
	rpmThrottled   int64
	tpmThrottled   int64
	queueAbandoned int64
	breakerTrips   int64
}

// NewSampler creates a Sampler. rec may be nil, in which case samples are kept
// in memory only.
func NewSampler(src Source, rec *Recorder, opts Options) *Sampler {
	if opts.Interval <= 0 {
		opts.Interval = 10 * time.Second
	}
	return &Sampler{
		src:  src,
		rec:  rec,
		opts: opts,
		prev: make(map[string]counterSet),
	}
}

// Run samples until ctx is cancelled. It takes one pass immediately so the
// admin API has data before the first tick.
func (s *Sampler) Run(ctx context.Context) {
	if s == nil || s.src == nil {
		return
	}
	slog.Info("quota sampling started",
		"interval", s.opts.Interval,
		"instance_id", s.opts.InstanceID,
		"persisted", s.rec != nil,
		"skip_idle", s.opts.SkipIdle,
	)
	ticker := time.NewTicker(s.opts.Interval)
	defer ticker.Stop()
	s.sample(time.Now())
	for {
		select {
		case now := <-ticker.C:
			s.sample(now)
		case <-ctx.Done():
			return
		}
	}
}

// Recorder returns the persistence handle, nil when history is not kept.
func (s *Sampler) Recorder() *Recorder {
	if s == nil {
		return nil
	}
	return s.rec
}

// Snapshot returns the most recent pass. It works with no database.
func (s *Sampler) Snapshot() Snapshot {
	if s == nil {
		return Snapshot{Quotas: []QuotaState{}}
	}
	s.mu.RLock()
	snap := s.latest
	s.mu.RUnlock()
	if snap.Quotas == nil {
		snap.Quotas = []QuotaState{}
	}
	snap.Dropped = s.rec.Dropped()
	return snap
}

func (s *Sampler) sample(now time.Time) {
	quotas := collect(s.src.GateSnapshots())
	snap := Snapshot{
		At:         now.UTC(),
		InstanceID: s.opts.InstanceID,
		Interval:   s.opts.Interval.String(),
		Persisted:  s.rec != nil,
		Quotas:     quotas,
	}
	s.mu.Lock()
	s.latest = snap
	s.mu.Unlock()

	if s.rec == nil {
		return
	}
	seen := make(map[string]counterSet, len(quotas))
	for _, q := range quotas {
		cur := counterSet{
			rejected:       q.RejectedTotal,
			rpmThrottled:   q.RPMThrottledTotal,
			tpmThrottled:   q.TPMThrottledTotal,
			queueAbandoned: q.QueueAbandonedTotal,
			breakerTrips:   q.BreakerTripsTotal,
		}
		seen[q.QuotaKey] = cur
		if s.opts.SkipIdle && s.isIdle(q, cur) {
			continue
		}
		s.rec.Submit(sampleFrom(now, s.opts.InstanceID, q))
	}
	s.prev = seen
}

// isIdle reports whether a quota is worth no row: nothing in either window,
// nothing in flight or waiting, breaker closed, and no counter moved since the
// previous pass. Most of the ~50 configured quotas are idle most of the time,
// so this is what keeps the table small.
func (s *Sampler) isIdle(q QuotaState, cur counterSet) bool {
	if q.RPMInWindow != 0 || q.TPMInWindow != 0 || q.Active != 0 || q.Waiting != 0 || q.BreakerOpen {
		return false
	}
	prev, ok := s.prev[q.QuotaKey]
	if !ok {
		// First pass for this quota: a zero row is still worth one sample so the
		// UI can show the quota exists with its limits.
		return false
	}
	return prev == cur
}

// collect folds gate snapshots into one row per quota key.
func collect(gates []router.GateSnapshot) []QuotaState {
	byKey := make(map[string]*QuotaState, len(gates))
	order := make([]string, 0, len(gates))
	for _, g := range gates {
		st, ok := byKey[g.QuotaKey]
		if !ok {
			st = &QuotaState{QuotaKey: g.QuotaKey}
			byKey[g.QuotaKey] = st
			order = append(order, g.QuotaKey)
		}
		mergeGate(st, g)
	}
	out := make([]QuotaState, 0, len(order))
	for _, k := range order {
		st := byKey[k]
		sort.Slice(st.Members, func(i, j int) bool {
			if st.Members[i].Model != st.Members[j].Model {
				return st.Members[i].Model < st.Members[j].Model
			}
			return st.Members[i].Provider < st.Members[j].Provider
		})
		out = append(out, *st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].QuotaKey < out[j].QuotaKey })
	return out
}

// mergeGate folds one gate into a quota row. Window state is not summed: gates
// sharing a quota key share the window itself, so the largest observed value is
// the window value. Attribution counters (breaker trips) do sum across members.
func mergeGate(st *QuotaState, g router.GateSnapshot) {
	for _, m := range g.Members {
		st.Members = append(st.Members, Member{
			Section:  m.Section,
			Model:    m.Model,
			Provider: m.Provider,
			Kind:     m.Kind,
		})
		if m.BreakerOpen {
			st.BreakerOpen = true
		}
		st.BreakerTripsTotal += m.BreakerTrips
	}
	s := g.Stats
	st.MaxRPM = maxInt64(st.MaxRPM, int64(s.MaxRPM))
	st.MaxTPM = maxInt64(st.MaxTPM, s.MaxTPM)
	// The effective limit is what admission enforces, which the peer exchange
	// pulls below the configured limit; it is not derived from MaxRPM here.
	st.EffectiveMaxRPM = maxInt64(st.EffectiveMaxRPM, s.EffectiveMaxRPM)
	st.EffectiveMaxTPM = maxInt64(st.EffectiveMaxTPM, s.EffectiveMaxTPM)
	st.RPMInWindow = maxInt64(st.RPMInWindow, int64(s.RPMInWindow))
	st.TPMInWindow = maxInt64(st.TPMInWindow, s.TPMInWindow)
	st.LocalRPMInWindow = maxInt64(st.LocalRPMInWindow, s.LocalRPMInWindow)
	st.LocalTPMInWindow = maxInt64(st.LocalTPMInWindow, s.LocalTPMInWindow)
	st.PeerRPMInWindow = maxInt64(st.PeerRPMInWindow, int64(s.PeerRPMInWindow))
	st.PeerTPMInWindow = maxInt64(st.PeerTPMInWindow, s.PeerTPMInWindow)
	for id, u := range s.Peers {
		if st.Peers == nil {
			st.Peers = make(map[string]PeerUsage, len(s.Peers))
		}
		// Gates on one key share the window, so the largest observed value is the
		// window value here too.
		prev := st.Peers[id]
		st.Peers[id] = PeerUsage{
			RPM: maxInt64(prev.RPM, u.RPM),
			TPM: maxInt64(prev.TPM, u.TPM),
		}
	}
	st.MaxConcurrency = maxInt(st.MaxConcurrency, s.MaxConcurrency)
	st.QueueCapacity = maxInt(st.QueueCapacity, s.Capacity)
	st.Active = maxInt(st.Active, s.Active)
	st.Waiting = maxInt(st.Waiting, s.Waiting)
	st.QueueDepth = maxInt(st.QueueDepth, s.QueueDepth)
	if s.ETASeconds > st.ETASeconds {
		st.ETASeconds = s.ETASeconds
	}
	st.RejectedTotal += s.RejectedTotal
	st.RPMThrottledTotal += s.RPMThrottledTotal
	st.TPMThrottledTotal += s.TPMThrottledTotal
	st.QueueAbandonedTotal += s.QueueAbandonedTotal
}

func maxInt64(a, b int64) int64 {
	if b > a {
		return b
	}
	return a
}

func maxInt(a, b int) int {
	if b > a {
		return b
	}
	return a
}

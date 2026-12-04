package alerts

import (
	"context"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/peersync"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/quotastats"
)

// QuotaSource supplies the latest quota pass. *quotastats.Sampler implements it.
type QuotaSource interface {
	Snapshot() quotastats.Snapshot
}

// PeerSource supplies the exchange state. *peersync.Manager implements it.
type PeerSource interface {
	Status() peersync.FleetStatus
}

// Thresholds are the configurable parts of the catalog. Everything else about a
// rule (its severity, its For duration) is fixed.
type Thresholds struct {
	// QuotaUtilization is the share of a configured limit that counts as near.
	QuotaUtilization float64
	// QueueETA is how long an admission wait may be estimated at.
	QueueETA time.Duration
	// PeerStaleness is how long a peer may be silent. It is separate from
	// broadcast.stale_after (which clamps admission) so the alert can be raised
	// before or after the clamp bites.
	PeerStaleness time.Duration
}

// Threshold defaults.
const (
	DefaultQuotaUtilization = 0.9
	DefaultQueueETA         = time.Minute
	DefaultPeerStaleness    = 15 * time.Second
)

func (t Thresholds) utilization() float64 {
	if t.QuotaUtilization <= 0 || t.QuotaUtilization > 1 {
		return DefaultQuotaUtilization
	}
	return t.QuotaUtilization
}

func (t Thresholds) queueETA() time.Duration {
	if t.QueueETA <= 0 {
		return DefaultQueueETA
	}
	return t.QueueETA
}

func (t Thresholds) peerStaleness() time.Duration {
	if t.PeerStaleness <= 0 {
		return DefaultPeerStaleness
	}
	return t.PeerStaleness
}

// Options configures an Evaluator.
type Options struct {
	InstanceID string
	Interval   time.Duration
	Thresholds Thresholds
	// Store persists transitions; nil keeps them in memory and in the log only.
	Store *Store
	// Notify is called once per transition, outside the evaluation path. Used
	// for the optional webhook.
	Notify func(Event)
	Now    func() time.Time
	Logger *slog.Logger
}

// DefaultInterval is how often the catalog is evaluated.
const DefaultInterval = 30 * time.Second

// Alert is one rule currently firing.
type Alert struct {
	RuleID      string   `json:"rule_id"`
	Severity    Severity `json:"severity"`
	SubjectKind string   `json:"subject_kind"`
	Subject     string   `json:"subject"`
	Summary     string   `json:"summary"`
	Value       float64  `json:"value"`
	Threshold   float64  `json:"threshold"`
	// Since is when the rule started firing, not when its condition first held.
	Since        time.Time `json:"since"`
	ActiveFor    string    `json:"active_for"`
	ActiveForSec float64   `json:"active_for_seconds"`
}

// State is the evaluator's view, served by GET /v1/admin/alerts.
type State struct {
	Enabled     bool      `json:"enabled"`
	InstanceID  string    `json:"instance_id"`
	EvaluatedAt time.Time `json:"evaluated_at"`
	Interval    string    `json:"interval"`
	Firing      []Alert   `json:"firing"`
}

// Evaluator runs the catalog on a ticker and keeps the firing set in memory.
type Evaluator struct {
	quotas QuotaSource
	peers  PeerSource
	opts   Options
	log    *slog.Logger
	now    func() time.Time

	mu     sync.RWMutex
	active map[stateKey]*alertState
	lastAt time.Time

	// counters remembers cumulative values between passes, so a counter rule can
	// tell movement from a large standing total. Only the Run goroutine and
	// Evaluate touch it, both under mu.
	counters map[stateKey]int64
}

type stateKey struct {
	rule    string
	subject string
}

type alertState struct {
	rule      Rule
	firing    bool
	firstTrue time.Time
	lastTrue  time.Time
	since     time.Time
	value     float64
	threshold float64
	summary   string
}

// New builds an Evaluator. quotas is required; peers may be nil, in which case
// the peer rules simply never fire.
func New(quotas QuotaSource, peers PeerSource, opts Options) *Evaluator {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Interval <= 0 {
		opts.Interval = DefaultInterval
	}
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Evaluator{
		quotas:   quotas,
		peers:    peers,
		opts:     opts,
		log:      log,
		now:      opts.Now,
		active:   make(map[stateKey]*alertState),
		counters: make(map[stateKey]int64),
	}
}

// Enabled reports whether the evaluator has a source to read.
func (e *Evaluator) Enabled() bool { return e != nil && e.quotas != nil }

// Store returns the history handle, nil when transitions are not persisted.
func (e *Evaluator) Store() *Store {
	if e == nil {
		return nil
	}
	return e.opts.Store
}

// Run evaluates until ctx is cancelled.
func (e *Evaluator) Run(ctx context.Context) {
	if !e.Enabled() {
		return
	}
	t := e.opts.Thresholds
	e.log.Info("alert evaluation started",
		"interval", e.opts.Interval,
		"instance_id", e.opts.InstanceID,
		"rules", len(catalog),
		"quota_utilization", t.utilization(),
		"queue_eta", t.queueETA(),
		"peer_staleness", t.peerStaleness(),
		"persisted", e.opts.Store != nil,
	)
	ticker := time.NewTicker(e.opts.Interval)
	defer ticker.Stop()
	for {
		select {
		case now := <-ticker.C:
			e.Evaluate(now)
		case <-ctx.Done():
			return
		}
	}
}

// State returns the currently firing alerts, worst first.
func (e *Evaluator) State() State {
	if e == nil {
		return State{Firing: []Alert{}}
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := State{
		Enabled:     e.quotas != nil,
		InstanceID:  e.opts.InstanceID,
		EvaluatedAt: e.lastAt.UTC(),
		Interval:    e.opts.Interval.String(),
		Firing:      make([]Alert, 0, len(e.active)),
	}
	// Ages are measured from the last pass, not from now, so active_for and
	// evaluated_at describe the same instant.
	now := e.lastAt
	for k, st := range e.active {
		if !st.firing {
			continue
		}
		out.Firing = append(out.Firing, Alert{
			RuleID:       k.rule,
			Severity:     st.rule.Severity,
			SubjectKind:  st.rule.SubjectKind,
			Subject:      k.subject,
			Summary:      st.summary,
			Value:        st.value,
			Threshold:    st.threshold,
			Since:        st.since.UTC(),
			ActiveFor:    now.Sub(st.since).Round(time.Second).String(),
			ActiveForSec: now.Sub(st.since).Seconds(),
		})
	}
	sortAlerts(out.Firing)
	return out
}

// sortAlerts puts critical first, then the longest-running, so the head of the
// list is what an operator should look at.
func sortAlerts(a []Alert) {
	sort.Slice(a, func(i, j int) bool {
		if a[i].Severity != a[j].Severity {
			return a[i].Severity == SeverityCritical
		}
		if !a[i].Since.Equal(a[j].Since) {
			return a[i].Since.Before(a[j].Since)
		}
		if a[i].RuleID != a[j].RuleID {
			return a[i].RuleID < a[j].RuleID
		}
		return a[i].Subject < a[j].Subject
	})
}

// Evaluate runs one pass and returns the transitions it produced. Exported for
// tests and for an immediate pass at startup.
func (e *Evaluator) Evaluate(now time.Time) []Event {
	if !e.Enabled() {
		return nil
	}
	obs := e.observe(now)
	e.mu.Lock()
	e.lastAt = now
	events := e.reconcile(now, obs)
	e.mu.Unlock()
	for _, ev := range events {
		e.emit(ev)
	}
	return events
}

// reconcile folds this pass's violations into the state machine. Called with mu
// held.
func (e *Evaluator) reconcile(now time.Time, obs []observation) []Event {
	var events []Event
	seen := make(map[stateKey]bool, len(obs))
	for _, o := range obs {
		k := stateKey{rule: o.rule.ID, subject: o.subject}
		seen[k] = true
		st := e.active[k]
		if st == nil {
			st = &alertState{rule: o.rule, firstTrue: now}
			e.active[k] = st
		}
		st.lastTrue = now
		st.value = o.value
		st.threshold = o.threshold
		st.summary = o.summary
		if st.firing {
			continue
		}
		// A gauge has to hold for its debounce window; a counter that moved is
		// already a fact, so it fires on sight.
		if o.rule.kind == kindCounter || now.Sub(st.firstTrue) >= o.rule.For {
			st.firing = true
			st.since = now
			events = append(events, e.event(now, k, st, "firing"))
		}
	}
	for k, st := range e.active {
		if seen[k] {
			continue
		}
		// A counter rule resolves only after a quiet period: "it stopped moving
		// this second" is not the same as "it stopped".
		if st.rule.kind == kindCounter && now.Sub(st.lastTrue) < st.rule.For {
			continue
		}
		delete(e.active, k)
		if st.firing {
			events = append(events, e.event(now, k, st, "resolved"))
		}
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].RuleID != events[j].RuleID {
			return events[i].RuleID < events[j].RuleID
		}
		return events[i].Subject < events[j].Subject
	})
	return events
}

func (e *Evaluator) event(now time.Time, k stateKey, st *alertState, state string) Event {
	return Event{
		At:         now.UTC(),
		InstanceID: e.opts.InstanceID,
		RuleID:     k.rule,
		Subject:    k.subject,
		State:      state,
		Severity:   st.rule.Severity,
		Value:      st.value,
		Threshold:  st.threshold,
		Summary:    st.summary,
	}
}

// emit logs the transition, persists it and hands it to the webhook. The log
// line comes first and is structured, so an existing log pipeline sees alerts
// without any of the rest of this being wired up.
func (e *Evaluator) emit(ev Event) {
	args := []any{
		"rule", ev.RuleID,
		"subject", ev.Subject,
		"severity", string(ev.Severity),
		"value", ev.Value,
		"threshold", ev.Threshold,
		"summary", ev.Summary,
	}
	if ev.State == stateFiring {
		e.log.Warn("quota.alert_firing", args...)
	} else {
		e.log.Info("quota.alert_resolved", args...)
	}
	e.opts.Store.Submit(ev)
	if e.opts.Notify != nil {
		e.opts.Notify(ev)
	}
}

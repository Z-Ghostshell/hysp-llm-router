package router

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// ErrQueueFull is returned by Gate.Acquire when the waiting queue is at capacity.
var ErrQueueFull = errors.New("admission queue full")

// ErrCapacityExhausted is returned by the engine when all accounts for a model are at capacity.
var ErrCapacityExhausted = errors.New("all upstream accounts at capacity")

// ErrShuttingDown is returned by Gate.Acquire after Close.
var ErrShuttingDown = errors.New("admission gate shutting down")

var (
	gateActiveGauge = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "hysp_llm_router_gate_active",
			Help: "Number of requests currently in-flight for a (model, provider) account.",
		},
		[]string{"model", "provider"},
	)
	gateWaitingGauge = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "hysp_llm_router_gate_waiting",
			Help: "Number of requests currently waiting for a slot for a (model, provider) account.",
		},
		[]string{"model", "provider"},
	)
	gateRejectedCounter = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "hysp_llm_router_gate_rejected_total",
			Help: "Total requests rejected because the admission queue was full.",
		},
		[]string{"model", "provider"},
	)
	gateRPMThrottledCounter = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "hysp_llm_router_gate_rpm_throttled_total",
			Help: "Total requests delayed by the sliding-window RPM limiter.",
		},
		[]string{"model", "provider"},
	)
	gateRPMWaitHistogram = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "hysp_llm_router_gate_rpm_wait_seconds",
			Help:    "Time spent waiting for an RPM sliding-window slot.",
			Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 30, 60, 120},
		},
		[]string{"model", "provider"},
	)
	gateQueueDepthGauge = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "hysp_llm_router_gate_queue_depth",
			Help: "Admission queue depth (waiters not yet admitted).",
		},
		[]string{"model", "provider"},
	)
	gateQueueETAGauge = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "hysp_llm_router_gate_queue_eta_seconds",
			Help: "Estimated wait until the head of the admission queue can be admitted.",
		},
		[]string{"model", "provider"},
	)
	gateQueueWaitHistogram = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "hysp_llm_router_gate_queue_wait_seconds",
			Help:    "Total time spent in the admission queue before being admitted.",
			Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 30, 60, 120, 300, 600, 1200, 1800},
		},
		[]string{"model", "provider"},
	)
	gateQueueAbandonedCounter = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "hysp_llm_router_gate_queue_abandoned_total",
			Help: "Waiters that left the queue without being admitted (client disconnect or timeout).",
		},
		[]string{"model", "provider", "reason"},
	)
	gateTPMThrottledCounter = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "hysp_llm_router_gate_tpm_throttled_total",
			Help: "Total requests delayed by the sliding-window TPM limiter.",
		},
		[]string{"model", "provider"},
	)
	gateTPMInWindowGauge = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "hysp_llm_router_gate_tpm_in_window",
			Help: "Estimated tokens currently counted in the TPM sliding window.",
		},
		[]string{"model", "provider"},
	)
	gateTPMEstimateRatioHistogram = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "hysp_llm_router_gate_tpm_estimate_ratio",
			Help:    "actual_tokens / estimated_tokens after a response reports usage.",
			Buckets: []float64{0.25, 0.5, 0.75, 1, 1.25, 1.5, 2, 3, 5, 10},
		},
		[]string{"model", "provider"},
	)
	gateTPMFallbackCounter = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "hysp_llm_router_gate_tpm_fallback_total",
			Help: "TPM estimates that used the bytes fallback (cold start or missing usage).",
		},
		[]string{"model", "provider", "reason"},
	)
)

// GateConfig constructs a Gate.
type GateConfig struct {
	MaxConcurrency int
	QueueCapacity  int
	MaxRPM         int
	RPMWindow      time.Duration
	MaxTPM         int64
	TPMWindow      time.Duration
	Estimator      *tokenEstimator
	Model          string
	Provider       string
	// QuotaKey names the rate-limit boundary this gate represents. It is the
	// aggregation key for quota sampling and admin APIs.
	QuotaKey string
	// Peers are the instance ids this gate accumulates outbound usage deltas
	// for. Empty means the gate keeps its usage to itself.
	Peers []string
	Now   func() time.Time
}

type waiter struct {
	need      int64
	estimated int64
	ready     chan struct{}
	cancelled atomic.Bool
	admitted  atomic.Bool
	tpmID     uint64
}

// peerOutbound is the usage this instance has spent but not yet told one peer
// about. It is per-peer because every peer is acknowledged separately: a failed
// exchange with one must not drop the delta owed to another.
//
// since is when the oldest unreported request landed, which is what makes a
// pending delta expirable: usage older than a window has already aged out of
// every instance's view, so reporting it would hold the peer down for something
// nobody is spending any more.
type peerOutbound struct {
	rpm   int64
	tpm   int64
	since time.Time
}

// PeerDelta is usage this instance owes one peer. Callers pass it back with
// ReturnOutbound when the exchange fails.
type PeerDelta struct {
	RPM   int64 `json:"rpm"`
	TPM   int64 `json:"tpm"`
	since time.Time
}

// Empty reports whether there is nothing to report.
func (d PeerDelta) Empty() bool { return d.RPM == 0 && d.TPM == 0 }

type admitter struct {
	mu      sync.Mutex
	q       []*waiter
	waiting int
	cap     int
	rpm     *window
	tpm     *window
	sem     chan struct{}
	wake    chan struct{}
	done    chan struct{}
	closed  atomic.Bool
	now     func() time.Time
	est     *tokenEstimator

	// out holds the pending delta per peer id; nil when nothing is federated.
	out map[string]*peerOutbound
	// maxOutAge is how long a pending delta stays worth reporting: one window.
	maxOutAge time.Duration
	// notify asks the broadcaster to exchange early, once a pending delta grows
	// past thRPM / thTPM. It must not block: it is called under mu.
	notify func()
	thRPM  int64
	thTPM  int64

	labelModel    string
	labelProvider string
}

func newAdmitter(cfg GateConfig, sem chan struct{}, rpm, tpm *window) *admitter {
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	a := &admitter{
		cap:           cfg.QueueCapacity,
		rpm:           rpm,
		tpm:           tpm,
		sem:           sem,
		wake:          make(chan struct{}, 1),
		done:          make(chan struct{}),
		now:           now,
		est:           cfg.Estimator,
		labelModel:    cfg.Model,
		labelProvider: cfg.Provider,
	}
	if len(cfg.Peers) > 0 {
		a.out = make(map[string]*peerOutbound, len(cfg.Peers))
		for _, id := range cfg.Peers {
			if id != "" {
				a.out[id] = &peerOutbound{}
			}
		}
		a.maxOutAge = rpm.window
		if tpm.window > a.maxOutAge {
			a.maxOutAge = tpm.window
		}
	}
	return a
}

// accrueLocked records local activity against every peer's pending delta. Called
// with mu held, from the same places the windows are written.
func (a *admitter) accrueLocked(rpmDelta, tpmDelta int64) {
	if len(a.out) == 0 || (rpmDelta == 0 && tpmDelta == 0) {
		return
	}
	var over bool
	now := a.now()
	for _, o := range a.out {
		if o.since.IsZero() {
			o.since = now
		}
		o.rpm += rpmDelta
		o.tpm += tpmDelta
		if a.thRPM > 0 && o.rpm >= a.thRPM {
			over = true
		}
		if a.thTPM > 0 && o.tpm >= a.thTPM {
			over = true
		}
	}
	if over && a.notify != nil {
		a.notify()
	}
}

func (a *admitter) nudge() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *admitter) earliestLocked(now time.Time, need int64) (wait, rpmWait, tpmWait time.Duration) {
	rpmWait = a.rpm.waitFor(now, 1)
	tpmWait = a.tpm.waitFor(now, need)
	wait = rpmWait
	if tpmWait > wait {
		wait = tpmWait
	}
	return wait, rpmWait, tpmWait
}

func (a *admitter) loop() {
	for {
		a.mu.Lock()
		if a.closed.Load() {
			a.mu.Unlock()
			return
		}
		for len(a.q) > 0 && a.q[0].cancelled.Load() {
			a.q = a.q[1:]
		}
		if len(a.q) == 0 {
			a.mu.Unlock()
			select {
			case <-a.wake:
				continue
			case <-a.done:
				return
			}
		}
		head := a.q[0]
		now := a.now()
		wait, _, _ := a.earliestLocked(now, head.need)
		if wait > 0 {
			a.mu.Unlock()
			timer := time.NewTimer(wait)
			select {
			case <-timer.C:
			case <-a.wake:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
			case <-a.done:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				return
			}
			continue
		}
		if a.sem != nil {
			select {
			case <-a.sem:
			default:
				a.mu.Unlock()
				select {
				case <-a.wake:
				case <-a.done:
					return
				}
				continue
			}
		}
		a.rpm.commit(now, 1)
		// clampNeed first so peers are told the weight the window actually took,
		// not the raw estimate.
		tpmNeed := a.tpm.clampNeed(head.need)
		head.tpmID = a.tpm.commit(now, head.need)
		a.accrueLocked(1, tpmNeed)
		gateTPMInWindowGauge.WithLabelValues(a.labelModel, a.labelProvider).Set(float64(a.tpm.inWindow(now)))
		head.admitted.Store(true)
		a.q = a.q[1:]
		a.waiting--
		a.syncQueueGaugesLocked(now)
		a.mu.Unlock()
		close(head.ready)
	}
}

func (a *admitter) syncQueueGaugesLocked(now time.Time) {
	labels := []string{a.labelModel, a.labelProvider}
	gateWaitingGauge.WithLabelValues(labels...).Set(float64(a.waiting))
	gateQueueDepthGauge.WithLabelValues(labels...).Set(float64(a.waiting))
	var eta float64
	if len(a.q) > 0 {
		w, _, _ := a.earliestLocked(now, a.q[0].need)
		if w > 0 {
			eta = w.Seconds()
		}
	}
	gateQueueETAGauge.WithLabelValues(labels...).Set(eta)
}

func (a *admitter) enqueue(need int64) (*waiter, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed.Load() {
		return nil, ErrShuttingDown
	}
	if a.cap > 0 && a.waiting >= a.cap {
		return nil, ErrQueueFull
	}
	now := a.now()
	w := &waiter{
		need:      need,
		estimated: need,
		ready:     make(chan struct{}),
	}
	a.q = append(a.q, w)
	a.waiting++
	a.syncQueueGaugesLocked(now)
	a.nudge()
	return w, nil
}

var errAbandoned = errors.New("waiter abandoned")

func (a *admitter) abandon(w *waiter) error {
	a.mu.Lock()
	if w.admitted.Load() {
		a.mu.Unlock()
		<-w.ready
		return nil
	}
	w.cancelled.Store(true)
	for i, x := range a.q {
		if x == w {
			a.q = append(a.q[:i], a.q[i+1:]...)
			a.waiting--
			break
		}
	}
	a.syncQueueGaugesLocked(a.now())
	a.mu.Unlock()
	a.nudge()
	select {
	case <-w.ready:
		return nil
	default:
		return errAbandoned
	}
}

// Gate is an admission controller for one quota. It limits concurrent
// in-flight requests (semaphore) and/or request start rate (sliding-window
// RPM / TPM), and optionally caps the number of waiting requests.
//
// When maxConcurrency, maxRPM and maxTPM are all <= 0 the gate throttles
// nothing, but it still counts every request into its windows: that usage is
// what the quota view — and the cross-instance exchange built on top of it —
// reads. Requests then take a fast path that skips the dispatcher entirely.
type Gate struct {
	adm *admitter
	sem chan struct{}
	rpm *window
	tpm *window
	est *tokenEstimator
	cap int

	quotaKey      string
	labelModel    string
	labelProvider string

	// Cumulative counters mirroring the Prometheus counters below. The sampler
	// needs readable values because the authoritative observability path is
	// self-hosted (Postgres) rather than a scrape endpoint.
	cntRejected       atomic.Int64
	cntRPMThrottled   atomic.Int64
	cntTPMThrottled   atomic.Int64
	cntQueueAbandoned atomic.Int64
}

// NewGate creates a Gate from cfg. A dispatcher goroutine is started only when
// something is actually limited. Call Close on shutdown.
func NewGate(cfg GateConfig) *Gate {
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	g := &Gate{
		cap:           cfg.QueueCapacity,
		est:           cfg.Estimator,
		quotaKey:      cfg.QuotaKey,
		labelModel:    cfg.Model,
		labelProvider: cfg.Provider,
	}
	if cfg.MaxConcurrency > 0 {
		g.sem = make(chan struct{}, cfg.MaxConcurrency)
		for i := 0; i < cfg.MaxConcurrency; i++ {
			g.sem <- struct{}{}
		}
	}
	g.rpm = newWindow(int64(cfg.MaxRPM), cfg.RPMWindow)
	g.tpm = newWindow(cfg.MaxTPM, cfg.TPMWindow)
	// The admitter owns the windows' mutex, so it exists even when nothing is
	// limited; only the dispatcher goroutine is conditional.
	g.adm = newAdmitter(cfg, g.sem, g.rpm, g.tpm)
	g.adm.now = now
	if !g.unlimited() {
		go g.adm.loop()
	}
	return g
}

// unlimited reports whether the gate throttles nothing. Such a gate still
// counts usage; it just never makes a request wait.
func (g *Gate) unlimited() bool {
	return g.sem == nil && g.rpm.unlimited() && g.tpm.unlimited()
}

func (g *Gate) estimateNeed(ctx context.Context) (need int64, fallbackReason string) {
	// No TPM ceiling means no reason to look ahead: the window is corrected to
	// the reported token count once the response lands.
	if g.tpm.unlimited() {
		return 0, ""
	}
	var promptBytes int64
	var maxOut int
	est := g.est
	if rl := RouteLogFrom(ctx); rl != nil {
		if rl.EstimatedTokens > 0 {
			return rl.EstimatedTokens, ""
		}
		promptBytes = rl.PromptBytes
		maxOut = rl.MaxOutputTokens
		if rl.est != nil {
			// The routing row's estimator, which knows this model's tokenizer.
			est = rl.est
		}
	}
	if est != nil {
		need, reason := est.estimate(promptBytes, maxOut)
		return need, reason
	}
	if promptBytes > 0 {
		return promptBytes, "no_sample"
	}
	return 1, "no_sample"
}

// Acquire waits for an available concurrency slot and/or RPM/TPM window. It returns:
//   - nil on success (caller must call Release when done if concurrency is limited)
//   - ErrQueueFull if the waiting queue is at capacity
//   - ErrShuttingDown if Close has been called
//   - ctx.Err() if the context is cancelled while waiting
func (g *Gate) Acquire(ctx context.Context) error {
	if g.adm == nil {
		return nil // placeholder gate for an out-of-range account index
	}
	if g.unlimited() {
		g.countOnly(ctx)
		return nil
	}
	if g.adm.closed.Load() {
		return ErrShuttingDown
	}

	need, fallbackReason := g.estimateNeed(ctx)
	if fallbackReason != "" {
		gateTPMFallbackCounter.WithLabelValues(g.labelModel, g.labelProvider, fallbackReason).Inc()
	}

	w, err := g.adm.enqueue(need)
	if err != nil {
		if errors.Is(err, ErrQueueFull) {
			g.cntRejected.Add(1)
			gateRejectedCounter.WithLabelValues(g.labelModel, g.labelProvider).Inc()
			slog.Warn("gate.queue_full",
				"model", g.labelModel,
				"provider", g.labelProvider,
				"active", g.activeCount(),
				"waiting", g.waitingCount(),
				"queue_cap", g.cap,
				"max_concurrency", g.maxConcurrency(),
				"max_rpm", g.maxRPM(),
				"max_tpm", g.maxTPM(),
			)
		}
		return err
	}

	waitStart := time.Now()
	select {
	case <-w.ready:
		g.finishAdmit(ctx, w, waitStart)
		return nil
	case <-ctx.Done():
		if err := g.adm.abandon(w); err == nil {
			g.finishAdmit(ctx, w, waitStart)
			return nil
		}
		reason := "client_disconnect"
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			reason = "client_timeout"
		}
		g.cntQueueAbandoned.Add(1)
		gateQueueAbandonedCounter.WithLabelValues(g.labelModel, g.labelProvider, reason).Inc()
		slog.Info("gate.cancelled",
			"model", g.labelModel,
			"provider", g.labelProvider,
			"reason", ctx.Err().Error(),
			"waiting", g.waitingCount(),
		)
		return ctx.Err()
	case <-g.adm.done:
		return ErrShuttingDown
	}
}

// countOnly records one request against the windows and returns immediately.
// It is the fast path for a quota with no limits: there is nothing to wait for,
// so the request does not go near the dispatcher, but the usage is still
// counted. The TPM entry starts at zero and is corrected by adjustTPM when the
// response reports its token count.
func (g *Gate) countOnly(ctx context.Context) {
	a := g.adm
	a.mu.Lock()
	now := a.now()
	a.rpm.commit(now, 1)
	tpmID := a.tpm.commit(now, 0)
	a.accrueLocked(1, 0)
	a.mu.Unlock()
	if rl := RouteLogFrom(ctx); rl != nil {
		rl.gate = g
		rl.tpmID = tpmID
	}
}

func (g *Gate) finishAdmit(ctx context.Context, w *waiter, waitStart time.Time) {
	waited := time.Since(waitStart)
	if waited > 0 {
		gateQueueWaitHistogram.WithLabelValues(g.labelModel, g.labelProvider).Observe(waited.Seconds())
		if !g.rpm.unlimited() {
			g.cntRPMThrottled.Add(1)
			gateRPMThrottledCounter.WithLabelValues(g.labelModel, g.labelProvider).Inc()
			gateRPMWaitHistogram.WithLabelValues(g.labelModel, g.labelProvider).Observe(waited.Seconds())
		}
		if !g.tpm.unlimited() {
			g.cntTPMThrottled.Add(1)
			gateTPMThrottledCounter.WithLabelValues(g.labelModel, g.labelProvider).Inc()
		}
	}
	if rl := RouteLogFrom(ctx); rl != nil {
		rl.QueueWaitMs += waited.Milliseconds()
		rl.gate = g
		rl.tpmID = w.tpmID
		rl.EstimatedTokens = w.estimated
	}
	if g.sem != nil {
		gateActiveGauge.WithLabelValues(g.labelModel, g.labelProvider).Inc()
	}
	slog.Info("gate.acquired",
		"model", g.labelModel,
		"provider", g.labelProvider,
		"active", g.activeCount(),
		"waiting", g.waitingCount(),
		"max_concurrency", g.maxConcurrency(),
		"max_rpm", g.maxRPM(),
		"max_tpm", g.maxTPM(),
		"rpm_in_window", g.rpmInWindow(),
		"tpm_in_window", g.tpmInWindow(),
		"queue_cap", g.cap,
		"queue_wait_ms", waited.Milliseconds(),
	)
}

func (g *Gate) adjustTPM(id uint64, actual int64) {
	if g.adm == nil || id == 0 {
		return
	}
	g.adm.mu.Lock()
	g.adm.accrueLocked(0, g.tpm.adjust(id, actual))
	now := g.adm.now()
	gateTPMInWindowGauge.WithLabelValues(g.labelModel, g.labelProvider).Set(float64(g.tpm.inWindow(now)))
	g.adm.mu.Unlock()
	g.adm.nudge()
}

// observeEstimate feeds the actual token count back into est, which belongs to
// the routing row rather than to this (possibly shared) gate.
func (g *Gate) observeEstimate(est *tokenEstimator, promptBytes int64, input, output int, reported bool, estimated int64) {
	if est == nil {
		est = g.est
	}
	if est == nil {
		return
	}
	if !reported {
		gateTPMFallbackCounter.WithLabelValues(g.labelModel, g.labelProvider, "no_usage_reported").Inc()
		return
	}
	est.observe(promptBytes, input, output)
	if estimated > 0 {
		actual := float64(input + output)
		if actual > 0 {
			gateTPMEstimateRatioHistogram.WithLabelValues(g.labelModel, g.labelProvider).Observe(actual / float64(estimated))
		}
	}
}

// Release returns a concurrency slot to the semaphore. Must be called exactly once
// after a successful Acquire when concurrency limiting is enabled. RPM/TPM window
// entries are not returned (they age out of the sliding window).
func (g *Gate) Release() {
	if g.sem == nil {
		return
	}
	gateActiveGauge.WithLabelValues(g.labelModel, g.labelProvider).Dec()
	g.sem <- struct{}{}
	if g.adm != nil {
		g.adm.nudge()
	}
}

// Close stops the dispatcher and unblocks waiters. Safe to call more than once.
func (g *Gate) Close() {
	if g.adm == nil {
		return
	}
	if !g.adm.closed.CompareAndSwap(false, true) {
		return
	}
	close(g.adm.done)
	g.adm.nudge()
}

// DrainOutbound takes the usage this instance owes a peer and clears it. The
// caller must hand it back with ReturnOutbound if the exchange fails, otherwise
// that usage stays invisible to the peer for the rest of the window.
//
// A delta that has gone unreported for longer than the window is dropped rather
// than sent: it describes requests that have already aged out everywhere, and
// replaying them after an outage would pin the peer's window shut.
func (g *Gate) DrainOutbound(peer string) PeerDelta {
	if g == nil || g.adm == nil {
		return PeerDelta{}
	}
	a := g.adm
	a.mu.Lock()
	defer a.mu.Unlock()
	o := a.out[peer]
	if o == nil {
		return PeerDelta{}
	}
	d := PeerDelta{RPM: o.rpm, TPM: o.tpm, since: o.since}
	o.rpm, o.tpm, o.since = 0, 0, time.Time{}
	if a.maxOutAge > 0 && !d.since.IsZero() && a.now().Sub(d.since) > a.maxOutAge {
		return PeerDelta{}
	}
	return d
}

// ReturnOutbound puts a drained delta back after a failed exchange. Activity
// accumulated in the meantime is kept, so the peer gets both at once next time,
// and the older timestamp wins so the combined delta can still expire.
func (g *Gate) ReturnOutbound(peer string, d PeerDelta) {
	if g == nil || g.adm == nil || d.Empty() {
		return
	}
	g.adm.mu.Lock()
	defer g.adm.mu.Unlock()
	o := g.adm.out[peer]
	if o == nil {
		return
	}
	o.rpm += d.RPM
	o.tpm += d.TPM
	if !d.since.IsZero() && (o.since.IsZero() || d.since.Before(o.since)) {
		o.since = d.since
	}
}

// ApplyPeerDelta folds a peer's reported activity into the local windows, so
// admission here accounts for what that instance has already spent upstream.
func (g *Gate) ApplyPeerDelta(peer string, rpmDelta, tpmDelta int64) {
	if g == nil || g.adm == nil || peer == "" {
		return
	}
	g.adm.mu.Lock()
	now := g.adm.now()
	g.rpm.applyRemote(now, peer, rpmDelta)
	g.tpm.applyRemote(now, peer, tpmDelta)
	g.adm.mu.Unlock()
	g.adm.nudge()
}

// SetLimitScale shrinks the admission ceiling to the given fraction of the
// configured limits. The broadcaster uses it for both the standing headroom that
// covers exchange lag and the extra clamp applied while a peer is unreachable.
func (g *Gate) SetLimitScale(f float64) {
	if g == nil || g.adm == nil {
		return
	}
	g.adm.mu.Lock()
	g.rpm.setScale(f)
	g.tpm.setScale(f)
	g.adm.mu.Unlock()
	g.adm.nudge()
}

// SetOutboundNotify asks fn to be called when a pending delta reaches ratio of
// the gate's limit, so a burst is exchanged without waiting for the next tick.
// fn runs while the gate's lock is held and must not block.
func (g *Gate) SetOutboundNotify(ratio float64, fn func()) {
	if g == nil || g.adm == nil {
		return
	}
	g.adm.mu.Lock()
	defer g.adm.mu.Unlock()
	g.adm.notify = fn
	g.adm.thRPM, g.adm.thTPM = 0, 0
	if fn == nil || ratio <= 0 {
		return
	}
	// An unlimited window has no scale to measure a burst against, so it is
	// only ever exchanged on the tick.
	if lim := g.rpm.limit; lim > 0 {
		g.adm.thRPM = threshold(lim, ratio)
	}
	if lim := g.tpm.limit; lim > 0 {
		g.adm.thTPM = threshold(lim, ratio)
	}
}

func threshold(limit int64, ratio float64) int64 {
	th := int64(float64(limit) * ratio)
	if th < 1 {
		th = 1
	}
	return th
}

// PeerUsage is what one peer has contributed to a window.
type PeerUsage struct {
	RPM int64 `json:"rpm"`
	TPM int64 `json:"tpm"`
}

// UsageBySource splits the gate's windows into local and per-peer usage.
func (g *Gate) UsageBySource() (localRPM, localTPM int64, peers map[string]PeerUsage) {
	if g == nil || g.adm == nil {
		return 0, 0, nil
	}
	g.adm.mu.Lock()
	now := g.adm.now()
	localRPM, rpmPeers := g.rpm.totalBySource(now)
	localTPM, tpmPeers := g.tpm.totalBySource(now)
	g.adm.mu.Unlock()
	return localRPM, localTPM, mergePeerUsage(rpmPeers, tpmPeers)
}

func mergePeerUsage(rpm, tpm map[string]int64) map[string]PeerUsage {
	if len(rpm) == 0 && len(tpm) == 0 {
		return nil
	}
	out := make(map[string]PeerUsage, len(rpm)+len(tpm))
	for id, v := range rpm {
		u := out[id]
		u.RPM = v
		out[id] = u
	}
	for id, v := range tpm {
		u := out[id]
		u.TPM = v
		out[id] = u
	}
	return out
}

// GateStats is a snapshot of gate state for observability.
type GateStats struct {
	Active         int     `json:"active"`
	Waiting        int     `json:"waiting"`
	Capacity       int     `json:"capacity"`
	QueueDepth     int     `json:"queue_depth"`
	RPMInWindow    int     `json:"rpm_in_window"`
	TPMInWindow    int64   `json:"tpm_in_window"`
	ETASeconds     float64 `json:"eta_seconds"`
	MaxRPM         int     `json:"max_rpm,omitempty"`
	MaxTPM         int64   `json:"max_tpm,omitempty"`
	MaxConcurrency int     `json:"max_concurrency,omitempty"`

	// EffectiveMax* is what admission actually enforces: the configured limit
	// reduced by the cross-instance headroom and stale clamp. Equal to Max* when
	// nothing is federated.
	EffectiveMaxRPM int64 `json:"effective_max_rpm"`
	EffectiveMaxTPM int64 `json:"effective_max_tpm"`

	// Local* and Peer* split the windows by who spent them. On a shared quota a
	// full window that is almost entirely a peer's means something different from
	// one this instance filled itself.
	LocalRPMInWindow int64                `json:"local_rpm_in_window"`
	LocalTPMInWindow int64                `json:"local_tpm_in_window"`
	PeerRPMInWindow  int                  `json:"peer_rpm_in_window"`
	PeerTPMInWindow  int64                `json:"peer_tpm_in_window"`
	Peers            map[string]PeerUsage `json:"peers,omitempty"`

	// Cumulative counters since process start. Rates are derived by differencing
	// consecutive samples.
	RejectedTotal       int64 `json:"rejected_total"`
	RPMThrottledTotal   int64 `json:"rpm_throttled_total"`
	TPMThrottledTotal   int64 `json:"tpm_throttled_total"`
	QueueAbandonedTotal int64 `json:"queue_abandoned_total"`
}

// GateMember is one (model, provider) routing row served by a gate. A gate has
// more than one member when several rows share a quota key.
type GateMember struct {
	Section  string `json:"section"`
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Kind     string `json:"kind,omitempty"`
	// BreakerOpen and BreakerTrips are per-member: the 429 circuit breaker stays
	// per (model, account) even when the gate is shared.
	BreakerOpen  bool  `json:"breaker_open"`
	BreakerTrips int64 `json:"breaker_trips_total"`
}

// GateSnapshot is one gate's state plus the routing rows it serves.
type GateSnapshot struct {
	QuotaKey string `json:"quota_key"`
	// Model and Provider name the first member, kept for callers that predate
	// quota keys.
	Model    string       `json:"model"`
	Provider string       `json:"provider"`
	Members  []GateMember `json:"members,omitempty"`
	Stats    GateStats    `json:"stats"`
}

// QuotaKey returns the rate-limit boundary name for this gate.
func (g *Gate) QuotaKey() string {
	if g == nil {
		return ""
	}
	return g.quotaKey
}

// Stats returns a non-blocking snapshot of the gate state.
func (g *Gate) Stats() GateStats {
	if g == nil || g.adm == nil {
		return GateStats{}
	}
	out := g.counters()
	g.adm.mu.Lock()
	now := g.adm.now()
	out.Waiting = g.adm.waiting
	if len(g.adm.q) > 0 {
		if w, _, _ := g.adm.earliestLocked(now, g.adm.q[0].need); w > 0 {
			out.ETASeconds = w.Seconds()
		}
	}
	// Weight, not entry count: a local admit weighs 1, but a peer's delta
	// arrives as a single entry carrying however many requests it covered.
	out.RPMInWindow = int(g.rpm.inWindow(now))
	out.TPMInWindow = g.tpm.inWindow(now)
	// Splitting by source is what makes a shared quota readable: "the window is
	// nearly full but almost none of it is ours" is a different situation from
	// this instance being the one spending it.
	localRPM, rpmPeers := g.rpm.totalBySource(now)
	localTPM, tpmPeers := g.tpm.totalBySource(now)
	out.EffectiveMaxRPM = g.rpm.effLimit()
	out.EffectiveMaxTPM = g.tpm.effLimit()
	g.adm.mu.Unlock()
	out.LocalRPMInWindow = localRPM
	out.LocalTPMInWindow = localTPM
	out.PeerRPMInWindow = out.RPMInWindow - int(localRPM)
	out.PeerTPMInWindow = out.TPMInWindow - localTPM
	out.Peers = mergePeerUsage(rpmPeers, tpmPeers)
	out.Active = g.activeCount()
	out.Capacity = g.cap
	out.QueueDepth = out.Waiting
	out.MaxRPM = g.maxRPM()
	out.MaxTPM = g.maxTPM()
	out.MaxConcurrency = g.maxConcurrency()
	return out
}

// counters reads the cumulative counters into an otherwise empty GateStats.
func (g *Gate) counters() GateStats {
	return GateStats{
		RejectedTotal:       g.cntRejected.Load(),
		RPMThrottledTotal:   g.cntRPMThrottled.Load(),
		TPMThrottledTotal:   g.cntTPMThrottled.Load(),
		QueueAbandonedTotal: g.cntQueueAbandoned.Load(),
	}
}

func (g *Gate) activeCount() int {
	if g.sem == nil {
		return 0
	}
	return cap(g.sem) - len(g.sem)
}

func (g *Gate) waitingCount() int {
	if g.adm == nil {
		return 0
	}
	g.adm.mu.Lock()
	defer g.adm.mu.Unlock()
	return g.adm.waiting
}

func (g *Gate) maxConcurrency() int {
	if g.sem == nil {
		return 0
	}
	return cap(g.sem)
}

func (g *Gate) maxRPM() int {
	if g.rpm == nil {
		return 0
	}
	return int(g.rpm.limit)
}

func (g *Gate) maxTPM() int64 {
	if g.tpm == nil {
		return 0
	}
	return g.tpm.limit
}

func (g *Gate) rpmInWindow() int {
	if g.adm == nil {
		return 0
	}
	g.adm.mu.Lock()
	defer g.adm.mu.Unlock()
	return int(g.rpm.inWindow(g.adm.now()))
}

func (g *Gate) tpmInWindow() int64 {
	if g.adm == nil {
		return 0
	}
	g.adm.mu.Lock()
	defer g.adm.mu.Unlock()
	return g.tpm.inWindow(g.adm.now())
}

// gatedBody wraps an http.Response body and releases the Gate slot on Close.
// It guarantees Release is called at most once even if Close is called multiple times.
type gatedBody struct {
	io.ReadCloser
	gate     *Gate
	released atomic.Bool
}

func (gb *gatedBody) Close() error {
	err := gb.ReadCloser.Close()
	if gb.released.CompareAndSwap(false, true) {
		gb.gate.Release()
	}
	return err
}

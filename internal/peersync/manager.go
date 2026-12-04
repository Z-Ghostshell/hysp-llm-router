package peersync

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
)

// Source supplies the gates to exchange usage for. *router.Engine implements it.
type Source interface {
	Gates() map[string]*router.Gate
}

// Options configures a Manager.
type Options struct {
	InstanceID string
	Peers      []config.Peer
	Broadcast  config.Broadcast
	// PeerKey is this instance's own inbound credential: peers present it to us,
	// and we compare what arrives against this. Empty disables the endpoint.
	PeerKey string
	// PeerKeys maps a peer id to the credential we present when calling it.
	PeerKeys map[string]string
	Client   *http.Client
	Now      func() time.Time
	Logger   *slog.Logger
}

// Manager runs the exchange: a ticker that pushes local deltas to every peer and
// folds their replies back in, plus the handler peers push to.
type Manager struct {
	src  Source
	opts Options
	log  *slog.Logger
	now  func() time.Time

	peers []*peerState
	byID  map[string]*peerState

	// wake asks for an exchange before the next tick, when a quota has burned
	// through enough of its limit that waiting would matter.
	wake chan struct{}

	mu    sync.RWMutex
	scale float64
}

// New builds a Manager. It is inert when no peer is enabled: no headroom, no
// clamp, no exchange — exactly the single-instance behaviour.
func New(src Source, opts Options) *Manager {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: opts.Broadcast.EffectiveTimeout()}
	}
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	m := &Manager{
		src:   src,
		opts:  opts,
		log:   log,
		now:   opts.Now,
		byID:  make(map[string]*peerState, len(opts.Peers)),
		wake:  make(chan struct{}, 1),
		scale: 1,
	}
	start := m.now()
	for _, p := range opts.Peers {
		if !p.Enabled {
			continue
		}
		st := &peerState{cfg: p, key: opts.PeerKeys[p.ID], lastOK: start}
		m.peers = append(m.peers, st)
		m.byID[p.ID] = st
	}
	if len(m.peers) > 0 {
		m.scale = opts.Broadcast.EffectiveHeadroomRatio()
	}
	return m
}

// Enabled reports whether any peer is federated.
func (m *Manager) Enabled() bool {
	return m != nil && len(m.peers) > 0
}

// Run exchanges usage until ctx is cancelled.
func (m *Manager) Run(ctx context.Context) {
	if !m.Enabled() || m.src == nil {
		if m != nil {
			m.log.Info("peer usage exchange disabled", "reason", "no enabled peers")
		}
		return
	}
	b := m.opts.Broadcast
	ids := make([]string, 0, len(m.peers))
	for _, p := range m.peers {
		ids = append(ids, p.cfg.ID)
	}
	m.log.Info("peer usage exchange started",
		"instance_id", m.opts.InstanceID,
		"peers", ids,
		"interval", b.EffectiveInterval(),
		"stale_after", b.EffectiveStaleAfter(),
		"headroom_ratio", b.EffectiveHeadroomRatio(),
		"stale_clamp_ratio", b.EffectiveStaleClampRatio(),
	)
	m.applyScale(m.currentScale())
	m.armNotify()

	ticker := time.NewTicker(b.EffectiveInterval())
	defer ticker.Stop()
	for {
		m.exchangeAll(ctx)
		m.refreshScale()
		select {
		case <-ticker.C:
		case <-m.wake:
		case <-ctx.Done():
			return
		}
	}
}

// armNotify lets a gate ask for an early exchange once its unreported usage
// passes threshold_ratio of the limit, so a burst is not held for a whole tick.
func (m *Manager) armNotify() {
	ratio := m.opts.Broadcast.EffectiveThresholdRatio()
	if ratio <= 0 {
		return
	}
	nudge := func() {
		select {
		case m.wake <- struct{}{}:
		default:
		}
	}
	for _, g := range m.src.Gates() {
		g.SetOutboundNotify(ratio, nudge)
	}
}

func (m *Manager) exchangeAll(ctx context.Context) {
	var wg sync.WaitGroup
	for _, p := range m.peers {
		wg.Add(1)
		go func(p *peerState) {
			defer wg.Done()
			if err := m.exchange(ctx, p); err != nil && ctx.Err() == nil {
				m.log.Warn("peer exchange failed",
					"peer", p.cfg.ID,
					"base_url", p.cfg.BaseURL,
					"consecutive_failures", p.failures(),
					"error", err.Error(),
				)
			}
		}(p)
	}
	wg.Wait()
}

// exchange pushes the deltas owed to one peer and applies whatever comes back.
// A failure hands the deltas back to the gates, so nothing is lost and nothing
// is sent twice.
func (m *Manager) exchange(ctx context.Context, p *peerState) error {
	gates := m.src.Gates()
	held := make(map[string]router.PeerDelta, len(gates))
	body := Exchange{InstanceID: m.opts.InstanceID, At: m.now().UTC()}
	for key, g := range gates {
		d := g.DrainOutbound(p.cfg.ID)
		if d.Empty() {
			continue
		}
		held[key] = d
		body.Quotas = append(body.Quotas, QuotaDelta{QuotaKey: key, RPM: d.RPM, TPM: d.TPM})
	}
	sort.Slice(body.Quotas, func(i, j int) bool { return body.Quotas[i].QuotaKey < body.Quotas[j].QuotaKey })

	reply, err := m.post(ctx, p, body)
	if err != nil {
		for key, d := range held {
			gates[key].ReturnOutbound(p.cfg.ID, d)
		}
		p.fail(m.now(), err)
		return err
	}
	applied := m.apply(gates, p, reply)
	p.succeed(m.now(), applied)
	return nil
}

func (m *Manager) post(ctx context.Context, p *peerState, body Exchange) (*Exchange, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	timeout := m.opts.Broadcast.EffectiveTimeout()
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, p.cfg.BaseURL+Path, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(HeaderPeerKey, p.key)
	resp, err := m.opts.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// Read a little of the body: a peer rejecting the key or the instance id
		// is a config problem, and the reason should reach the operator.
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return nil, fmt.Errorf("peer returned %d: %s", resp.StatusCode, bytes.TrimSpace(snippet))
	}
	var reply Exchange
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBodyBytes)).Decode(&reply); err != nil {
		return nil, fmt.Errorf("decode peer reply: %w", err)
	}
	return &reply, nil
}

// maxBodyBytes caps an exchange body. A few hundred quotas of two integers each
// is a few tens of kilobytes; anything larger is not a peer we know.
const maxBodyBytes = 1 << 20

// apply folds a peer's deltas into the local windows and returns how many
// quotas were applied. A quota key this instance does not route is ignored:
// configurations are allowed to differ per cluster.
func (m *Manager) apply(gates map[string]*router.Gate, p *peerState, ex *Exchange) int64 {
	if ex == nil {
		return 0
	}
	var applied, unknown int64
	for _, q := range ex.Quotas {
		g := gates[q.QuotaKey]
		if g == nil {
			unknown++
			continue
		}
		g.ApplyPeerDelta(p.cfg.ID, q.RPM, q.TPM)
		applied++
	}
	if unknown > 0 {
		// Tolerated, but counted and alerted on: a key only one side knows is a
		// quota the two instances think they share and do not.
		p.dropUnknown(unknown)
		m.log.Warn("peer reported quotas this instance does not route",
			"peer", p.cfg.ID, "unknown_quotas", unknown)
	}
	return applied
}

// Handler serves the exchange endpoint peers push to.
func (m *Manager) Handler() http.Handler {
	return http.HandlerFunc(m.serve)
}

func (m *Manager) serve(w http.ResponseWriter, r *http.Request) {
	if !m.Enabled() {
		http.Error(w, "peer exchange not configured", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !m.authorized(r) {
		http.Error(w, "invalid peer key", http.StatusUnauthorized)
		return
	}
	var ex Exchange
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes)).Decode(&ex); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	p := m.byID[ex.InstanceID]
	if p == nil {
		// Either an unknown instance or one this side has not enabled. Refusing
		// keeps a decommissioned router from holding down a quota it no longer
		// uses.
		http.Error(w, "unknown peer instance_id", http.StatusForbidden)
		return
	}

	gates := m.src.Gates()
	applied := m.apply(gates, p, &ex)

	// The reply carries what we owe them, which is what lets an instance that
	// cannot dial out still be synchronised by one that can.
	reply := Exchange{InstanceID: m.opts.InstanceID, At: m.now().UTC()}
	held := make(map[string]router.PeerDelta, len(gates))
	for key, g := range gates {
		d := g.DrainOutbound(p.cfg.ID)
		if d.Empty() {
			continue
		}
		held[key] = d
		reply.Quotas = append(reply.Quotas, QuotaDelta{QuotaKey: key, RPM: d.RPM, TPM: d.TPM})
	}
	sort.Slice(reply.Quotas, func(i, j int) bool { return reply.Quotas[i].QuotaKey < reply.Quotas[j].QuotaKey })

	raw, err := json.Marshal(reply)
	if err != nil {
		m.returnHeld(gates, p, held)
		http.Error(w, "encode reply", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(raw); err != nil {
		// They never saw the reply, so they are still owed it.
		m.returnHeld(gates, p, held)
		return
	}
	p.receive(m.now(), applied)
	m.refreshScale()
}

func (m *Manager) returnHeld(gates map[string]*router.Gate, p *peerState, held map[string]router.PeerDelta) {
	for key, d := range held {
		gates[key].ReturnOutbound(p.cfg.ID, d)
	}
}

func (m *Manager) authorized(r *http.Request) bool {
	want := m.opts.PeerKey
	if want == "" {
		return false
	}
	got := r.Header.Get(HeaderPeerKey)
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// currentScale is the admission ceiling multiplier: the standing headroom that
// covers exchange lag, tightened while any peer's spending is unknown.
func (m *Manager) currentScale() float64 {
	b := m.opts.Broadcast
	scale := b.EffectiveHeadroomRatio()
	stale := b.EffectiveStaleAfter()
	clamp := b.EffectiveStaleClampRatio()
	now := m.now()
	for _, p := range m.peers {
		if p.staleAt(now, stale) {
			return scale * clamp
		}
	}
	return scale
}

// refreshScale pushes the current ceiling to the gates when it has moved.
func (m *Manager) refreshScale() {
	if !m.Enabled() {
		return
	}
	want := m.currentScale()
	m.mu.Lock()
	changed := want != m.scale
	prev := m.scale
	m.scale = want
	m.mu.Unlock()
	if !changed {
		return
	}
	m.log.Info("peer usage exchange changed the admission ceiling",
		"from", prev, "to", want,
		"reason", scaleReason(want, m.opts.Broadcast.EffectiveHeadroomRatio()),
	)
	m.applyScale(want)
}

func scaleReason(scale, headroom float64) string {
	if scale < headroom {
		return "a peer's usage is unknown"
	}
	return "every peer is reporting"
}

func (m *Manager) applyScale(f float64) {
	for _, g := range m.src.Gates() {
		g.SetLimitScale(f)
	}
}

// Status reports the exchange state for the admin API.
func (m *Manager) Status() FleetStatus {
	if m == nil {
		return FleetStatus{Peers: []PeerStatus{}}
	}
	b := m.opts.Broadcast
	m.mu.RLock()
	scale := m.scale
	m.mu.RUnlock()
	out := FleetStatus{
		InstanceID: m.opts.InstanceID,
		Enabled:    m.Enabled(),
		Interval:   b.EffectiveInterval().String(),
		StaleAfter: b.EffectiveStaleAfter().String(),
		LimitScale: scale,
		Headroom:   b.EffectiveHeadroomRatio(),
		Peers:      make([]PeerStatus, 0, len(m.peers)),
	}
	now := m.now()
	stale := b.EffectiveStaleAfter()
	for _, p := range m.peers {
		out.Peers = append(out.Peers, p.status(now, stale))
	}
	sort.Slice(out.Peers, func(i, j int) bool { return out.Peers[i].ID < out.Peers[j].ID })
	return out
}

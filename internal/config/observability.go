package config

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// Cluster identifies this router instance among the instances that share the
// same upstream accounts, and lists the ones it exchanges usage with.
type Cluster struct {
	// InstanceID labels rows this instance writes (quota samples, alert events)
	// and identifies it to peers. Defaults to the hostname when empty.
	InstanceID string `yaml:"instance_id"`
	// PeerKeyEnv names the env var holding *this* instance's inbound peer
	// credential — what arriving peers must present. Each instance owns exactly
	// one, and peers reference the same value through their own peer entry, so a
	// key has a single owner and can be rotated on its own.
	PeerKeyEnv string `yaml:"peer_key_env"`
	// Peers are the other instances drawing on the same upstream accounts.
	Peers []Peer `yaml:"peers"`
	// Broadcast tunes the exchange; the zero value is a working default.
	Broadcast Broadcast `yaml:"broadcast"`
}

// Peer is one other router instance to exchange usage deltas with.
type Peer struct {
	// ID must match that instance's cluster.instance_id: it is the source label
	// its usage is filed under locally.
	ID      string `yaml:"id"`
	BaseURL string `yaml:"base_url"`
	// APIKeyEnv names the env var holding *that peer's* inbound credential, which
	// we present when calling it. It is deliberately not the public api_key: a
	// peer credential has to be revocable on its own.
	APIKeyEnv string `yaml:"api_key_env"`
	// Enabled defaults to false. A new peer is wired up and deployed dark, then
	// turned on once the exchange is seen to work.
	Enabled bool `yaml:"enabled"`
}

// Broadcast tunes how usage is exchanged with peers.
type Broadcast struct {
	Interval       time.Duration `yaml:"interval"`        // 0 = 1s
	ThresholdRatio float64       `yaml:"threshold_ratio"` // 0 = 0.02; exchange early past this share of the limit
	Timeout        time.Duration `yaml:"timeout"`         // 0 = 2s per exchange
	// StaleAfter is how long a peer may go without a successful exchange before
	// its usage is treated as unknown. 0 = 15s.
	StaleAfter time.Duration `yaml:"stale_after"`
	// StaleClampRatio shrinks the admission ceiling while any peer is stale,
	// since that peer is probably still spending the quota unseen. 0 = 0.6;
	// set to 1 to keep admitting at full headroom instead.
	StaleClampRatio float64 `yaml:"stale_clamp_ratio"`
	// HeadroomRatio is the standing reduction that covers exchange lag: with a
	// 1s tick and a 60s window each peer can be up to ~1.7% stale. 0 = 0.95.
	HeadroomRatio float64 `yaml:"headroom_ratio"`
}

// Broadcast defaults.
const (
	DefaultBroadcastInterval   = time.Second
	DefaultBroadcastThreshold  = 0.02
	DefaultBroadcastTimeout    = 2 * time.Second
	DefaultPeerStaleAfter      = 15 * time.Second
	DefaultPeerStaleClamp      = 0.6
	DefaultBroadcastHeadroom   = 0.95
	MinBroadcastInterval       = 100 * time.Millisecond
	minBroadcastStaleAfterTick = 2 // stale_after must cover at least this many ticks
)

// EffectiveInterval returns the exchange period.
func (b Broadcast) EffectiveInterval() time.Duration {
	if b.Interval <= 0 {
		return DefaultBroadcastInterval
	}
	return b.Interval
}

// EffectiveThresholdRatio returns the early-exchange threshold; 0 disables it.
func (b Broadcast) EffectiveThresholdRatio() float64 {
	if b.ThresholdRatio < 0 {
		return 0
	}
	if b.ThresholdRatio == 0 {
		return DefaultBroadcastThreshold
	}
	return b.ThresholdRatio
}

// EffectiveTimeout returns the per-exchange HTTP timeout.
func (b Broadcast) EffectiveTimeout() time.Duration {
	if b.Timeout <= 0 {
		return DefaultBroadcastTimeout
	}
	return b.Timeout
}

// EffectiveStaleAfter returns how long a peer may be silent before it is stale.
func (b Broadcast) EffectiveStaleAfter() time.Duration {
	if b.StaleAfter <= 0 {
		return DefaultPeerStaleAfter
	}
	return b.StaleAfter
}

// EffectiveStaleClampRatio returns the clamp applied while a peer is stale.
func (b Broadcast) EffectiveStaleClampRatio() float64 {
	if b.StaleClampRatio <= 0 || b.StaleClampRatio > 1 {
		return DefaultPeerStaleClamp
	}
	return b.StaleClampRatio
}

// EffectiveHeadroomRatio returns the standing admission headroom.
func (b Broadcast) EffectiveHeadroomRatio() float64 {
	if b.HeadroomRatio <= 0 || b.HeadroomRatio > 1 {
		return DefaultBroadcastHeadroom
	}
	return b.HeadroomRatio
}

// EnabledPeers returns the peers this instance should exchange with.
func (c Cluster) EnabledPeers() []Peer {
	var out []Peer
	for _, p := range c.Peers {
		if p.Enabled {
			out = append(out, p)
		}
	}
	return out
}

// PeerKey returns this instance's inbound peer credential, read from
// cluster.peer_key_env. Empty means the exchange endpoint accepts nobody.
func (c *Config) PeerKey() string {
	if c == nil {
		return ""
	}
	env := strings.TrimSpace(c.Cluster.PeerKeyEnv)
	if env == "" {
		return ""
	}
	return strings.TrimSpace(os.Getenv(env))
}

// PeerKeys maps each enabled peer's id to the credential to present when
// calling it — that peer's own inbound key, not ours.
func (c *Config) PeerKeys() map[string]string {
	if c == nil {
		return nil
	}
	out := make(map[string]string, len(c.Cluster.Peers))
	for _, p := range c.Cluster.EnabledPeers() {
		out[p.ID] = strings.TrimSpace(os.Getenv(p.APIKeyEnv))
	}
	return out
}

func validateCluster(c *Cluster) error {
	if c == nil {
		return nil
	}
	c.PeerKeyEnv = strings.TrimSpace(c.PeerKeyEnv)
	seen := map[string]bool{}
	self := strings.TrimSpace(c.InstanceID)
	for i := range c.Peers {
		p := &c.Peers[i]
		p.ID = strings.TrimSpace(p.ID)
		p.BaseURL = strings.TrimSuffix(strings.TrimSpace(p.BaseURL), "/")
		p.APIKeyEnv = strings.TrimSpace(p.APIKeyEnv)
		if p.ID == "" {
			return fmt.Errorf("cluster.peers[%d].id is required", i)
		}
		if seen[p.ID] {
			return fmt.Errorf("cluster.peers[%d]: duplicate id %q", i, p.ID)
		}
		seen[p.ID] = true
		if self != "" && p.ID == self {
			return fmt.Errorf("cluster.peers[%d]: id %q is this instance", i, p.ID)
		}
		if !p.Enabled {
			// A disabled peer is a placeholder; do not demand a URL or a key for
			// it, so an edge can be wired ahead of the credential.
			continue
		}
		if p.BaseURL == "" {
			return fmt.Errorf("cluster.peers[%d] (%s): base_url is required when enabled", i, p.ID)
		}
		if !strings.HasPrefix(p.BaseURL, "http://") && !strings.HasPrefix(p.BaseURL, "https://") {
			return fmt.Errorf("cluster.peers[%d] (%s): base_url must start with http:// or https://", i, p.ID)
		}
		if p.APIKeyEnv == "" {
			return fmt.Errorf("cluster.peers[%d] (%s): api_key_env is required when enabled", i, p.ID)
		}
		if os.Getenv(p.APIKeyEnv) == "" {
			return fmt.Errorf("cluster.peers[%d] (%s): env %s is empty", i, p.ID, p.APIKeyEnv)
		}
	}
	if len(c.EnabledPeers()) > 0 {
		// The exchange is symmetric even when reachability is not: a peer we dial
		// may dial back, and its reply is how our own deltas reach it. Without an
		// inbound key we would have to refuse every such call.
		if c.PeerKeyEnv == "" {
			return fmt.Errorf("cluster.peer_key_env is required when any peer is enabled")
		}
		if os.Getenv(c.PeerKeyEnv) == "" {
			return fmt.Errorf("cluster.peer_key_env: env %s is empty", c.PeerKeyEnv)
		}
		if self == "" {
			// Peers file our usage under this id and refuse ids they do not know,
			// so a hostname default would break the exchange on every restart.
			return fmt.Errorf("cluster.instance_id is required when any peer is enabled")
		}
	}
	b := &c.Broadcast
	if b.Interval < 0 {
		return fmt.Errorf("cluster.broadcast.interval must be >= 0")
	}
	if b.Interval > 0 && b.Interval < MinBroadcastInterval {
		return fmt.Errorf("cluster.broadcast.interval must be >= %s", MinBroadcastInterval)
	}
	if b.ThresholdRatio < 0 || b.ThresholdRatio > 1 {
		return fmt.Errorf("cluster.broadcast.threshold_ratio must be in [0, 1]")
	}
	if b.StaleClampRatio < 0 || b.StaleClampRatio > 1 {
		return fmt.Errorf("cluster.broadcast.stale_clamp_ratio must be in [0, 1]")
	}
	if b.HeadroomRatio < 0 || b.HeadroomRatio > 1 {
		return fmt.Errorf("cluster.broadcast.headroom_ratio must be in [0, 1]")
	}
	if b.StaleAfter < 0 {
		return fmt.Errorf("cluster.broadcast.stale_after must be >= 0")
	}
	if min := time.Duration(minBroadcastStaleAfterTick) * b.EffectiveInterval(); b.EffectiveStaleAfter() < min {
		return fmt.Errorf("cluster.broadcast.stale_after (%s) must be >= %d intervals (%s)",
			b.EffectiveStaleAfter(), minBroadcastStaleAfterTick, min)
	}
	return nil
}

// Observability configures the self-hosted quota telemetry: in-process
// sampling persisted to the router's own Postgres, read back through
// /v1/admin/quotas. There is no scrape endpoint dependency.
type Observability struct {
	QuotaSampling QuotaSampling `yaml:"quota_sampling"`
	Alerts        Alerts        `yaml:"alerts"`
}

// Alerts configures the built-in evaluator. The rule catalog is fixed and the
// severities and debounce windows are not configurable: only the thresholds
// that depend on this deployment's traffic are.
type Alerts struct {
	// Enabled defaults to true. Evaluation reads the sampler's snapshot, so it
	// costs one pass over the quotas per interval and needs nothing external.
	Enabled   *bool         `yaml:"enabled"`
	Interval  time.Duration `yaml:"interval"`  // 0 = 30s
	Retention time.Duration `yaml:"retention"` // 0 = 30d of transition history
	// WebhookURLEnv names an env var holding a URL to POST transitions to.
	// Optional, and never a dependency: transitions are already logged and
	// persisted, so a dead webhook only loses its own deliveries.
	WebhookURLEnv string          `yaml:"webhook_url_env"`
	Thresholds    AlertThresholds `yaml:"thresholds"`
}

// AlertThresholds are the tunable comparison points of the catalog.
type AlertThresholds struct {
	// QuotaUtilization is the share of a configured limit that counts as near
	// it. 0 = 0.9.
	QuotaUtilization float64 `yaml:"quota_utilization"`
	// PeerStaleness is how long a peer may be silent before it is alerted on.
	// Kept separate from cluster.broadcast.stale_after (which clamps admission)
	// so the two can be tuned independently. 0 = 15s.
	PeerStaleness time.Duration `yaml:"peer_staleness"`
	// QueueETA is the admission wait that counts as too long. 0 = 60s.
	QueueETA time.Duration `yaml:"queue_eta"`
}

// Alert defaults.
const (
	DefaultAlertInterval  = 30 * time.Second
	DefaultAlertRetention = 30 * 24 * time.Hour
	MinAlertInterval      = time.Second
)

// AlertsEnabled reports whether the evaluator runs (default true).
func (a Alerts) AlertsEnabled() bool {
	if a.Enabled == nil {
		return true
	}
	return *a.Enabled
}

// EffectiveInterval returns the evaluation period.
func (a Alerts) EffectiveInterval() time.Duration {
	if a.Interval <= 0 {
		return DefaultAlertInterval
	}
	return a.Interval
}

// EffectiveRetention returns how long transitions are kept; 0 keeps forever.
func (a Alerts) EffectiveRetention() time.Duration {
	if a.Retention < 0 {
		return 0
	}
	if a.Retention == 0 {
		return DefaultAlertRetention
	}
	return a.Retention
}

// AlertWebhookURL returns the configured webhook target, empty when unset.
func (c *Config) AlertWebhookURL() string {
	if c == nil {
		return ""
	}
	env := strings.TrimSpace(c.Observability.Alerts.WebhookURLEnv)
	if env == "" {
		return ""
	}
	return strings.TrimSpace(os.Getenv(env))
}

// QuotaSampling periodically records the state of every rate-limit window.
//
// Persistence is best-effort: with no database.dsn_env configured the sampler
// still runs and serves the live snapshot from memory, it just keeps no
// history. Sampling must never be able to fail a request or a startup.
type QuotaSampling struct {
	// Enabled defaults to true: the sampler is the router's only view of how
	// close each upstream quota runs to its limit, and one row per active quota
	// per interval is cheap enough to not need opting in.
	Enabled   *bool         `yaml:"enabled"`
	Interval  time.Duration `yaml:"interval"`  // 0 = 10s
	Retention time.Duration `yaml:"retention"` // 0 = 24h; rows older than this are deleted
	// SkipIdle omits rows for quotas with no traffic and no counter movement
	// since the previous sample. Defaults to true: most quotas are idle most of
	// the time and would otherwise dominate the table.
	SkipIdle *bool `yaml:"skip_idle"`
}

// Quota sampling defaults.
const (
	DefaultQuotaSampleInterval  = 10 * time.Second
	DefaultQuotaSampleRetention = 24 * time.Hour
	// MinQuotaSampleInterval guards against a config that would write a row per
	// quota per second.
	MinQuotaSampleInterval = time.Second
)

// SamplingEnabled reports whether quota sampling runs (default true).
func (q QuotaSampling) SamplingEnabled() bool {
	if q.Enabled == nil {
		return true
	}
	return *q.Enabled
}

// EffectiveInterval returns the sampling period.
func (q QuotaSampling) EffectiveInterval() time.Duration {
	if q.Interval <= 0 {
		return DefaultQuotaSampleInterval
	}
	return q.Interval
}

// EffectiveRetention returns how long samples are kept; 0 means keep forever.
func (q QuotaSampling) EffectiveRetention() time.Duration {
	if q.Retention < 0 {
		return 0
	}
	if q.Retention == 0 {
		return DefaultQuotaSampleRetention
	}
	return q.Retention
}

// SkipIdleEnabled reports whether idle quotas are omitted (default true).
func (q QuotaSampling) SkipIdleEnabled() bool {
	if q.SkipIdle == nil {
		return true
	}
	return *q.SkipIdle
}

func validateObservability(o *Observability) error {
	if o == nil {
		return nil
	}
	if err := validateAlerts(&o.Alerts); err != nil {
		return err
	}
	q := &o.QuotaSampling
	if !q.SamplingEnabled() {
		return nil
	}
	if q.Interval < 0 {
		return fmt.Errorf("observability.quota_sampling.interval must be >= 0")
	}
	if q.Interval > 0 && q.Interval < MinQuotaSampleInterval {
		return fmt.Errorf("observability.quota_sampling.interval must be >= %s", MinQuotaSampleInterval)
	}
	if q.Retention < 0 {
		return fmt.Errorf("observability.quota_sampling.retention must be >= 0 (0 keeps rows forever)")
	}
	if r := q.EffectiveRetention(); r > 0 && r < q.EffectiveInterval() {
		return fmt.Errorf("observability.quota_sampling.retention (%s) must be >= interval (%s)", r, q.EffectiveInterval())
	}
	return nil
}

func validateAlerts(a *Alerts) error {
	if a == nil || !a.AlertsEnabled() {
		return nil
	}
	a.WebhookURLEnv = strings.TrimSpace(a.WebhookURLEnv)
	if a.Interval < 0 {
		return fmt.Errorf("observability.alerts.interval must be >= 0")
	}
	if a.Interval > 0 && a.Interval < MinAlertInterval {
		return fmt.Errorf("observability.alerts.interval must be >= %s", MinAlertInterval)
	}
	if a.Retention < 0 {
		return fmt.Errorf("observability.alerts.retention must be >= 0 (0 keeps events forever)")
	}
	t := &a.Thresholds
	if t.QuotaUtilization < 0 || t.QuotaUtilization > 1 {
		return fmt.Errorf("observability.alerts.thresholds.quota_utilization must be in [0, 1]")
	}
	if t.PeerStaleness < 0 {
		return fmt.Errorf("observability.alerts.thresholds.peer_staleness must be >= 0")
	}
	if t.QueueETA < 0 {
		return fmt.Errorf("observability.alerts.thresholds.queue_eta must be >= 0")
	}
	if a.WebhookURLEnv != "" {
		// A missing value is not an error: the webhook is optional by design and
		// an operator may deploy the config before the secret. A malformed one
		// is, since it would fail silently on every transition.
		if v := strings.TrimSpace(os.Getenv(a.WebhookURLEnv)); v != "" &&
			!strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") {
			return fmt.Errorf("observability.alerts.webhook_url_env: env %s must be an http:// or https:// URL", a.WebhookURLEnv)
		}
	}
	return nil
}

// InstanceID returns cluster.instance_id, falling back to the supplied default
// (normally the hostname) so persisted rows are always attributable.
func (c *Config) InstanceID(fallback string) string {
	if c != nil {
		if id := strings.TrimSpace(c.Cluster.InstanceID); id != "" {
			return id
		}
	}
	if id := strings.TrimSpace(fallback); id != "" {
		return id
	}
	return "unknown"
}

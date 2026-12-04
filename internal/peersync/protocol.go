// Package peersync keeps the rate-limit windows of several router instances in
// agreement about how much of a shared upstream quota has been spent.
//
// Every instance limits against its own in-memory windows, so three routers
// pointed at the same vendor account will each admit up to the full limit and
// the vendor sees three times the traffic. Instances therefore exchange what
// they have spent since the last exchange, and fold each other's numbers into
// the same windows admission reads.
//
// What travels is an activity delta, never a window snapshot: entries age out on
// the receiver's own clock, so sending totals would age the same usage twice.
// One exchange is a single round trip that carries deltas both ways — the
// response body brings the receiver's delta back — so an instance that cannot
// dial out still stays in sync as long as someone dials it.
//
// Nothing here may fail a request. Every failure path degrades to "local view
// only", which is exactly how the router behaved before this package existed.
package peersync

import "time"

// Path is where the exchange endpoint is mounted.
const Path = "/v1/peer/usage"

// HeaderPeerKey carries the receiving instance's peer key. It is deliberately
// not the public API key: a credential shared between routers has to be
// revocable without taking down client traffic.
const HeaderPeerKey = "X-Peer-Key"

// QuotaDelta is one quota's usage since the sender's last successful exchange
// with this peer. Values may be negative: a token estimate corrected downward
// once the response reported real usage owes the peer a refund.
type QuotaDelta struct {
	QuotaKey string `json:"quota_key"`
	RPM      int64  `json:"rpm"`
	TPM      int64  `json:"tpm"`
}

// Exchange is both the request and the response body. The sender fills in its
// own deltas; the responder replies with the same shape, which is what makes one
// round trip synchronise both directions.
type Exchange struct {
	// InstanceID identifies the sender. The receiver files the deltas under it,
	// and refuses ids it has no peer entry for.
	InstanceID string       `json:"instance_id"`
	At         time.Time    `json:"at"`
	Quotas     []QuotaDelta `json:"quotas"`
}

// PeerStatus is one peer's exchange health, reported by GET /v1/admin/peers.
type PeerStatus struct {
	ID      string `json:"id"`
	BaseURL string `json:"base_url"`
	Enabled bool   `json:"enabled"`
	// Stale means no exchange has succeeded within stale_after, so this peer's
	// spending is currently unknown and the local ceiling is clamped.
	Stale bool `json:"stale"`
	// Reachable is false until an exchange with this peer has ever succeeded.
	Reachable bool `json:"reachable"`
	// SilentSeconds is how long since contact in either direction. Before the
	// first success it counts from process start, so it is always a duration a
	// human can read rather than an epoch.
	SilentSeconds   float64    `json:"silent_seconds"`
	LastSuccessAt   *time.Time `json:"last_success_at,omitempty"`
	LastAttemptAt   *time.Time `json:"last_attempt_at,omitempty"`
	LastError       string     `json:"last_error,omitempty"`
	ConsecutiveFail int        `json:"consecutive_failures"`
	// SentTotal and ReceivedTotal count exchanges, not quotas.
	SentTotal     int64 `json:"exchanges_sent_total"`
	ReceivedTotal int64 `json:"exchanges_received_total"`
	FailedTotal   int64 `json:"exchanges_failed_total"`
	// QuotasApplied is how many quota deltas this peer has contributed.
	QuotasApplied int64 `json:"quotas_applied_total"`
	// UnknownQuotas counts deltas dropped because this instance does not route
	// that quota key. A steady rise means the two configs disagree about the key,
	// so the usage they think is shared is not being shared at all.
	UnknownQuotas int64 `json:"unknown_quotas_total"`
}

// FleetStatus is the local view of the exchange, for the admin API and UI.
type FleetStatus struct {
	InstanceID string `json:"instance_id"`
	Enabled    bool   `json:"enabled"`
	Interval   string `json:"interval"`
	StaleAfter string `json:"stale_after"`
	// LimitScale is the fraction of each configured limit admission currently
	// enforces: the standing headroom, tightened further while a peer is stale.
	LimitScale float64      `json:"limit_scale"`
	Headroom   float64      `json:"headroom_ratio"`
	Peers      []PeerStatus `json:"peers"`
}

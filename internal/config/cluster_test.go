package config

import (
	"testing"
	"time"
)

func TestBroadcastDefaults(t *testing.T) {
	var b Broadcast
	if got := b.EffectiveInterval(); got != DefaultBroadcastInterval {
		t.Fatalf("interval=%s", got)
	}
	if got := b.EffectiveThresholdRatio(); got != DefaultBroadcastThreshold {
		t.Fatalf("threshold=%v", got)
	}
	if got := b.EffectiveStaleAfter(); got != DefaultPeerStaleAfter {
		t.Fatalf("stale_after=%s", got)
	}
	if got := b.EffectiveStaleClampRatio(); got != DefaultPeerStaleClamp {
		t.Fatalf("stale_clamp=%v", got)
	}
	if got := b.EffectiveHeadroomRatio(); got != DefaultBroadcastHeadroom {
		t.Fatalf("headroom=%v", got)
	}
	// A negative threshold means "never exchange early", which is different from
	// leaving it unset.
	b.ThresholdRatio = -1
	if got := b.EffectiveThresholdRatio(); got != 0 {
		t.Fatalf("threshold=%v want 0", got)
	}
}

func TestEnabledPeersSkipsPlaceholders(t *testing.T) {
	c := Cluster{Peers: []Peer{
		{ID: "bc-prod", Enabled: true},
		{ID: "vr-prod"},
	}}
	got := c.EnabledPeers()
	if len(got) != 1 || got[0].ID != "bc-prod" {
		t.Fatalf("enabled peers=%+v", got)
	}
}

func TestValidateClusterAllowsADisabledPeerWithoutCredentials(t *testing.T) {
	c := Cluster{InstanceID: "dev", Peers: []Peer{{ID: "bc-prod"}}}
	if err := validateCluster(&c); err != nil {
		t.Fatalf("a peer wired up but not turned on needs no key yet: %v", err)
	}
}

func TestValidateClusterRequiresCredentialsOnceEnabled(t *testing.T) {
	t.Setenv("PEER_ROUTER_KEY_SELF", "inbound")
	c := Cluster{InstanceID: "dev", PeerKeyEnv: "PEER_ROUTER_KEY_SELF", Peers: []Peer{
		{ID: "bc-prod", BaseURL: "https://llm-router.example.com", Enabled: true},
	}}
	if err := validateCluster(&c); err == nil {
		t.Fatal("expected an error for a missing api_key_env")
	}
	c.Peers[0].APIKeyEnv = "PEER_ROUTER_KEY_BC_PROD"
	if err := validateCluster(&c); err == nil {
		t.Fatal("expected an error for an empty env var")
	}
	t.Setenv("PEER_ROUTER_KEY_BC_PROD", "secret")
	if err := validateCluster(&c); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateClusterRequiresAnInboundKeyAndIdentity(t *testing.T) {
	t.Setenv("PEER_KEY", "secret")
	base := func() Cluster {
		return Cluster{InstanceID: "dev", PeerKeyEnv: "PEER_KEY_SELF", Peers: []Peer{
			{ID: "bc-prod", BaseURL: "https://host", APIKeyEnv: "PEER_KEY", Enabled: true},
		}}
	}
	c := base()
	c.PeerKeyEnv = ""
	if err := validateCluster(&c); err == nil {
		// The peer's reply is how our own deltas reach it, so we have to be able
		// to authenticate calls even on an edge we dial ourselves.
		t.Fatal("expected an error for a missing peer_key_env")
	}
	c = base()
	if err := validateCluster(&c); err == nil {
		t.Fatal("expected an error for an empty peer_key_env var")
	}
	t.Setenv("PEER_KEY_SELF", "inbound")
	c = base()
	c.InstanceID = ""
	if err := validateCluster(&c); err == nil {
		// Peers file usage under this id and refuse ids they do not know; a
		// hostname default would change on every restart.
		t.Fatal("expected an error for a missing instance_id")
	}
	c = base()
	if err := validateCluster(&c); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPeerKeysReadTheEnvironment(t *testing.T) {
	t.Setenv("PEER_KEY_SELF", "inbound")
	t.Setenv("PEER_KEY_BC", " outbound-bc ")
	cfg := &Config{Cluster: Cluster{
		InstanceID: "dev",
		PeerKeyEnv: "PEER_KEY_SELF",
		Peers: []Peer{
			{ID: "bc-prod", BaseURL: "https://host", APIKeyEnv: "PEER_KEY_BC", Enabled: true},
			{ID: "vr-prod", BaseURL: "https://other", APIKeyEnv: "PEER_KEY_VR"},
		},
	}}
	if got := cfg.PeerKey(); got != "inbound" {
		t.Fatalf("inbound key=%q", got)
	}
	keys := cfg.PeerKeys()
	if keys["bc-prod"] != "outbound-bc" {
		t.Fatalf("outbound key=%q want the value trimmed", keys["bc-prod"])
	}
	if _, ok := keys["vr-prod"]; ok {
		t.Fatal("a disabled peer needs no outbound key")
	}
}

func TestValidateClusterRejectsPeerURLWithoutScheme(t *testing.T) {
	t.Setenv("PEER_KEY", "secret")
	t.Setenv("PEER_KEY_SELF", "inbound")
	c := Cluster{InstanceID: "dev", PeerKeyEnv: "PEER_KEY_SELF", Peers: []Peer{
		{ID: "bc-prod", BaseURL: "llm-router.example.com", APIKeyEnv: "PEER_KEY", Enabled: true},
	}}
	if err := validateCluster(&c); err == nil {
		t.Fatal("expected an error for a base_url without a scheme")
	}
}

func TestValidateClusterRejectsSelfAndDuplicates(t *testing.T) {
	c := Cluster{InstanceID: "dev", Peers: []Peer{{ID: "dev"}}}
	if err := validateCluster(&c); err == nil {
		t.Fatal("an instance must not list itself as a peer")
	}
	c = Cluster{InstanceID: "dev", Peers: []Peer{{ID: "bc-prod"}, {ID: "bc-prod"}}}
	if err := validateCluster(&c); err == nil {
		t.Fatal("expected an error for a duplicate peer id")
	}
}

func TestValidateClusterRejectsStaleAfterShorterThanTwoTicks(t *testing.T) {
	c := Cluster{Broadcast: Broadcast{Interval: 5 * time.Second, StaleAfter: 6 * time.Second}}
	if err := validateCluster(&c); err == nil {
		t.Fatal("a peer must miss more than one tick before it counts as stale")
	}
	c.Broadcast.StaleAfter = 20 * time.Second
	if err := validateCluster(&c); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateClusterRejectsRatiosOutOfRange(t *testing.T) {
	for _, tc := range []struct {
		name string
		b    Broadcast
	}{
		{"threshold", Broadcast{ThresholdRatio: 1.5}},
		{"stale clamp", Broadcast{StaleClampRatio: 2}},
		{"headroom", Broadcast{HeadroomRatio: 1.01}},
	} {
		c := Cluster{Broadcast: tc.b}
		if err := validateCluster(&c); err == nil {
			t.Fatalf("%s: expected an error for a ratio above 1", tc.name)
		}
	}
}

func TestValidateClusterTrimsPeerFields(t *testing.T) {
	t.Setenv("PEER_KEY", "secret")
	t.Setenv("PEER_KEY_SELF", "inbound")
	c := Cluster{InstanceID: "dev", PeerKeyEnv: " PEER_KEY_SELF ", Peers: []Peer{
		{ID: "  bc-prod  ", BaseURL: " https://host/ ", APIKeyEnv: " PEER_KEY ", Enabled: true},
	}}
	if err := validateCluster(&c); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.Peers[0].ID != "bc-prod" || c.Peers[0].BaseURL != "https://host" {
		t.Fatalf("peer=%+v", c.Peers[0])
	}
}

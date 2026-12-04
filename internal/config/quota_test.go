package config

import (
	"strings"
	"testing"
	"time"
)

func TestQuotaKeyDefaultsToOwnBoundary(t *testing.T) {
	acc := AccountEntry{Provider: "vertex-bundle-d", Kind: "vertexai"}
	got := QuotaKey(SectionModels, "gemini-3.5-flash", acc)
	want := "models/gemini-3.5-flash|vertex-bundle-d|vertexai"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if explicit := QuotaKey(SectionModels, "gemini-3.5-flash", AccountEntry{Provider: "p", Quota: "vertex-d/us-central1/gemini"}); explicit != "vertex-d/us-central1/gemini" {
		t.Fatalf("an explicit quota should win, got %q", explicit)
	}
}

func TestQuotaKeyCharset(t *testing.T) {
	for _, ok := range []string{"vertex-d/us-central1/gemini-3.5-flash", "elevenlabs-a", "azure_gw/gpt-5.6"} {
		if err := validateQuotaKeyName(ok); err != nil {
			t.Errorf("%q should be accepted: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Vertex/D", "has space", "emoji/☃", "a:b"} {
		if err := validateQuotaKeyName(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestIndexQuotaGroupsMergeExplicitKey(t *testing.T) {
	t.Setenv("K_V", "x")
	c := &Config{
		Providers: []Provider{{ID: "vertex-d", Kind: "vertexai", ProjectID: "p", APIKeyEnv: "K_V"}},
		Models: map[string]Model{
			"gemini": {
				Capabilities: []string{"chat"},
				ClientAPIs:   []string{"openai_chat"},
				Routing: Routing{Accounts: []AccountEntry{
					{Provider: "vertex-d", Kind: "vertexai", Quota: "vertex-d/us-central1/gemini", MaxTPM: 2_000_000},
					{Provider: "vertex-d", Kind: "vertexai-native", Quota: "vertex-d/us-central1/gemini", MaxTPM: 2_000_000},
				}},
			},
		},
	}
	idx, err := c.Index()
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Quotas) != 1 {
		t.Fatalf("two rows on one key should form one group, got %d: %+v", len(idx.Quotas), idx.Quotas)
	}
	g := idx.Quotas[0]
	if g.Key != "vertex-d/us-central1/gemini" || !g.Explicit {
		t.Fatalf("unexpected group %+v", g)
	}
	if len(g.Members) != 2 {
		t.Fatalf("expected both rows as members, got %+v", g.Members)
	}
	if g.MaxTPM != 2_000_000 {
		t.Fatalf("expected the shared limit, got %d", g.MaxTPM)
	}
}

func TestIndexQuotaMembersMustAgreeOnLimits(t *testing.T) {
	t.Setenv("K_V", "x")
	newCfg := func(second AccountEntry) *Config {
		return &Config{
			Providers: []Provider{{ID: "vertex-d", Kind: "vertexai", ProjectID: "p", APIKeyEnv: "K_V"}},
			Models: map[string]Model{
				"gemini": {
					Capabilities: []string{"chat"},
					ClientAPIs:   []string{"openai_chat"},
					Routing: Routing{Accounts: []AccountEntry{
						{Provider: "vertex-d", Kind: "vertexai", Quota: "vertex-d/gemini", MaxTPM: 2_000_000, MaxConcurrency: 20},
						second,
					}},
				},
			},
		}
	}
	cases := map[string]AccountEntry{
		"max_tpm":         {Provider: "vertex-d", Kind: "vertexai-native", Quota: "vertex-d/gemini", MaxTPM: 1_000_000, MaxConcurrency: 20},
		"max_concurrency": {Provider: "vertex-d", Kind: "vertexai-native", Quota: "vertex-d/gemini", MaxTPM: 2_000_000, MaxConcurrency: 4},
		"tpm_window":      {Provider: "vertex-d", Kind: "vertexai-native", Quota: "vertex-d/gemini", MaxTPM: 2_000_000, MaxConcurrency: 20, TPMWindow: 30 * time.Second},
	}
	for field, second := range cases {
		t.Run(field, func(t *testing.T) {
			_, err := newCfg(second).Index()
			if err == nil || !strings.Contains(err.Error(), field) {
				t.Fatalf("expected a %s mismatch error, got %v", field, err)
			}
		})
	}
}

func TestIndexQuotaKeyCharsetRejected(t *testing.T) {
	t.Setenv("K_V", "x")
	c := &Config{
		Providers: []Provider{{ID: "vertex-d", Kind: "vertexai", ProjectID: "p", APIKeyEnv: "K_V"}},
		Models: map[string]Model{
			"gemini": {
				Capabilities: []string{"chat"},
				ClientAPIs:   []string{"openai_chat"},
				Routing:      Routing{Accounts: []AccountEntry{{Provider: "vertex-d", Quota: "Vertex D/Gemini"}}},
			},
		},
	}
	if _, err := c.Index(); err == nil || !strings.Contains(err.Error(), "invalid character") {
		t.Fatalf("expected a charset error, got %v", err)
	}
}

func TestIndexDefaultKeysStayIndependent(t *testing.T) {
	t.Setenv("K_V", "x")
	c := &Config{
		Providers: []Provider{{ID: "vertex-d", Kind: "vertexai", ProjectID: "p", APIKeyEnv: "K_V"}},
		Models: map[string]Model{
			"gemini": {
				Capabilities: []string{"chat"},
				ClientAPIs:   []string{"openai_chat"},
				Routing: Routing{Accounts: []AccountEntry{
					// Same provider, different kinds, no explicit quota: today's
					// behaviour is one window each, and that must not change.
					{Provider: "vertex-d", Kind: "vertexai", MaxTPM: 2_000_000},
					{Provider: "vertex-d", Kind: "vertexai-native", MaxTPM: 1_000_000},
				}},
			},
		},
	}
	idx, err := c.Index()
	if err != nil {
		t.Fatalf("rows without an explicit quota must not be compared: %v", err)
	}
	if len(idx.Quotas) != 2 {
		t.Fatalf("expected two independent boundaries, got %+v", idx.Quotas)
	}
	for _, g := range idx.Quotas {
		if g.Explicit {
			t.Fatalf("synthesized key marked explicit: %+v", g)
		}
	}
}

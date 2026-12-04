package config

import (
	"strings"
	"testing"
)

func TestIndexIgnoresProvidersNobodyRoutesTo(t *testing.T) {
	t.Setenv("K_USED", "x")
	c := &Config{
		Providers: []Provider{
			{ID: "vertex-d", Kind: "vertexai", ProjectID: "p", APIKeyEnv: "K_USED"},
			// Lives in the shared catalog for another cluster; this instance
			// holds no credential for it.
			{ID: "vertex-b", Kind: "vertexai", ProjectID: "q", APIKeyEnv: "K_ABSENT"},
		},
		Models: map[string]Model{
			"gemini": {
				Capabilities: []string{"chat"},
				ClientAPIs:   []string{"openai_chat"},
				Routing:      Routing{Accounts: []AccountEntry{{Provider: "vertex-d", Kind: "vertexai"}}},
			},
		},
	}
	idx, err := c.Index()
	if err != nil {
		t.Fatalf("an unrouted provider must not demand a credential: %v", err)
	}
	if _, ok := idx.Providers["vertex-d"]; !ok {
		t.Fatal("the routed provider should be resolved")
	}
	if _, ok := idx.Providers["vertex-b"]; ok {
		t.Fatal("an unrouted provider should stay out of the index")
	}
}

func TestIndexStillValidatesUnroutedProviderShape(t *testing.T) {
	t.Setenv("K_USED", "x")
	c := &Config{
		Providers: []Provider{
			{ID: "vertex-d", Kind: "vertexai", ProjectID: "p", APIKeyEnv: "K_USED"},
			{ID: "typo", Kind: "vertexaii", ProjectID: "q", APIKeyEnv: "K_ABSENT"},
		},
		Models: map[string]Model{
			"gemini": {
				Capabilities: []string{"chat"},
				ClientAPIs:   []string{"openai_chat"},
				Routing:      Routing{Accounts: []AccountEntry{{Provider: "vertex-d", Kind: "vertexai"}}},
			},
		},
	}
	if _, err := c.Index(); err == nil || !strings.Contains(err.Error(), "unknown kind") {
		t.Fatalf("expected the typo to be caught, got %v", err)
	}
}

func TestIndexRoutedProviderStillNeedsItsCredential(t *testing.T) {
	c := &Config{
		Providers: []Provider{{ID: "vertex-d", Kind: "vertexai", ProjectID: "p", APIKeyEnv: "K_ABSENT"}},
		Models: map[string]Model{
			"gemini": {
				Capabilities: []string{"chat"},
				ClientAPIs:   []string{"openai_chat"},
				Routing:      Routing{Accounts: []AccountEntry{{Provider: "vertex-d", Kind: "vertexai"}}},
			},
		},
	}
	if _, err := c.Index(); err == nil || !strings.Contains(err.Error(), "empty or unset") {
		t.Fatalf("expected a missing credential error, got %v", err)
	}
}

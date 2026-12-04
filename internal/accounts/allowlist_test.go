package accounts

import (
	"testing"
)

func TestModelAllowedAll(t *testing.T) {
	acct := []string{"gpt-4*"}
	keyBypass := []string{"claude-*"}
	keyOk := []string{"gpt-4o-mini"}

	if ModelAllowedAll("claude-3", acct, keyBypass) {
		t.Fatal("account gpt-4* + key claude-* must deny claude-3")
	}
	if !ModelAllowedAll("gpt-4o-mini", acct, keyOk) {
		t.Fatal("both layers allow gpt-4o-mini")
	}
	if !ModelAllowedAll("gpt-4o-mini", acct, nil) {
		t.Fatal("empty key allowlist should defer to account only")
	}
	if !ModelAllowedAll("anything", nil, nil) {
		t.Fatal("empty layers = all models")
	}
	if ModelAllowedAll("gpt-4o", nil, keyBypass) {
		t.Fatal("key-only allowlist should restrict when account is open")
	}
}

func TestModelNotFoundError(t *testing.T) {
	if ModelNotFoundError("") != "unknown model" {
		t.Fatal("empty model")
	}
	if ModelNotFoundError("gpt-4o") != `unknown model "gpt-4o"` {
		t.Fatal("named model")
	}
}

func TestValidateKeyAllowlistAgainstAccount(t *testing.T) {
	acct := []string{"gpt-4*"}

	if err := ValidateKeyAllowlistAgainstAccount(acct, []string{"claude-3"}); err == nil {
		t.Fatal("literal claude-3 outside account allowlist")
	} else if got := err.Error(); got != `unknown model "claude-3"` {
		t.Fatalf("want unknown model message, got %v", err)
	}

	if err := ValidateKeyAllowlistAgainstAccount(acct, []string{"gpt-4o-mini"}); err != nil {
		t.Fatalf("literal in account allowlist: %v", err)
	}
	if err := ValidateKeyAllowlistAgainstAccount(acct, []string{"claude-*"}); err != nil {
		t.Fatalf("glob patterns skip static validation: %v", err)
	}
	if err := ValidateKeyAllowlistAgainstAccount(nil, []string{"anything"}); err != nil {
		t.Fatalf("open account: %v", err)
	}
}

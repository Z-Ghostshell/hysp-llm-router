package api

import (
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/accounts"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/voices"
)

func TestComposeDesignPrompt(t *testing.T) {
	cases := []struct {
		prompt, gender, age, accent string
		want                        string
	}{
		{"warm narrator", "", "", "", "warm narrator"},
		{"warm narrator", "female", "young adult", "british", "warm narrator (female, young adult, british accent)"},
		{"", "male", "", "", "male"},
		{"", "", "", "", ""},
	}
	for _, c := range cases {
		if got := composeDesignPrompt(c.prompt, c.gender, c.age, c.accent); got != c.want {
			t.Errorf("composeDesignPrompt(%q,%q,%q,%q) = %q, want %q", c.prompt, c.gender, c.age, c.accent, got, c.want)
		}
	}
}

func TestVoiceVisibleTo(t *testing.T) {
	acct := &accounts.Identity{AccountID: "acct-1"}
	acctWithSub := &accounts.Identity{AccountID: "acct-1", SubOwner: "ws-7"}

	global := voices.Voice{OwnerAccountID: "other", Visibility: voices.VisibilityGlobal}
	if !voiceVisibleTo(global, acct) {
		t.Error("global voice should be visible cross-account")
	}

	accountScoped := voices.Voice{OwnerAccountID: "acct-1", Visibility: voices.VisibilityAccount}
	if !voiceVisibleTo(accountScoped, acctWithSub) {
		t.Error("account voice should be visible to any sub_owner in the account")
	}
	if voiceVisibleTo(voices.Voice{OwnerAccountID: "other", Visibility: voices.VisibilityAccount}, acct) {
		t.Error("account voice must not leak across accounts")
	}

	priv := voices.Voice{OwnerAccountID: "acct-1", Visibility: voices.VisibilityPrivate, SubOwner: "ws-7"}
	if !voiceVisibleTo(priv, acctWithSub) {
		t.Error("private voice visible to its own sub_owner")
	}
	if voiceVisibleTo(priv, &accounts.Identity{AccountID: "acct-1", SubOwner: "ws-9"}) {
		t.Error("private voice must not be visible to a different sub_owner")
	}
	// No sub_owner asserted (portal case): sees all private voices in the account.
	if !voiceVisibleTo(priv, acct) {
		t.Error("account-level caller (no sub_owner) should see account's private voices")
	}
}

func TestVoiceOwnedBy(t *testing.T) {
	priv := voices.Voice{OwnerAccountID: "acct-1", Visibility: voices.VisibilityPrivate, SubOwner: "ws-7"}
	if !voiceOwnedBy(priv, &accounts.Identity{AccountID: "acct-1", SubOwner: "ws-7"}) {
		t.Error("owner sub_owner should own its private voice")
	}
	if voiceOwnedBy(priv, &accounts.Identity{AccountID: "acct-1", SubOwner: "ws-9"}) {
		t.Error("a different sub_owner must not own the private voice")
	}
	if voiceOwnedBy(priv, &accounts.Identity{AccountID: "acct-2"}) {
		t.Error("a different account must not own the voice")
	}
}

func TestSplitCSV(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"a,b,c", []string{"a", "b", "c"}},
		{" a , b ", []string{"a", "b"}},
		{`["x","y"]`, []string{"x", "y"}},
	}
	for _, c := range cases {
		got := splitCSV(c.in)
		if len(got) != len(c.want) {
			t.Errorf("splitCSV(%q) = %v, want %v", c.in, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("splitCSV(%q)[%d] = %q, want %q", c.in, i, got[i], c.want[i])
			}
		}
	}
}

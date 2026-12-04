package voices

import "testing"

func TestNormalizeVisibility(t *testing.T) {
	cases := map[string]string{
		"private":  VisibilityPrivate,
		"account":  VisibilityAccount,
		"global":   VisibilityGlobal,
		"":         VisibilityPrivate,
		"garbage":  VisibilityPrivate,
		"ACCOUNT ": VisibilityAccount,
	}
	for in, want := range cases {
		if got := NormalizeVisibility(in); got != want {
			t.Errorf("NormalizeVisibility(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidVisibility(t *testing.T) {
	for _, v := range []string{"private", "account", "global", "GLOBAL"} {
		if !ValidVisibility(v) {
			t.Errorf("ValidVisibility(%q) = false, want true", v)
		}
	}
	for _, v := range []string{"", "public", "shared"} {
		if ValidVisibility(v) {
			t.Errorf("ValidVisibility(%q) = true, want false", v)
		}
	}
}

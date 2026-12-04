package accounts

import "testing"

func TestGenerateKey_ValidateRoundTrip(t *testing.T) {
	for _, kind := range []KeyKind{KeyKindService, KeyKindAdmin, KeyKindPortalBootstrap} {
		plain, hash, prefix, suffix, err := GenerateKey(kind)
		if err != nil {
			t.Fatal(err)
		}
		if plain == "" || hash == "" || prefix == "" || suffix == "" {
			t.Fatal("empty fields")
		}
		if suffix != plain[len(plain)-4:] {
			t.Fatalf("suffix %q != last 4 of plaintext %q", suffix, plain)
		}
		gotKind, ok := ValidateKeyFormat(plain)
		if !ok || gotKind != kind {
			t.Fatalf("validate %v: kind=%v ok=%v", kind, gotKind, ok)
		}
		if HashKey(plain) != hash {
			t.Fatal("hash mismatch")
		}
	}
}

func TestValidateKeyFormat_RejectsGarbage(t *testing.T) {
	if _, ok := ValidateKeyFormat("sk-hysp-notvalid"); ok {
		t.Fatal("expected reject")
	}
	if _, ok := ValidateKeyFormat("ak-hysp-" + string(make([]byte, 50))); ok {
		t.Fatal("expected reject bad crc")
	}
}

func TestModelAllowed_Glob(t *testing.T) {
	list := []string{"gpt-4o*", "gemini-*"}
	if !ModelAllowed(list, "gpt-4o-mini") {
		t.Fatal("expected allow")
	}
	if ModelAllowed(list, "claude-3") {
		t.Fatal("expected deny")
	}
	if !ModelAllowed(nil, "anything") {
		t.Fatal("nil allowlist = all")
	}
}

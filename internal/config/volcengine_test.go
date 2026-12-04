package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeVolcConfig renders a minimal config with one Volcengine provider and one
// model, splicing in extra model YAML (already indented four spaces).
func writeVolcConfig(t *testing.T, kind, extraModelYAML, extraTopLevelYAML string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
` + extraTopLevelYAML + `
providers:
  - id: volc
    kind: ` + kind + `
    api_key_env: VOLC_TEST_KEY
models:
  doubao-seed-tts-2.0:
    upstream_model: seed-tts-2.0
    capabilities: [audio]
    client_apis: [openai_audio_speech]
` + extraModelYAML + `
    routing:
      strategy: round_robin
      accounts:
        - provider: volc
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestIndex_volcengineKindsDefaultBaseURLAndServeTTS(t *testing.T) {
	for _, kind := range []string{KindVolcengine, KindVolcengineArk} {
		t.Run(kind, func(t *testing.T) {
			t.Setenv("VOLC_TEST_KEY", "cred")
			_, idx, err := Load(writeVolcConfig(t, kind, "", ""))
			if err != nil {
				t.Fatal(err)
			}
			rp := idx.Providers["volc"]
			if rp.BaseURL != VolcengineDefaultBaseURL {
				t.Fatalf("BaseURL: got %q want %q", rp.BaseURL, VolcengineDefaultBaseURL)
			}
			if rp.AuthHeader != "bearer" {
				// Volcengine auth headers are set by the adapter, not auth_header;
				// the field just keeps its generic default.
				t.Fatalf("AuthHeader: got %q want bearer", rp.AuthHeader)
			}
			sat := SatisfiableClientAPIs("doubao-seed-tts-2.0", idx.Models["doubao-seed-tts-2.0"], idx)
			if _, ok := sat["openai_audio_speech"]; !ok {
				t.Fatal("expected openai_audio_speech")
			}
			if _, ok := sat["openai_audio_transcriptions"]; ok {
				t.Fatal("volcengine speech kinds must not advertise transcriptions")
			}
		})
	}
}

func TestIndex_volcengineArkRejectsLegacyPipedCredential(t *testing.T) {
	t.Setenv("VOLC_TEST_KEY", "123456789|access-token")
	_, _, err := Load(writeVolcConfig(t, KindVolcengineArk, "", ""))
	if err == nil {
		t.Fatal("expected the Ark channel to reject a legacy <app_id>|<token> credential")
	}
	if !strings.Contains(err.Error(), KindVolcengine) {
		t.Fatalf("error should point at the speech-console kind, got: %v", err)
	}
}

func TestIndex_volcengineSpeechConsoleAcceptsPipedCredential(t *testing.T) {
	t.Setenv("VOLC_TEST_KEY", "123456789|access-token")
	if _, _, err := Load(writeVolcConfig(t, KindVolcengine, "", "")); err != nil {
		t.Fatalf("speech console should accept the legacy credential pair: %v", err)
	}
}

func TestIndex_volcengineKindsAreNotInterchangeable(t *testing.T) {
	t.Setenv("VOLC_TEST_KEY", "cred")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: volc
    kind: volcengine
    api_key_env: VOLC_TEST_KEY
models:
  m:
    capabilities: [audio]
    routing:
      strategy: round_robin
      accounts:
        - provider: volc
          kind: volcengine-ark
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected account.kind override between Volcengine channels to be rejected")
	}
}

func TestSpeechParams_validAndResolvedFromProfile(t *testing.T) {
	t.Setenv("VOLC_TEST_KEY", "cred")
	topLevel := `
speech_param_profiles:
  doubao_zh_narration:
    volcengine:
      sample_rate: 48000
      loudness_rate: 10
      additions:
        explicit_language: zh-cn
        disable_markdown_filter: true
        post_process:
          pitch: 3
`
	_, idx, err := Load(writeVolcConfig(t, KindVolcengine, "    speech_params_profile: doubao_zh_narration", topLevel))
	if err != nil {
		t.Fatal(err)
	}
	block := idx.Models["doubao-seed-tts-2.0"].SpeechParams.Vendor(SpeechParamVendorVolcengine)
	if block == nil {
		t.Fatal("expected the profile to resolve into speech_params")
	}
	if block["sample_rate"] != 48000 {
		t.Errorf("sample_rate: got %v", block["sample_rate"])
	}
	additions, _ := block["additions"].(map[string]any)
	if additions["explicit_language"] != "zh-cn" {
		t.Errorf("explicit_language: got %v", additions["explicit_language"])
	}
}

func TestSpeechParams_rejectsInvalidConfigAtLoadTime(t *testing.T) {
	cases := []struct {
		name      string
		yaml      string
		wantInErr string
	}{
		{
			name:      "unknown vendor",
			yaml:      "    speech_params:\n      elevenlabs:\n        sample_rate: 24000",
			wantInErr: "unknown vendor",
		},
		{
			name:      "unknown parameter",
			yaml:      "    speech_params:\n      volcengine:\n        made_up_knob: 1",
			wantInErr: "unknown parameter",
		},
		{
			name:      "sample rate not in the vendor enum",
			yaml:      "    speech_params:\n      volcengine:\n        sample_rate: 12345",
			wantInErr: "not a supported rate",
		},
		{
			name:      "loudness out of range",
			yaml:      "    speech_params:\n      volcengine:\n        loudness_rate: 500",
			wantInErr: "out of range",
		},
		{
			name:      "pitch out of range",
			yaml:      "    speech_params:\n      volcengine:\n        additions:\n          post_process:\n            pitch: 50",
			wantInErr: "out of range",
		},
		{
			name:      "wrong type",
			yaml:      "    speech_params:\n      volcengine:\n        additions:\n          disable_markdown_filter: \"yes\"",
			wantInErr: "expected a boolean",
		},
		{
			name:      "unknown model variant",
			yaml:      "    speech_params:\n      volcengine:\n        model: seed-tts-9000",
			wantInErr: "unknown value",
		},
		{
			name:      "unknown addition key",
			yaml:      "    speech_params:\n      volcengine:\n        additions:\n          not_a_real_addition: true",
			wantInErr: "unknown parameter",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("VOLC_TEST_KEY", "cred")
			_, _, err := Load(writeVolcConfig(t, KindVolcengine, tc.yaml, ""))
			if err == nil {
				t.Fatalf("expected a load error for %s", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantInErr) {
				t.Fatalf("error: got %q, want it to mention %q", err, tc.wantInErr)
			}
		})
	}
}

func TestSpeechParams_rejectsBothInlineAndProfile(t *testing.T) {
	t.Setenv("VOLC_TEST_KEY", "cred")
	topLevel := `
speech_param_profiles:
  p:
    volcengine:
      sample_rate: 24000
`
	extra := "    speech_params_profile: p\n    speech_params:\n      volcengine:\n        sample_rate: 16000"
	_, _, err := Load(writeVolcConfig(t, KindVolcengine, extra, topLevel))
	if err == nil {
		t.Fatal("expected speech_params and speech_params_profile to be mutually exclusive")
	}
}

func TestSpeechParams_requiresMatchingRoutingVendor(t *testing.T) {
	t.Setenv("ELEVENLABS_TEST_KEY_2", "cred")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	content := `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: el
    kind: elevenlabs
    api_key_env: ELEVENLABS_TEST_KEY_2
models:
  m:
    capabilities: [audio]
    speech_params:
      volcengine:
        sample_rate: 24000
    routing:
      strategy: round_robin
      accounts:
        - provider: el
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected volcengine speech_params on a non-volcengine route to be rejected")
	}
	if !strings.Contains(err.Error(), "routing.accounts") {
		t.Fatalf("error should mention routing, got: %v", err)
	}
}

func TestSpeechParams_unknownProfileReference(t *testing.T) {
	t.Setenv("VOLC_TEST_KEY", "cred")
	_, _, err := Load(writeVolcConfig(t, KindVolcengine, "    speech_params_profile: nope", ""))
	if err == nil {
		t.Fatal("expected an unknown speech_params_profile to fail")
	}
}

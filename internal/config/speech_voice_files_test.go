package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeVoiceFileConfig lays out a main config plus arbitrary sibling files and
// returns the main config path.
func writeVoiceFileConfig(t *testing.T, mainYAML string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "cfg.yaml")
	if err := os.WriteFile(path, []byte(mainYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const voiceFileTestProviders = `
server:
  listen: ":0"
defaults:
  upstream_timeout: 30s
providers:
  - id: volc
    kind: volcengine
    api_key_env: VOICE_FILE_TEST_KEY
`

func voiceFileTestModel(profile string) string {
	return `
models:
  m:
    upstream_model: seed-tts-2.0
    capabilities: [audio]
    speech_voices_profile: ` + profile + `
    routing:
      strategy: round_robin
      accounts:
        - provider: volc
`
}

func TestSpeechVoiceProfilesFiles_mergesFromSubdirectory(t *testing.T) {
	t.Setenv("VOICE_FILE_TEST_KEY", "cred")
	path := writeVoiceFileConfig(t,
		voiceFileTestProviders+`
speech_voice_profiles_files:
  - voices/doubao.yaml
`+voiceFileTestModel("doubao_2_0"),
		map[string]string{
			"voices/doubao.yaml": `
doubao_2_0:
  - id: zh_female_vv_uranus_bigtts
    name: Vivi 2.0
  - id: zh_female_xiaohe_uranus_bigtts
    name: 小何 2.0
    description: 通用
`,
		})

	_, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	voices := idx.Models["m"].SpeechVoices
	if len(voices) != 2 {
		t.Fatalf("voices: got %d, want 2", len(voices))
	}
	if voices[0].ID != "zh_female_vv_uranus_bigtts" || voices[0].Name != "Vivi 2.0" {
		t.Errorf("voice[0]: got %+v", voices[0])
	}
	if voices[1].Description != "通用" {
		t.Errorf("voice[1] description: got %q", voices[1].Description)
	}
}

func TestSpeechVoiceProfilesFiles_coexistsWithInlineProfiles(t *testing.T) {
	t.Setenv("VOICE_FILE_TEST_KEY", "cred")
	path := writeVoiceFileConfig(t,
		voiceFileTestProviders+`
speech_voice_profiles:
  inline_profile:
    - id: alloy
speech_voice_profiles_files:
  - voices/extra.yaml
`+voiceFileTestModel("file_profile"),
		map[string]string{"voices/extra.yaml": "file_profile:\n  - id: zh_female_vv_uranus_bigtts\n"})

	cfg, idx, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	// Both the inline and the included profile are addressable.
	if _, ok := cfg.SpeechVoiceProfiles["inline_profile"]; !ok {
		t.Error("inline profile was dropped when merging files")
	}
	if _, ok := cfg.SpeechVoiceProfiles["file_profile"]; !ok {
		t.Error("included profile missing")
	}
	if len(idx.Models["m"].SpeechVoices) != 1 {
		t.Errorf("model voices: got %d", len(idx.Models["m"].SpeechVoices))
	}
}

func TestSpeechVoiceProfilesFiles_multipleFiles(t *testing.T) {
	t.Setenv("VOICE_FILE_TEST_KEY", "cred")
	path := writeVoiceFileConfig(t,
		voiceFileTestProviders+`
speech_voice_profiles_files:
  - voices/a.yaml
  - voices/b.yaml
`+voiceFileTestModel("profile_b"),
		map[string]string{
			"voices/a.yaml": "profile_a:\n  - id: voice_a\n",
			"voices/b.yaml": "profile_b:\n  - id: voice_b\n",
		})

	cfg, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"profile_a", "profile_b"} {
		if _, ok := cfg.SpeechVoiceProfiles[id]; !ok {
			t.Errorf("profile %q missing", id)
		}
	}
}

func TestSpeechVoiceProfilesFiles_rejectsInvalidConfig(t *testing.T) {
	cases := []struct {
		name      string
		mainExtra string
		files     map[string]string
		wantInErr string
	}{
		{
			name:      "missing file",
			mainExtra: "speech_voice_profiles_files:\n  - voices/nope.yaml\n",
			wantInErr: "no such file",
		},
		{
			name:      "absolute path",
			mainExtra: "speech_voice_profiles_files:\n  - /etc/voices.yaml\n",
			wantInErr: "must be relative",
		},
		{
			name:      "empty path",
			mainExtra: "speech_voice_profiles_files:\n  - \"\"\n",
			wantInErr: "must not be empty",
		},
		{
			name:      "same file twice",
			mainExtra: "speech_voice_profiles_files:\n  - voices/a.yaml\n  - voices/a.yaml\n",
			files:     map[string]string{"voices/a.yaml": "p:\n  - id: v\n"},
			wantInErr: "listed more than once",
		},
		{
			name: "profile id collides with inline profile",
			mainExtra: `speech_voice_profiles:
  dup_profile:
    - id: alloy
speech_voice_profiles_files:
  - voices/a.yaml
`,
			files:     map[string]string{"voices/a.yaml": "dup_profile:\n  - id: v\n"},
			wantInErr: "already defined",
		},
		{
			name:      "profile id collides across two files",
			mainExtra: "speech_voice_profiles_files:\n  - voices/a.yaml\n  - voices/b.yaml\n",
			files: map[string]string{
				"voices/a.yaml": "same_id:\n  - id: v1\n",
				"voices/b.yaml": "same_id:\n  - id: v2\n",
			},
			wantInErr: "already defined",
		},
		{
			name:      "file wrapped in speech_voice_profiles key",
			mainExtra: "speech_voice_profiles_files:\n  - voices/a.yaml\n",
			files:     map[string]string{"voices/a.yaml": "speech_voice_profiles:\n  p:\n    - id: v\n"},
			wantInErr: "yaml",
		},
		{
			name:      "empty file",
			mainExtra: "speech_voice_profiles_files:\n  - voices/a.yaml\n",
			files:     map[string]string{"voices/a.yaml": "# only a comment\n"},
			wantInErr: "no profiles found",
		},
		{
			name:      "empty profile",
			mainExtra: "speech_voice_profiles_files:\n  - voices/a.yaml\n",
			files:     map[string]string{"voices/a.yaml": "p: []\n"},
			wantInErr: "must be non-empty",
		},
		{
			name:      "malformed yaml",
			mainExtra: "speech_voice_profiles_files:\n  - voices/a.yaml\n",
			files:     map[string]string{"voices/a.yaml": "p:\n  - id: [unclosed\n"},
			wantInErr: "yaml",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("VOICE_FILE_TEST_KEY", "cred")
			// A model referencing a profile is not needed here: these must all fail
			// before model validation.
			path := writeVoiceFileConfig(t, voiceFileTestProviders+tc.mainExtra+`
models:
  m:
    capabilities: [audio]
    routing:
      strategy: round_robin
      accounts:
        - provider: volc
`, tc.files)
			_, _, err := Load(path)
			if err == nil {
				t.Fatalf("expected a load error for %s", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantInErr) {
				t.Fatalf("error: got %q, want it to mention %q", err, tc.wantInErr)
			}
		})
	}
}

func TestSpeechVoiceProfilesFiles_unknownProfileStillFails(t *testing.T) {
	// Including files must not make a typo'd speech_voices_profile silently pass.
	t.Setenv("VOICE_FILE_TEST_KEY", "cred")
	path := writeVoiceFileConfig(t,
		voiceFileTestProviders+"speech_voice_profiles_files:\n  - voices/a.yaml\n"+voiceFileTestModel("typo_profile"),
		map[string]string{"voices/a.yaml": "real_profile:\n  - id: v\n"})

	_, _, err := Load(path)
	if err == nil {
		t.Fatal("expected an unknown speech_voices_profile to fail")
	}
	if !strings.Contains(err.Error(), "typo_profile") {
		t.Fatalf("error should name the bad profile, got: %v", err)
	}
}

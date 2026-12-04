package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// speechVoiceProfilesFile is the shape of an included voice-catalog file: the
// same map as the top-level speech_voice_profiles block, with no other keys.
type speechVoiceProfilesFile map[string][]SpeechVoice

// resolveSpeechVoiceProfileFiles loads speech_voice_profiles_files and merges the
// entries into c.SpeechVoiceProfiles.
//
// Large vendor catalogs (hundreds of voices) would otherwise dominate the main
// config; splitting them out keeps it readable and keeps catalog refreshes as
// self-contained diffs. Paths are resolved relative to the directory of the main
// config file so a relocated config tree keeps working.
//
// A profile id may be defined only once across the main file and all included
// files: silently letting one shadow another would make the effective catalog
// depend on load order.
func (c *Config) resolveSpeechVoiceProfileFiles(configPath string) error {
	if len(c.SpeechVoiceProfilesFiles) == 0 {
		return nil
	}
	baseDir := filepath.Dir(configPath)
	seenFiles := make(map[string]struct{}, len(c.SpeechVoiceProfilesFiles))

	for i, raw := range c.SpeechVoiceProfilesFiles {
		rel := strings.TrimSpace(raw)
		if rel == "" {
			return fmt.Errorf("speech_voice_profiles_files[%d]: path must not be empty", i)
		}
		if filepath.IsAbs(rel) {
			return fmt.Errorf("speech_voice_profiles_files[%d]: %q must be relative to the config file, not absolute", i, raw)
		}
		full := filepath.Clean(filepath.Join(baseDir, rel))
		if _, dup := seenFiles[full]; dup {
			return fmt.Errorf("speech_voice_profiles_files: %q is listed more than once", raw)
		}
		seenFiles[full] = struct{}{}

		b, err := os.ReadFile(full)
		if err != nil {
			return fmt.Errorf("speech_voice_profiles_files[%d] %q: %w", i, raw, err)
		}
		var parsed speechVoiceProfilesFile
		// KnownFields catches a file that was written as a full config (with a
		// nested speech_voice_profiles: key) instead of a bare profile map.
		dec := yaml.NewDecoder(strings.NewReader(string(b)))
		dec.KnownFields(true)
		if err := dec.Decode(&parsed); err != nil && !errors.Is(err, io.EOF) {
			// io.EOF just means the document is blank or comment-only; report that
			// as an empty catalog below rather than as a cryptic "yaml: EOF".
			return fmt.Errorf("speech_voice_profiles_files[%d] %q: yaml: %w", i, raw, err)
		}
		if len(parsed) == 0 {
			return fmt.Errorf("speech_voice_profiles_files[%d] %q: no profiles found (expected a top-level map of profile id → voice list, without a speech_voice_profiles: wrapper)", i, raw)
		}

		if c.SpeechVoiceProfiles == nil {
			c.SpeechVoiceProfiles = make(map[string][]SpeechVoice, len(parsed))
		}
		for _, id := range sortedProfileIDs(parsed) {
			voices := parsed[id]
			if strings.TrimSpace(id) == "" {
				return fmt.Errorf("speech_voice_profiles_files[%d] %q: profile id must not be empty", i, raw)
			}
			if len(voices) == 0 {
				return fmt.Errorf("speech_voice_profiles_files[%d] %q: profile %q must be non-empty", i, raw, id)
			}
			if _, dup := c.SpeechVoiceProfiles[id]; dup {
				return fmt.Errorf("speech_voice_profiles_files[%d] %q: profile %q is already defined (in the main config or an earlier file); profile ids must be unique", i, raw, id)
			}
			c.SpeechVoiceProfiles[id] = voices
		}
	}
	return nil
}

// sortedProfileIDs gives deterministic error ordering for multi-profile files.
func sortedProfileIDs(m speechVoiceProfilesFile) []string {
	out := make([]string, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

package config

import (
	"fmt"
	"sort"
	"strings"
)

// SpeechParams holds vendor-scoped TTS synthesis defaults, keyed by vendor name
// (currently only "volcengine", shared by both Volcengine speech channels).
//
// Vendor is the first-level key because a single logical model may fall back
// across vendors (routing.accounts mixing volcengine and elevenlabs); a flat map
// could not tell which allowlist applies. Each adapter reads only its own block.
//
// These are *operational* knobs (sample rate, language, text filtering, watermark),
// not expressive per-utterance controls. Per-request expression is carried by the
// standard OpenAI fields (speed, instructions) and by the documented emotion /
// emotion_scale extensions — all of which override anything set here.
type SpeechParams map[string]map[string]any

// Vendor returns the parameter block for a vendor, or nil when unset.
func (s SpeechParams) Vendor(vendor string) map[string]any {
	if len(s) == 0 {
		return nil
	}
	return s[strings.ToLower(strings.TrimSpace(vendor))]
}

// SpeechParamVendorVolcengine is the speech_params key shared by kinds
// volcengine and volcengine-ark (identical request parameter surface).
const SpeechParamVendorVolcengine = "volcengine"

// speechParamVendors is the set of vendors accepted under speech_params.
var speechParamVendors = map[string]struct{}{
	SpeechParamVendorVolcengine: {},
}

// numRange is an inclusive numeric bound for a validated parameter.
type numRange struct {
	min, max float64
	integer  bool
}

// speechParamSpec describes one accepted parameter key.
type speechParamSpec struct {
	// kind is "string", "bool", "number", or "object".
	kind string
	// rng optionally constrains numeric values.
	rng *numRange
	// nested, when set, validates an object value's keys recursively.
	nested map[string]speechParamSpec
}

func strSpec() speechParamSpec  { return speechParamSpec{kind: "string"} }
func boolSpec() speechParamSpec { return speechParamSpec{kind: "bool"} }

func intRangeSpec(min, max float64) speechParamSpec {
	return speechParamSpec{kind: "number", rng: &numRange{min: min, max: max, integer: true}}
}

func floatRangeSpec(min, max float64) speechParamSpec {
	return speechParamSpec{kind: "number", rng: &numRange{min: min, max: max}}
}

func objSpec(nested map[string]speechParamSpec) speechParamSpec {
	return speechParamSpec{kind: "object", nested: nested}
}

// volcengineAudioParamSpecs are keys serialized into req_params.audio_params.
//
// Deliberately omitted (see docs/volcengine-tts-adapter.md):
//   - format / speech_rate: driven by the OpenAI response_format and speed fields.
//   - emotion / emotion_scale: per-request body fields, not static config.
//   - enable_timestamp / enable_subtitle: the timestamp and subtitle frames have
//     nowhere to go in an OpenAI audio-bytes response.
var volcengineAudioParamSpecs = map[string]speechParamSpec{
	"sample_rate":   intRangeSpec(8000, 48000),
	"bit_rate":      intRangeSpec(1, 320000),
	"loudness_rate": intRangeSpec(-50, 100),
}

// volcengineAdditionSpecs are keys serialized into req_params.additions
// (which the vendor accepts as a JSON-encoded string, not an object).
//
// Deliberately omitted: context_texts (carried by the OpenAI instructions field),
// mute_cut_* / ssml (unsupported by 2.0 voices), section_id (per-session, needs a
// router-level session header), mix_speaker (1.0 voices only).
var volcengineAdditionSpecs = map[string]speechParamSpec{
	"silence_duration":                 intRangeSpec(0, 30000),
	"enable_language_detector":         boolSpec(),
	"disable_markdown_filter":          boolSpec(),
	"disable_emoji_filter":             boolSpec(),
	"disable_default_bit_rate":         boolSpec(),
	"enable_latex_tn":                  boolSpec(),
	"latex_parser":                     strSpec(),
	"max_length_to_filter_parenthesis": intRangeSpec(0, 100),
	"explicit_language":                strSpec(),
	"context_language":                 strSpec(),
	"explicit_dialect":                 strSpec(),
	"unsupported_char_ratio_thresh":    floatRangeSpec(0, 1),
	"aigc_watermark":                   boolSpec(),
	"use_tag_parser":                   boolSpec(),
	"aigc_metadata": objSpec(map[string]speechParamSpec{
		"enable":             boolSpec(),
		"content_producer":   strSpec(),
		"produce_id":         strSpec(),
		"content_propagator": strSpec(),
		"propagate_id":       strSpec(),
	}),
	"cache_config": objSpec(map[string]speechParamSpec{
		"text_type": intRangeSpec(0, 1),
		"use_cache": boolSpec(),
	}),
	"post_process": objSpec(map[string]speechParamSpec{
		"pitch": intRangeSpec(-12, 12),
	}),
}

// volcengineSpeechParamSpecs is the top-level allowlist for the volcengine vendor block.
// "model" selects the ICL 2.0 variant (seed-tts-2.0-standard / -expressive); "additions"
// nests the vendor's user-defined parameter bag.
var volcengineSpeechParamSpecs = func() map[string]speechParamSpec {
	out := map[string]speechParamSpec{
		"model":     strSpec(),
		"additions": objSpec(volcengineAdditionSpecs),
	}
	for k, v := range volcengineAudioParamSpecs {
		out[k] = v
	}
	return out
}()

// VolcengineAudioParamKeys reports whether a validated top-level volcengine
// speech_params key belongs in audio_params (vs. being handled separately).
func VolcengineAudioParamKeys() map[string]struct{} {
	out := make(map[string]struct{}, len(volcengineAudioParamSpecs))
	for k := range volcengineAudioParamSpecs {
		out[k] = struct{}{}
	}
	return out
}

// volcengineSampleRates is the vendor's discrete sample rate enum.
var volcengineSampleRates = []int{8000, 16000, 22050, 24000, 32000, 44100, 48000}

// resolveSpeechParams expands speech_params_profile into speech_params.
func (c *Config) resolveSpeechParams(mid string, m *Model, section string) error {
	prof := strings.TrimSpace(m.SpeechParamsProfile)
	hasInline := len(m.SpeechParams) > 0
	if prof != "" && hasInline {
		return fmt.Errorf("%s[%q]: specify either speech_params or speech_params_profile, not both", section, mid)
	}
	if prof == "" {
		return nil
	}
	if c.SpeechParamProfiles == nil {
		return fmt.Errorf("%s[%q]: unknown speech_params_profile %q (speech_param_profiles is empty)", section, mid, prof)
	}
	params, ok := c.SpeechParamProfiles[prof]
	if !ok {
		return fmt.Errorf("%s[%q]: unknown speech_params_profile %q", section, mid, prof)
	}
	if len(params) == 0 {
		return fmt.Errorf("%s[%q]: speech_param_profiles[%q] must be non-empty", section, mid, prof)
	}
	m.SpeechParams = params
	return nil
}

// validateSpeechParams checks vendor names and per-vendor key allowlists/ranges.
// Config errors surface at load time rather than as upstream 4xx at request time.
func validateSpeechParams(section, mid string, m *Model) error {
	if len(m.SpeechParams) == 0 {
		return nil
	}
	norm := make(SpeechParams, len(m.SpeechParams))
	for rawVendor, block := range m.SpeechParams {
		vendor := strings.ToLower(strings.TrimSpace(rawVendor))
		if _, ok := speechParamVendors[vendor]; !ok {
			return fmt.Errorf("%s[%q]: speech_params: unknown vendor %q (want %s)", section, mid, rawVendor, speechParamVendorList())
		}
		if _, dup := norm[vendor]; dup {
			return fmt.Errorf("%s[%q]: speech_params: duplicate vendor %q", section, mid, rawVendor)
		}
		if len(block) == 0 {
			return fmt.Errorf("%s[%q]: speech_params[%q]: must be non-empty", section, mid, vendor)
		}
		path := fmt.Sprintf("%s[%q]: speech_params[%q]", section, mid, vendor)
		if err := validateSpeechParamBlock(path, block, volcengineSpeechParamSpecs); err != nil {
			return err
		}
		if err := validateVolcengineSemantics(path, block); err != nil {
			return err
		}
		norm[vendor] = block
	}
	m.SpeechParams = norm
	return nil
}

// validateSpeechParamsRouting rejects a vendor block that no routed account can
// consume, so a typo'd provider or a copy-pasted model row fails at startup
// instead of silently dropping synthesis defaults on every request.
func validateSpeechParamsRouting(section, mid string, m *Model, idx *Index) error {
	for vendor := range m.SpeechParams {
		if vendor != SpeechParamVendorVolcengine {
			continue
		}
		if _, ok := FirstVolcengineProvider(*m, idx); !ok {
			return fmt.Errorf("%s[%q]: speech_params[%q] requires routing.accounts with an effective kind %s or %s provider", section, mid, vendor, KindVolcengine, KindVolcengineArk)
		}
	}
	return nil
}

// FirstVolcengineProvider returns the resolved provider for the first
// routing.accounts entry whose effective kind is a Volcengine speech channel.
func FirstVolcengineProvider(m Model, idx *Index) (ResolvedProvider, bool) {
	for _, a := range m.Routing.Accounts {
		rp, ok := idx.Providers[a.Provider]
		if !ok {
			continue
		}
		if IsVolcengineKind(EffectiveKind(rp.Provider, a)) {
			return rp, true
		}
	}
	return ResolvedProvider{}, false
}

func speechParamVendorList() string {
	out := make([]string, 0, len(speechParamVendors))
	for v := range speechParamVendors {
		out = append(out, v)
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

func validateSpeechParamBlock(path string, block map[string]any, specs map[string]speechParamSpec) error {
	keys := make([]string, 0, len(block))
	for k := range block {
		keys = append(keys, k)
	}
	sort.Strings(keys) // deterministic error for multiple bad keys
	for _, k := range keys {
		spec, ok := specs[k]
		if !ok {
			return fmt.Errorf("%s: unknown parameter %q (allowed: %s)", path, k, specKeyList(specs))
		}
		if err := validateSpeechParamValue(path+"."+k, block[k], spec); err != nil {
			return err
		}
	}
	return nil
}

func validateSpeechParamValue(path string, v any, spec speechParamSpec) error {
	switch spec.kind {
	case "string":
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("%s: expected a string, got %T", path, v)
		}
		if strings.TrimSpace(s) == "" {
			return fmt.Errorf("%s: must not be empty", path)
		}
	case "bool":
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("%s: expected a boolean, got %T", path, v)
		}
	case "number":
		f, ok := toFloat(v)
		if !ok {
			return fmt.Errorf("%s: expected a number, got %T", path, v)
		}
		if spec.rng != nil {
			if f < spec.rng.min || f > spec.rng.max {
				return fmt.Errorf("%s: %v is out of range [%v, %v]", path, v, spec.rng.min, spec.rng.max)
			}
			if spec.rng.integer && f != float64(int64(f)) {
				return fmt.Errorf("%s: expected an integer, got %v", path, v)
			}
		}
	case "object":
		nested, ok := toStringKeyMap(v)
		if !ok {
			return fmt.Errorf("%s: expected an object, got %T", path, v)
		}
		if len(nested) == 0 {
			return fmt.Errorf("%s: must be non-empty", path)
		}
		return validateSpeechParamBlock(path, nested, spec.nested)
	}
	return nil
}

// validateVolcengineSemantics enforces constraints the generic spec cannot express.
func validateVolcengineSemantics(path string, block map[string]any) error {
	if raw, ok := block["sample_rate"]; ok {
		f, _ := toFloat(raw) // already type-checked
		valid := false
		for _, sr := range volcengineSampleRates {
			if int(f) == sr {
				valid = true
				break
			}
		}
		if !valid {
			return fmt.Errorf("%s.sample_rate: %v is not a supported rate (want one of %v)", path, raw, volcengineSampleRates)
		}
	}
	if raw, ok := block["model"]; ok {
		s := strings.TrimSpace(raw.(string)) // already type-checked
		if s != "seed-tts-2.0-standard" && s != "seed-tts-2.0-expressive" {
			return fmt.Errorf("%s.model: unknown value %q (want seed-tts-2.0-standard or seed-tts-2.0-expressive)", path, s)
		}
	}
	return nil
}

func specKeyList(specs map[string]speechParamSpec) string {
	out := make([]string, 0, len(specs))
	for k := range specs {
		out = append(out, k)
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// toFloat normalizes the numeric types yaml.v3 may produce.
func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case float32:
		return float64(n), true
	case float64:
		return n, true
	default:
		return 0, false
	}
}

// toStringKeyMap normalizes nested YAML objects, which decode as map[string]any
// under yaml.v3 but may be map[any]any when produced by other decoders.
func toStringKeyMap(v any) (map[string]any, bool) {
	switch m := v.(type) {
	case map[string]any:
		return m, true
	case map[any]any:
		out := make(map[string]any, len(m))
		for k, val := range m {
			ks, ok := k.(string)
			if !ok {
				return nil, false
			}
			out[ks] = val
		}
		return out, true
	default:
		return nil, false
	}
}

package config

import (
	"fmt"
	"sort"
	"strings"
)

const ProviderVertexAI = "vertex-ai" // credential bundle; routing.accounts[].kind must be vertexai or vertexai-native

// Volcengine (Doubao) speech kinds. Both speak the same v3 unidirectional TTS
// body/frame protocol; they differ only in endpoint path, credential source and
// billing plane, so they are separate kinds rather than one kind with a magic base_url.
const (
	// KindVolcengine is the Volcengine speech console channel
	// (https://console.volcengine.com/speech/new). Billed per synthesized character.
	KindVolcengine = "volcengine"
	// KindVolcengineArk is the Volcengine Ark Agent Plan channel
	// (https://console.volcengine.com/ark). Billed against the plan's AFP quota.
	KindVolcengineArk = "volcengine-ark"
)

// VolcengineDefaultBaseURL is the shared host for both Volcengine speech channels;
// the per-kind path suffix is applied when building the TTS URL.
const VolcengineDefaultBaseURL = "https://openspeech.bytedance.com"

// IsVolcengineKind reports whether kind is one of the Volcengine speech channels.
func IsVolcengineKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case KindVolcengine, KindVolcengineArk:
		return true
	default:
		return false
	}
}

var upstreamKinds = map[string]struct{}{
	"openai": {}, "anthropic": {}, "google": {}, "google-native": {},
	"vertexai": {}, "vertexai-native": {}, ProviderVertexAI: {},
	"inworld": {}, "ltx": {}, "minimax": {}, "xai": {}, "elevenlabs": {}, "fish": {},
	KindVolcengine: {}, KindVolcengineArk: {},
}

var allowedModelClientAPIs = map[string]struct{}{
	"openai_chat": {}, "openai_responses": {}, "openai_images": {},
	"openai_audio_speech": {}, "openai_audio_transcriptions": {},
	"gemini_native": {}, "anthropic_messages": {}, "openai_realtime": {},
	"openai_videos": {}, "ltx_native": {}, "minimax_video": {}, "mistral_ocr": {},
}

// ModelHasVideoCapability reports whether YAML capabilities include video (after profile resolution).
func ModelHasVideoCapability(m Model) bool {
	for _, c := range m.Capabilities {
		if strings.EqualFold(strings.TrimSpace(c), "video") {
			return true
		}
	}
	return false
}

// EffectiveKind returns the upstream protocol kind for this account.
// For provider kind "vertex-ai", account Kind must be set (validated at load time).
func EffectiveKind(p Provider, a AccountEntry) string {
	acc := strings.ToLower(strings.TrimSpace(a.Kind))
	if p.Kind == ProviderVertexAI {
		return acc
	}
	if acc != "" {
		return acc
	}
	return p.Kind
}

// ResolvedWithKind returns a copy of rp with Kind replaced (for upstream URL building).
func ResolvedWithKind(rp ResolvedProvider, kind string) ResolvedProvider {
	out := rp
	out.Kind = strings.ToLower(strings.TrimSpace(kind))
	return out
}

// ValidateAccountAndProviderKinds checks account.kind override against the provider.
func ValidateAccountAndProviderKinds(section, mid string, rp ResolvedProvider, a AccountEntry) error {
	p := rp.Provider
	acc := strings.ToLower(strings.TrimSpace(a.Kind))
	if acc != "" {
		if _, ok := upstreamKinds[acc]; !ok {
			return fmt.Errorf("%s[%q]: routing.accounts provider %q: unknown account.kind %q", section, mid, a.Provider, a.Kind)
		}
		if acc == ProviderVertexAI {
			return fmt.Errorf("%s[%q]: routing.accounts provider %q: account.kind cannot be %q (use on provider instead)", section, mid, a.Provider, a.Kind)
		}
	}

	switch p.Kind {
	case ProviderVertexAI:
		if acc == "" {
			return fmt.Errorf("%s[%q]: routing.accounts provider %q: provider kind %q requires account.kind (vertexai or vertexai-native)", section, mid, a.Provider, ProviderVertexAI)
		}
		if acc != "vertexai" && acc != "vertexai-native" {
			return fmt.Errorf("%s[%q]: routing.accounts provider %q: with provider kind %q, account.kind must be vertexai or vertexai-native, got %q", section, mid, a.Provider, ProviderVertexAI, a.Kind)
		}
	case "openai", "anthropic", "google", "google-native", "inworld", "ltx", "minimax", "xai", "elevenlabs", "fish",
		KindVolcengine, KindVolcengineArk:
		// Volcengine channels are deliberately not interchangeable via account.kind:
		// unlike vertexai/vertexai-native (one credential, two protocols) they use
		// different consoles, credentials and billing planes.
		if acc != "" && acc != p.Kind {
			return fmt.Errorf("%s[%q]: routing.accounts provider %q: cannot override kind %q with account.kind %q", section, mid, a.Provider, p.Kind, a.Kind)
		}
	case "vertexai", "vertexai-native":
		if acc != "" && acc != "vertexai" && acc != "vertexai-native" {
			return fmt.Errorf("%s[%q]: routing.accounts provider %q: account.kind %q is incompatible with provider kind %q", section, mid, a.Provider, a.Kind, p.Kind)
		}
	default:
		return fmt.Errorf("%s[%q]: routing.accounts provider %q: unknown provider kind %q", section, mid, a.Provider, p.Kind)
	}

	eff := EffectiveKind(p, a)
	if eff == "vertexai" && p.ProjectID == "" && p.BaseURL == "" {
		return fmt.Errorf("%s[%q]: routing.accounts provider %q: effective kind vertexai requires project_id or base_url on provider", section, mid, a.Provider)
	}
	return nil
}

func realtimeNamingHeuristic(logical string, m Model) bool {
	s := strings.ToLower(strings.TrimSpace(logical))
	if strings.HasPrefix(s, "gpt-realtime") || strings.HasPrefix(s, "gemini-live-") {
		return true
	}
	if m.UpstreamModel != "" {
		s = strings.ToLower(strings.TrimSpace(m.UpstreamModel))
		if strings.HasPrefix(s, "gpt-realtime") || strings.HasPrefix(s, "gemini-live-") {
			return true
		}
	}
	for _, a := range m.Routing.Accounts {
		s = strings.ToLower(strings.TrimSpace(a.UpstreamModel))
		if strings.HasPrefix(s, "gpt-realtime") || strings.HasPrefix(s, "gemini-live-") {
			return true
		}
	}
	return false
}

func supportsRealtimeKind(kind string) bool {
	switch strings.ToLower(kind) {
	case "openai", "vertexai-native":
		return true
	default:
		return false
	}
}

// SatisfiableClientAPIs returns which inbound client API ids routing can back for this model.
func SatisfiableClientAPIs(logical string, m Model, idx *Index) map[string]struct{} {
	out := make(map[string]struct{})
	rtNaming := realtimeNamingHeuristic(logical, m)
	for _, a := range m.Routing.Accounts {
		rp, ok := idx.Providers[a.Provider]
		if !ok {
			continue
		}
		eff := EffectiveKind(rp.Provider, a)
		switch eff {
		case "openai":
			if ProviderIsMistralOCREndpoint(rp.Provider) {
				if ModelHasOCRCapability(m) {
					out["mistral_ocr"] = struct{}{}
				}
				continue
			}
			out["openai_chat"] = struct{}{}
			out["openai_responses"] = struct{}{}
			out["openai_images"] = struct{}{}
			out["openai_audio_speech"] = struct{}{}
			out["openai_audio_transcriptions"] = struct{}{}
		case "xai":
			out["openai_chat"] = struct{}{}
			out["openai_responses"] = struct{}{}
			out["openai_images"] = struct{}{}
			out["openai_audio_speech"] = struct{}{}
			out["openai_audio_transcriptions"] = struct{}{}
			if ModelHasVideoCapability(m) {
				out["openai_videos"] = struct{}{}
			}
		case "inworld":
			out["openai_audio_speech"] = struct{}{}
			out["openai_audio_transcriptions"] = struct{}{}
		case "elevenlabs":
			out["openai_audio_speech"] = struct{}{}
		case "fish":
			out["openai_audio_speech"] = struct{}{}
		case KindVolcengine, KindVolcengineArk:
			out["openai_audio_speech"] = struct{}{}
		case "google", "vertexai":
			out["openai_chat"] = struct{}{}
		case "anthropic":
			out["anthropic_messages"] = struct{}{}
		case "google-native", "vertexai-native":
			out["gemini_native"] = struct{}{}
			if eff == "vertexai-native" && ModelHasVideoCapability(m) {
				out["openai_videos"] = struct{}{}
			}
		case "ltx":
			if ModelHasVideoCapability(m) {
				out["ltx_native"] = struct{}{}
			}
		case "minimax":
			if ModelHasVideoCapability(m) {
				out["minimax_video"] = struct{}{}
			}
		}
		if rtNaming && supportsRealtimeKind(eff) {
			out["openai_realtime"] = struct{}{}
		}
	}
	return out
}

var tokenUsageClientAPIs = map[string]struct{}{
	"openai_chat": {}, "openai_responses": {}, "anthropic_messages": {},
}

// modelReportsTokenUsage reports whether this logical model serves an inbound API
// that returns token usage (required for max_tpm). When client_apis is set, that
// list is authoritative so image-only OpenAI models cannot enable TPM.
func modelReportsTokenUsage(mid string, m Model, idx *Index) bool {
	if len(m.ClientAPIs) > 0 {
		for _, id := range m.ClientAPIs {
			if _, ok := tokenUsageClientAPIs[id]; ok {
				return true
			}
		}
		return false
	}
	sat := SatisfiableClientAPIs(mid, m, idx)
	for id := range tokenUsageClientAPIs {
		if _, ok := sat[id]; ok {
			return true
		}
	}
	return false
}

// ModelSpeechStreamingSupported reports whether this logical model exposes TTS streaming in GET /v1/models.
// True when routing can serve openai_audio_speech (all supported upstream kinds accept streamed speech bodies).
func ModelSpeechStreamingSupported(idx *Index, logical string, m Model) bool {
	sat := SatisfiableClientAPIs(logical, m, idx)
	_, ok := sat["openai_audio_speech"]
	return ok
}

func validateModelClientAPIs(section, mid string, m *Model, idx *Index) error {
	if len(m.ClientAPIs) == 0 {
		return nil
	}
	if section == "embedding_models" {
		return fmt.Errorf("%s[%q]: client_apis is only allowed on models, not embedding_models", section, mid)
	}
	seen := make(map[string]struct{})
	var norm []string
	for _, raw := range m.ClientAPIs {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id == "" {
			continue
		}
		if _, ok := allowedModelClientAPIs[id]; !ok {
			return fmt.Errorf("%s[%q]: invalid client_apis value %q (want openai_chat, openai_responses, openai_images, openai_audio_speech, openai_audio_transcriptions, gemini_native, anthropic_messages, openai_realtime, openai_videos, ltx_native, minimax_video, mistral_ocr)", section, mid, raw)
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		norm = append(norm, id)
	}
	if len(norm) == 0 {
		m.ClientAPIs = nil
		return nil
	}
	sort.Strings(norm)
	m.ClientAPIs = norm

	sat := SatisfiableClientAPIs(mid, *m, idx)
	for _, id := range m.ClientAPIs {
		if _, ok := sat[id]; !ok {
			return fmt.Errorf("%s[%q]: client_apis include %q but no routing.accounts entry can serve that inbound API", section, mid, id)
		}
	}
	return nil
}

package api

import (
	"sort"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/router"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/upstream"
)

// inboundClientAPIRef describes an inbound router API shape clients can use for a logical model.
type inboundClientAPIRef struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

var inboundChatAPIOrder = []string{
	"openai_chat",
	"openai_responses",
	"openai_images",
	"openai_videos",
	"ltx_native",
	"minimax_video",
	"mistral_ocr",
	"openai_audio_transcriptions",
	"openai_audio_speech",
	"anthropic_messages",
	"gemini_native",
	"openai_realtime",
}

var inboundEmbeddingAPIOrder = []string{
	"openai_embeddings",
	"openai_embeddings_vertex",
}

func sortInboundRefs(refs []inboundClientAPIRef, order []string) {
	rank := make(map[string]int, len(order))
	for i, id := range order {
		rank[id] = i
	}
	sort.Slice(refs, func(i, j int) bool {
		ri, okI := rank[refs[i].ID]
		rj, okJ := rank[refs[j].ID]
		if okI && okJ && ri != rj {
			return ri < rj
		}
		if okI != okJ {
			return okI // ordered ids before unknown
		}
		return refs[i].ID < refs[j].ID
	})
}

func inboundClientAPIsForChatModel(idx *config.Index, logical string, m config.Model) []inboundClientAPIRef {
	if len(m.ClientAPIs) > 0 {
		byID := inboundChatRefsFromDeclaredClientAPIs(logical, m, idx)
		out := make([]inboundClientAPIRef, 0, len(byID))
		for _, id := range m.ClientAPIs {
			if ref, ok := byID[id]; ok {
				out = append(out, ref)
			}
		}
		sortInboundRefs(out, inboundChatAPIOrder)
		return out
	}

	seenKind := make(map[string]struct{})
	for _, a := range m.Routing.Accounts {
		rp, ok := idx.Providers[a.Provider]
		if !ok {
			continue
		}
		eff := config.EffectiveKind(rp.Provider, a)
		seenKind[eff] = struct{}{}
	}

	byID := make(map[string]inboundClientAPIRef)

	for k := range seenKind {
		switch k {
		case "openai":
			byID["openai_chat"] = inboundClientAPIRef{
				ID:    "openai_chat",
				Label: "OpenAI-compatible chat · POST /v1/chat/completions",
			}
			byID["openai_responses"] = inboundClientAPIRef{
				ID:    "openai_responses",
				Label: "OpenAI Responses · POST /v1/responses",
			}
			byID["openai_images"] = inboundClientAPIRef{
				ID:    "openai_images",
				Label: "OpenAI Images · POST /v1/images/generations (/images alias), multipart POST /v1/images/edits (/images/edits alias)",
			}
			byID["openai_audio_speech"] = inboundClientAPIRef{
				ID:    "openai_audio_speech",
				Label: "OpenAI audio speech (TTS) · POST /v1/audio/speech",
			}
		case "google", "vertexai":
			byID["openai_chat"] = inboundClientAPIRef{
				ID:    "openai_chat",
				Label: "OpenAI-compatible chat · POST /v1/chat/completions",
			}
		case "anthropic":
			byID["anthropic_messages"] = inboundClientAPIRef{
				ID:    "anthropic_messages",
				Label: "Anthropic Messages · POST /v1/messages",
			}
		case "google-native", "vertexai-native":
			byID["gemini_native"] = inboundClientAPIRef{
				ID:    "gemini_native",
				Label: "Gemini native · POST /v1beta/models/{id}:generateContent (or :streamGenerateContent)",
			}
			if k == "vertexai-native" && router.ModelHasCapability(idx, logical, router.CapabilityVideo) {
				byID["openai_videos"] = inboundClientAPIRef{
					ID:    "openai_videos",
					Label: "OpenAI Videos · POST /v1/videos (Vertex Veo LRO)",
				}
			}
		case "ltx":
			if router.ModelHasCapability(idx, logical, router.CapabilityVideo) {
				byID["ltx_native"] = inboundClientAPIRef{
					ID:    "ltx_native",
					Label: "LTX native · POST /v1/native/ltx/{text-to-video|image-to-video|audio-to-video|extend|retake}",
				}
			}
		case "minimax":
			if router.ModelHasCapability(idx, logical, router.CapabilityVideo) {
				byID["minimax_video"] = inboundClientAPIRef{
					ID:    "minimax_video",
					Label: "MiniMax H3 v2 · POST /v2/video_generation",
				}
			}
		}
	}

	hasRealtimeCap := false
	for _, c := range router.ModelCapabilities(idx, logical) {
		if c == router.CapabilityRealtime {
			hasRealtimeCap = true
			break
		}
	}
	if hasRealtimeCap {
		for _, a := range m.Routing.Accounts {
			rp, ok := idx.Providers[a.Provider]
			if !ok {
				continue
			}
			eff := config.EffectiveKind(rp.Provider, a)
			if upstream.SupportsRealtime(eff) {
				byID["openai_realtime"] = inboundClientAPIRef{
					ID:    "openai_realtime",
					Label: "Realtime · GET /v1/realtime (WebSocket)",
				}
				break
			}
		}
	}

	out := make([]inboundClientAPIRef, 0, len(byID))
	for _, ref := range byID {
		out = append(out, ref)
	}
	sortInboundRefs(out, inboundChatAPIOrder)
	return out
}

func inboundChatRefsFromDeclaredClientAPIs(logical string, m config.Model, idx *config.Index) map[string]inboundClientAPIRef {
	byID := make(map[string]inboundClientAPIRef)
	hasRealtimeCap := false
	for _, c := range router.ModelCapabilities(idx, logical) {
		if c == router.CapabilityRealtime {
			hasRealtimeCap = true
			break
		}
	}
	for _, id := range m.ClientAPIs {
		switch id {
		case "openai_chat":
			byID[id] = inboundClientAPIRef{
				ID:    "openai_chat",
				Label: "OpenAI-compatible chat · POST /v1/chat/completions",
			}
		case "openai_responses":
			byID[id] = inboundClientAPIRef{
				ID:    "openai_responses",
				Label: "OpenAI Responses · POST /v1/responses",
			}
		case "openai_images":
			byID[id] = inboundClientAPIRef{
				ID:    "openai_images",
				Label: "OpenAI Images · POST /v1/images/generations (/images alias), multipart POST /v1/images/edits (/images/edits alias)",
			}
		case "openai_audio_transcriptions":
			byID[id] = inboundClientAPIRef{
				ID:    "openai_audio_transcriptions",
				Label: "OpenAI audio transcriptions (STT) · POST /v1/audio/transcriptions",
			}
		case "openai_audio_speech":
			byID[id] = inboundClientAPIRef{
				ID:    "openai_audio_speech",
				Label: "OpenAI audio speech (TTS) · POST /v1/audio/speech",
			}
		case "gemini_native":
			byID[id] = inboundClientAPIRef{
				ID:    "gemini_native",
				Label: "Gemini native · POST /v1beta/models/{id}:generateContent (or :streamGenerateContent)",
			}
		case "openai_videos":
			if router.ModelHasCapability(idx, logical, router.CapabilityVideo) {
				byID[id] = inboundClientAPIRef{
					ID:    "openai_videos",
					Label: "OpenAI Videos · POST /v1/videos (Vertex Veo LRO)",
				}
			}
		case "ltx_native":
			if router.ModelHasCapability(idx, logical, router.CapabilityVideo) {
				byID[id] = inboundClientAPIRef{
					ID:    "ltx_native",
					Label: "LTX native · POST /v1/native/ltx/{text-to-video|image-to-video|audio-to-video|extend|retake}",
				}
			}
		case "minimax_video":
			if router.ModelHasCapability(idx, logical, router.CapabilityVideo) {
				byID[id] = inboundClientAPIRef{
					ID:    "minimax_video",
					Label: "MiniMax H3 v2 · POST /v2/video_generation",
				}
			}
		case "mistral_ocr":
			if router.ModelHasCapability(idx, logical, router.CapabilityOCR) {
				byID[id] = inboundClientAPIRef{
					ID:    "mistral_ocr",
					Label: "Mistral OCR · POST /v1/ocr (Azure Document AI; image/PDF base64 in JSON)",
				}
			}
		case "anthropic_messages":
			byID[id] = inboundClientAPIRef{
				ID:    "anthropic_messages",
				Label: "Anthropic Messages · POST /v1/messages",
			}
		case "openai_realtime":
			if hasRealtimeCap {
				byID[id] = inboundClientAPIRef{
					ID:    "openai_realtime",
					Label: "Realtime · GET /v1/realtime (WebSocket)",
				}
			}
		}
	}
	return byID
}

func inboundClientAPIsForEmbeddingModel(idx *config.Index, m config.Model) []inboundClientAPIRef {
	seen := make(map[string]struct{})
	for _, a := range m.Routing.Accounts {
		rp, ok := idx.Providers[a.Provider]
		if !ok {
			continue
		}
		eff := config.EffectiveKind(rp.Provider, a)
		seen[eff] = struct{}{}
	}

	byID := make(map[string]inboundClientAPIRef)
	if _, ok := seen["openai"]; ok {
		byID["openai_embeddings"] = inboundClientAPIRef{
			ID:    "openai_embeddings",
			Label: "OpenAI · POST /v1/embeddings (direct upstream)",
		}
	}
	if _, ok := seen["vertexai-native"]; ok {
		byID["openai_embeddings_vertex"] = inboundClientAPIRef{
			ID:    "openai_embeddings_vertex",
			Label: "OpenAI-shaped · POST /v1/embeddings (router → Vertex :predict)",
		}
	}

	out := make([]inboundClientAPIRef, 0, len(byID))
	for _, ref := range byID {
		out = append(out, ref)
	}
	sortInboundRefs(out, inboundEmbeddingAPIOrder)
	return out
}

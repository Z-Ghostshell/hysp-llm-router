package upstream

import (
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// KindSupportsChatCompletions reports whether ForwardChatCompletion can be used with this upstream kind.
func KindSupportsChatCompletions(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "openai", "xai", "google", "vertexai":
		return true
	default:
		return false
	}
}

// KindSupportsOpenAIResponses reports whether ForwardResponses can be used with this upstream kind.
// Only OpenAI-compatible vendors (openai, xai) are supported (not google/vertexai OpenAI-compat chat).
func KindSupportsOpenAIResponses(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "openai", "xai":
		return true
	default:
		return false
	}
}

// KindSupportsOpenAIImages reports whether ForwardImagesGenerations can be used.
func KindSupportsOpenAIImages(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "openai", "xai":
		return true
	default:
		return false
	}
}

// KindSupportsOpenAIAudioSpeech reports whether inbound OpenAI-shaped audio routes can be served (openai passthrough or inworld adapter).
func KindSupportsOpenAIAudioSpeech(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "openai", "inworld", "xai", "elevenlabs", "fish",
		config.KindVolcengine, config.KindVolcengineArk:
		return true
	default:
		return false
	}
}

// KindSupportsOpenAIAudioTranscriptions reports whether inbound OpenAI-shaped STT can be served.
func KindSupportsOpenAIAudioTranscriptions(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "openai", "inworld", "xai":
		return true
	default:
		return false
	}
}

// KindSupportsGeminiGenerateContent reports whether ForwardGemini* can be used with this upstream kind.
func KindSupportsGeminiGenerateContent(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "google-native", "vertexai-native":
		return true
	default:
		return false
	}
}

// KindSupportsAnthropicMessages reports whether ForwardMessages can be used with this upstream kind.
func KindSupportsAnthropicMessages(kind string) bool {
	return strings.ToLower(strings.TrimSpace(kind)) == "anthropic"
}

// KindSupportsEmbeddings reports whether ForwardEmbeddings can be used with this upstream kind.
func KindSupportsEmbeddings(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "openai", "vertexai-native":
		return true
	default:
		return false
	}
}

// KindSupportsVertexPredictLRO reports whether Vertex predictLongRunning / fetchPredictOperation can be used.
func KindSupportsVertexPredictLRO(kind string) bool {
	return strings.ToLower(strings.TrimSpace(kind)) == "vertexai-native"
}

// KindSupportsLTX reports whether ForwardLTX can be used (Lightricks api.ltx.video).
func KindSupportsLTX(kind string) bool {
	return strings.ToLower(strings.TrimSpace(kind)) == "ltx"
}

// KindSupportsMiniMax reports whether ForwardMiniMax can be used (local h3-api or MiniMax v2).
func KindSupportsMiniMax(kind string) bool {
	return strings.ToLower(strings.TrimSpace(kind)) == "minimax"
}

// KindSupportsXAIVideo reports whether xAI /v1/videos/* async video can be used.
func KindSupportsXAIVideo(kind string) bool {
	return strings.ToLower(strings.TrimSpace(kind)) == "xai"
}

// KindSupportsMistralOCR reports whether the provider can serve POST /v1/ocr (Azure Mistral Document AI).
func KindSupportsMistralOCR(p config.ResolvedProvider, kind string) bool {
	if strings.ToLower(strings.TrimSpace(kind)) != "openai" {
		return false
	}
	return config.ProviderIsMistralOCREndpoint(p.Provider)
}

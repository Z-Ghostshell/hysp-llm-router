package usage

import (
	"fmt"
	"strings"
)

// Modality groups usage records for admin dashboards.
type Modality string

const (
	ModalityLM    Modality = "lm"
	ModalityTTS   Modality = "tts"
	ModalityImage Modality = "image"
	ModalityVideo Modality = "video"
)

// UnitKind describes the primary units column for a record.
type UnitKind string

const (
	UnitKindTokens     UnitKind = "tokens"
	UnitKindCharacters UnitKind = "characters"
	UnitKindImages     UnitKind = "images"
	UnitKindVideos     UnitKind = "videos"
)

const (
	EndpointAudioSpeech Endpoint = "audio_speech"
	EndpointImages      Endpoint = "images"
	EndpointImagesEdits Endpoint = "images_edits"
	EndpointVideos      Endpoint = "videos"
)

// ModalityForEndpoint maps a fine-grained endpoint to its dashboard modality.
func ModalityForEndpoint(ep Endpoint) Modality {
	switch ep {
	case EndpointChat, EndpointResponses, EndpointMessages:
		return ModalityLM
	case EndpointAudioSpeech:
		return ModalityTTS
	case EndpointImages, EndpointImagesEdits:
		return ModalityImage
	case EndpointVideos:
		return ModalityVideo
	default:
		return ModalityLM
	}
}

// UnitKindForEndpoint returns the primary unit kind for an endpoint.
func UnitKindForEndpoint(ep Endpoint) UnitKind {
	switch ep {
	case EndpointChat, EndpointResponses, EndpointMessages:
		return UnitKindTokens
	case EndpointAudioSpeech:
		return UnitKindCharacters
	case EndpointImages, EndpointImagesEdits:
		return UnitKindImages
	case EndpointVideos:
		return UnitKindVideos
	default:
		return UnitKindTokens
	}
}

// ParseModalityFilter validates an optional modality query param. Empty defaults to lm.
func ParseModalityFilter(s string) (Modality, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return ModalityLM, nil
	}
	switch Modality(s) {
	case ModalityLM, ModalityTTS, ModalityImage, ModalityVideo:
		return Modality(s), nil
	default:
		return "", fmt.Errorf("invalid modality %q (want lm, tts, image, or video)", s)
	}
}

// AllowedEndpointsForModality returns endpoints valid for the modality filter.
func AllowedEndpointsForModality(m Modality) []Endpoint {
	switch m {
	case ModalityLM:
		return []Endpoint{EndpointChat, EndpointResponses, EndpointMessages}
	case ModalityTTS:
		return []Endpoint{EndpointAudioSpeech}
	case ModalityImage:
		return []Endpoint{EndpointImages, EndpointImagesEdits}
	case ModalityVideo:
		return []Endpoint{EndpointVideos}
	default:
		return nil
	}
}

// EndpointAllowedForModality reports whether endpoint is valid under modality.
func EndpointAllowedForModality(m Modality, ep Endpoint) bool {
	for _, allowed := range AllowedEndpointsForModality(m) {
		if allowed == ep {
			return true
		}
	}
	return false
}

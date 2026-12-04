package upstream

import (
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func TestVoiceProviderFor_registry(t *testing.T) {
	for _, vendor := range []string{
		config.VoiceVendorInworld,
		config.VoiceVendorElevenLabs,
		config.VoiceVendorFish,
	} {
		if _, ok := VoiceProviderFor(vendor); !ok {
			t.Errorf("expected provider registered for %q", vendor)
		}
	}
	if _, ok := VoiceProviderFor("nope"); ok {
		t.Error("unexpected provider for unknown vendor")
	}
}

func TestVoiceProviderCapabilities(t *testing.T) {
	// Fish is the only handle-less design vendor; ElevenLabs is the only one with
	// professional cloning. Guard those distinguishing traits.
	fish, _ := VoiceProviderFor(config.VoiceVendorFish)
	if !fish.Capabilities().HandleLessDesign {
		t.Error("fish should be handle-less design")
	}
	el, _ := VoiceProviderFor(config.VoiceVendorElevenLabs)
	if !el.Capabilities().ProfessionalClone {
		t.Error("elevenlabs should support professional clone")
	}
	if el.Capabilities().HandleLessDesign {
		t.Error("elevenlabs design is handle-based")
	}
	iw, _ := VoiceProviderFor(config.VoiceVendorInworld)
	if !iw.Capabilities().Design || iw.Capabilities().ProfessionalClone {
		t.Error("inworld: design yes, professional clone no")
	}
}

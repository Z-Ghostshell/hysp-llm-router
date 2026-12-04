package usage

import "testing"

func TestParseModalityFilter(t *testing.T) {
	m, err := ParseModalityFilter("")
	if err != nil || m != ModalityLM {
		t.Fatalf("default: %q %v", m, err)
	}
	m, err = ParseModalityFilter("tts")
	if err != nil || m != ModalityTTS {
		t.Fatalf("tts: %q %v", m, err)
	}
	_, err = ParseModalityFilter("bogus")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestModalityForEndpoint(t *testing.T) {
	if ModalityForEndpoint(EndpointAudioSpeech) != ModalityTTS {
		t.Fatal("audio_speech")
	}
	if ModalityForEndpoint(EndpointImagesEdits) != ModalityImage {
		t.Fatal("images_edits")
	}
	if UnitKindForEndpoint(EndpointVideos) != UnitKindVideos {
		t.Fatal("videos unit kind")
	}
}

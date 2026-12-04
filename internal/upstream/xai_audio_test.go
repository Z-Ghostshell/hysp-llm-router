package upstream

import (
	"strings"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func TestOpenAIResponseFormatToXAICodec(t *testing.T) {
	if g := openAIResponseFormatToXAICodec(""); g != "mp3" {
		t.Fatalf("empty: %q", g)
	}
	if g := openAIResponseFormatToXAICodec("WAV"); g != "wav" {
		t.Fatalf("wav: %q", g)
	}
	if g := openAIResponseFormatToXAICodec("flac"); g != "mp3" {
		t.Fatalf("flac maps to mp3: %q", g)
	}
}

func TestSplitXAITextDeltas(t *testing.T) {
	if len(splitXAITextDeltas("hello")) != 1 {
		t.Fatal("short text")
	}
	s := strings.Repeat("a", xaiTTSMaxTextDeltaRunes+1)
	chunks := splitXAITextDeltas(s)
	if len(chunks) != 2 {
		t.Fatalf("want 2 chunks, got %d", len(chunks))
	}
	if len([]rune(chunks[0])) != xaiTTSMaxTextDeltaRunes || len([]rune(chunks[1])) != 1 {
		t.Fatalf("rune split wrong: %d, %d", len([]rune(chunks[0])), len([]rune(chunks[1])))
	}
}

func TestXaiTTSWebSocketEndpoint(t *testing.T) {
	p := config.ResolvedProvider{
		Provider: config.Provider{
			Kind:    "xai",
			BaseURL: "https://api.x.ai/v1",
		},
	}
	u, err := xaiTTSWebSocketEndpoint(p, "eve", "mp3", "en")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(u, "wss://") {
		t.Fatalf("want wss: %q", u)
	}
	if !strings.Contains(u, "voice=eve") || !strings.Contains(u, "language=en") || !strings.Contains(u, "codec=mp3") {
		t.Fatalf("query: %q", u)
	}
}

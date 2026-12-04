package router

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func testIdx(t *testing.T, yaml string) *config.Index {
	t.Helper()
	t.Setenv("K", "secret")
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	_, idx, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return idx
}

func TestModelCapabilities_fromYAML_chat(t *testing.T) {
	idx := testIdx(t, `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  "gpt-5.4-mini":
    upstream_model: gpt-5.4-mini
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`)
	caps := ModelCapabilities(idx, "gpt-5.4-mini")
	if len(caps) != 1 || caps[0] != CapabilityChat {
		t.Fatalf("got %#v want [chat]", caps)
	}
}

func TestModelCapabilities_fromYAML_realtime(t *testing.T) {
	idx := testIdx(t, `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  "gpt-realtime-1.5":
    upstream_model: gpt-realtime-1.5
    capabilities: [realtime]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`)
	caps := ModelCapabilities(idx, "gpt-realtime-1.5")
	if len(caps) != 1 || caps[0] != CapabilityRealtime {
		t.Fatalf("got %#v want [realtime]", caps)
	}
}

func TestModelCapabilities_vertexGeminiLive(t *testing.T) {
	idx := testIdx(t, `
server:
  listen: ":0"
providers:
  - id: vx
    kind: vertexai-native
    location: us-central1
    api_key_env: K
models:
  "gemini-live-2.5-flash-native-audio":
    upstream_model: gemini-live-2.5-flash-native-audio
    capabilities: [realtime]
    routing:
      strategy: round_robin
      accounts:
        - provider: vx
`)
	caps := ModelCapabilities(idx, "gemini-live-2.5-flash-native-audio")
	if len(caps) != 1 || caps[0] != CapabilityRealtime {
		t.Fatalf("got %#v want [realtime]", caps)
	}
}

func TestModelCapabilities_chatAndRealtime(t *testing.T) {
	idx := testIdx(t, `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  "gpt-realtime-1.5":
    upstream_model: gpt-realtime-1.5
    capabilities: [chat, realtime]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`)
	caps := ModelCapabilities(idx, "gpt-realtime-1.5")
	if len(caps) != 2 || caps[0] != CapabilityChat || caps[1] != CapabilityRealtime {
		t.Fatalf("got %#v want [chat realtime]", caps)
	}
}

func TestModelCapabilities_yamlOverride_customLogicalId(t *testing.T) {
	idx := testIdx(t, `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  my-voice:
    upstream_model: gpt-realtime-1.5
    capabilities: [realtime]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`)
	caps := ModelCapabilities(idx, "my-voice")
	if len(caps) != 1 || caps[0] != CapabilityRealtime {
		t.Fatalf("got %#v want [realtime]", caps)
	}
}

func TestModelCapabilities_yaml_chatOnlyOnRealtimeName(t *testing.T) {
	idx := testIdx(t, `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  "gpt-realtime-1.5":
    upstream_model: gpt-realtime-1.5
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`)
	caps := ModelCapabilities(idx, "gpt-realtime-1.5")
	if len(caps) != 1 || caps[0] != CapabilityChat {
		t.Fatalf("got %#v want [chat]", caps)
	}
}

func TestModelCapabilities_chatAndImage(t *testing.T) {
	idx := testIdx(t, `
server:
  listen: ":0"
providers:
  - id: vx
    kind: vertexai-native
    api_key_env: K
models:
  "gemini-3.1-flash-image":
    capabilities: [chat, image]
    routing:
      strategy: round_robin
      accounts:
        - provider: vx
`)
	caps := ModelCapabilities(idx, "gemini-3.1-flash-image")
	if len(caps) != 2 || caps[0] != CapabilityChat || caps[1] != CapabilityImage {
		t.Fatalf("got %#v want [chat image]", caps)
	}
}

func TestModelCapabilities_chatAndVideo(t *testing.T) {
	idx := testIdx(t, `
server:
  listen: ":0"
providers:
  - id: vx
    kind: vertexai-native
    api_key_env: K
models:
  "veo-3.1-generate-001":
    capabilities: [chat, video]
    routing:
      strategy: round_robin
      accounts:
        - provider: vx
`)
	caps := ModelCapabilities(idx, "veo-3.1-generate-001")
	if len(caps) != 2 || caps[0] != CapabilityChat || caps[1] != CapabilityVideo {
		t.Fatalf("got %#v want [chat video]", caps)
	}
}

func TestModelCapabilities_chatAndAudio(t *testing.T) {
	idx := testIdx(t, `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  "whisper-1":
    upstream_model: whisper-1
    capabilities: [audio, chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`)
	caps := ModelCapabilities(idx, "whisper-1")
	if len(caps) != 2 || caps[0] != CapabilityAudio || caps[1] != CapabilityChat {
		t.Fatalf("got %#v want [audio chat]", caps)
	}
}

func TestModelCapabilities_embeddingLogicalModel(t *testing.T) {
	idx := testIdx(t, `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models: {}
embedding_models:
  emb-small:
    upstream_model: text-embedding-3-small
    capabilities: [embedding]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`)
	caps := ModelCapabilities(idx, "emb-small")
	if len(caps) != 1 || caps[0] != CapabilityEmbedding {
		t.Fatalf("got %#v want [embedding]", caps)
	}
}

func TestModelCapabilities_capabilityProfile(t *testing.T) {
	idx := testIdx(t, `
server:
  listen: ":0"
capability_profiles:
  p_chat_image: [chat, image]
providers:
  - id: vx
    kind: vertexai-native
    api_key_env: K
models:
  gem-img:
    capabilities_profile: p_chat_image
    routing:
      strategy: round_robin
      accounts:
        - provider: vx
`)
	caps := ModelCapabilities(idx, "gem-img")
	if len(caps) != 2 || caps[0] != CapabilityChat || caps[1] != CapabilityImage {
		t.Fatalf("got %#v want [chat image]", caps)
	}
}

func TestModelCapabilities_unknownModel(t *testing.T) {
	idx := testIdx(t, `
server:
  listen: ":0"
providers:
  - id: oa
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: K
models:
  x:
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: oa
`)
	if ModelCapabilities(idx, "nope") != nil {
		t.Fatal("expected nil")
	}
}

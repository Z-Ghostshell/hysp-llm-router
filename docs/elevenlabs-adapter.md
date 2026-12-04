# ElevenLabs audio adapter (scaffold)

This note describes how **hysp-llm-router** will expose **OpenAI-shaped** TTS to clients while routing to **[ElevenLabs](https://elevenlabs.io/docs/api-reference/introduction)** when the resolved upstream kind is **`elevenlabs`**.

For the broader router design, see [`design.md`](design.md). For implemented audio adapters, see [`inworld-audio-adapter.md`](inworld-audio-adapter.md) and [`xai-adapter.md`](xai-adapter.md).

---

## Current status

**Implemented.** **`POST /v1/audio/speech`** maps OpenAI TTS to ElevenLabs `POST /v1/text-to-speech/{voice_id}` (see [`elevenlabs_audio.go`](../internal/upstream/elevenlabs_audio.go)). Voice management (clone via IVC, design, save, delete, status polling) lives in [`elevenlabs_voice_mgmt.go`](../internal/upstream/elevenlabs_voice_mgmt.go) and is dispatched through the `VoiceProvider` interface. Professional Voice Cloning (PVC) is advertised via capabilities but not yet wired end-to-end.

---

## When it applies

- The **`providers`** entry uses **`kind: elevenlabs`**.
- **`routing.accounts`** references that provider.
- Logical **`model`** ids come from **`models`** in YAML (rewritten to **`upstream_model`** before upstream calls, same as other routed endpoints).

---

## Provider configuration

```yaml
providers:
  - id: elevenlabs_default
    kind: elevenlabs
    api_key_env: ELEVENLABS_API_KEY
    # auth_header defaults to xi-api-key for kind: elevenlabs
    # base_url defaults to https://api.elevenlabs.io when omitted

models:
  elevenlabs-tts:
    upstream_model: eleven_multilingual_v2   # becomes ElevenLabs model_id
    capabilities_profile: openai_audio
    client_apis: [openai_audio_speech]
    speech_voices_profile: openai_tts_standard   # static catalog until dynamic list adapter
    routing:
      strategy: round_robin
      accounts:
        - provider: elevenlabs_default
```

- **`auth_header`**: **`xi-api-key`** is the default for **`kind: elevenlabs`**. The router sends **`xi-api-key: <key>`** from **`api_key_env`**.
- **`base_url`**: Defaults to **`https://api.elevenlabs.io`** when empty.

---

## Inbound route (planned)

| Router route | Planned upstream |
|--------------|------------------|
| **`POST /v1/audio/speech`** | **`POST {base}/v1/text-to-speech/{voice_id}`** with JSON **`text`**, **`model_id`**, optional output format query params |

### Planned OpenAI → ElevenLabs mapping

| OpenAI field | ElevenLabs usage (planned) |
|--------------|----------------------------|
| **`model`** | Rewritten to **`upstream_model`** → **`model_id`** |
| **`input`** (or **`text`**) | **`text`** |
| **`voice`** | Path **`voice_id`** |
| **`response_format`** | Query **`output_format`** (e.g. mp3, pcm, opus) |
| **`speed`** | **`voice_settings`** / speaking rate when supported |
| **`stream: true`** | **`POST …/stream`** or streaming endpoint per ElevenLabs docs |

Response: raw audio bytes with appropriate **`Content-Type`**.

---

## Voice catalog

Not implemented in this scaffold. Later options:

- Static **`speech_voices`** / **`speech_voices_profile`** in YAML (works today for catalog listing only).
- Dynamic adapter proxying **`GET {base}/v1/voices`** (future work).

---

## Implementation entry points

- TTS forward stub: [`internal/upstream/elevenlabs_audio.go`](../internal/upstream/elevenlabs_audio.go) (`ForwardElevenLabsSpeech`)
- Kind registration: [`internal/config/kind.go`](../internal/config/kind.go), [`internal/config/config.go`](../internal/config/config.go)
- Routing: [`internal/router/engine.go`](../internal/router/engine.go) (`RouteAudioSpeech`)

---

## Official ElevenLabs documentation

| What you need | Documentation |
|---------------|----------------|
| TTS (single response) | [Create speech](https://elevenlabs.io/docs/api-reference/text-to-speech/convert) |
| TTS (streaming) | [Streaming text to speech](https://elevenlabs.io/docs/eleven-api/guides/how-to/text-to-speech/streaming) |
| Voice catalog | [List voices](https://elevenlabs.io/docs/api-reference/voices/search) |
| Auth | [Authentication](https://elevenlabs.io/docs/api-reference/authentication) (`xi-api-key` header) |

Treat ElevenLabs docs as authoritative when implementing the adapter.

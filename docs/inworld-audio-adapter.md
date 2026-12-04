# Inworld audio adapter

This note describes how **hysp-llm-router** exposes **OpenAI-shaped** speech endpoints while routing traffic to **Inworld** HTTP APIs when the resolved upstream kind is **`inworld`**.

For the broader router design (routing pools, fallbacks, auth), see [`design.md`](design.md).

---

## Official Inworld documentation (source of truth)

**Treat Inworld’s own docs as authoritative** for request/response shapes, authentication, enums, and which **`modelId`** values are valid. This file only explains how the router maps OpenAI-shaped calls to those APIs.

| What you need | Documentation |
|---------------|----------------|
| **Model IDs** (TTS families, deprecation, capabilities) | **[Models](https://docs.inworld.ai/models)** — start here when choosing or migrating **`model`** / **`upstream_model`**. |
| TTS (single response) | [Synthesize speech](https://docs.inworld.ai/api-reference/ttsAPI/texttospeech/synthesize-speech) |
| TTS (streaming) | [Synthesize speech stream](https://docs.inworld.ai/api-reference/ttsAPI/texttospeech/synthesize-speech-stream) |
| STT (batch transcribe) | [Transcribe audio](https://docs.inworld.ai/api-reference/sttAPI/speechtotext/transcribe) |
| Voice catalog | [List voices in a workspace](https://docs.inworld.ai/api-reference/voiceAPI/voiceservice/list-voices) |

The router calls paths under your provider’s **`base_url`** (default **`https://api.inworld.ai`**) that align with these APIs; if anything here disagrees with Inworld’s docs, **the docs win**.

---

## When it applies

Audio requests use the adapter only when **target resolution** picks an account whose **effective kind** is **`inworld`**:

- The **`providers`** entry uses **`kind: inworld`**.
- **`routing.accounts`** references that provider.

The router still parses **`model`** as a **logical id** under **`models`** in YAML. Before calling Inworld, it rewrites **`model`** in the outbound payload to **`upstream_model`** (or per-account **`upstream_model`** when set), same as other routed endpoints.

Implementation entry points:

- TTS/STT forwarding: [`internal/upstream/forward.go`](../internal/upstream/forward.go) (`ForwardAudioSpeech`, `ForwardAudioTranscription`).
- Inworld-specific translation: [`internal/upstream/inworld_audio.go`](../internal/upstream/inworld_audio.go).
- Voice list proxy: [`internal/upstream/inworld_voices.go`](../internal/upstream/inworld_voices.go).
- Router rewrite + retries: [`internal/router/engine.go`](../internal/router/engine.go) (`RouteAudioSpeech`, `RouteAudioTranscription`).

---

## Provider configuration

Minimal pattern:

```yaml
providers:
  - id: inworld_prod
    kind: inworld
    api_key_env: INWORLD_BASIC_CREDENTIAL   # value must match Inworld Basic auth expectations
    # auth_header defaults to basic for kind: inworld
    # base_url defaults to https://api.inworld.ai when omitted
```

- **`auth_header`**: **`basic`** is the default for **`kind: inworld`**. The router sends **`Authorization: Basic <credential>`** using the resolved secret from **`api_key_env`** (or inline key fields per your provider schema).
- **`base_url`**: Defaults to **`https://api.inworld.ai`** when empty. Provider **`query`** (if configured) is merged into upstream URLs.

Credential handling matches other adapters: [`applyProviderHTTPAuth`](../internal/upstream/inworld_audio.go) (`basic`, **`api-key`**, or **`bearer`**).

---

## Inbound routes

| Router route | Behavior with **`kind: inworld`** |
|--------------|-----------------------------------|
| **`POST /v1/audio/speech`** | JSON body adapted to **`POST {base}/tts/v1/voice`** (default) or **`POST {base}/tts/v1/voice:stream`** when **`stream: true`**. Response is **raw audio bytes** with an appropriate **`Content-Type`** (see below). |
| **`POST /v1/audio/transcriptions`** | **`multipart/form-data`** adapted to **`POST {base}/stt/v1/transcribe`** JSON. Response is OpenAI-like **`{"text":"..."}`** or **`text/plain`** when **`response_format=text`**. |
| **`GET /v1/audio/voices?model=<logical>`** | See **Voice catalogs** (static YAML vs dynamic Inworld list). |

Same optional **router API key** requirements as **`GET /v1/models`** apply when **`router.api_key_env`** is set.

---

## Text-to-speech (TTS)

### Request mapping (OpenAI → Inworld)

The client sends OpenAI **`/v1/audio/speech`** JSON. Fields used by the adapter:

| OpenAI field | Inworld usage |
|--------------|----------------|
| **`model`** | Rewritten to **`upstream_model`** (or account override) before send; becomes Inworld **`modelId`**. |
| **`input`** (preferred) or **`text`** | Inworld **`text`**. |
| **`voice`** | Inworld **`voiceId`**. |
| **`response_format`** | Maps to Inworld **`audioConfig.audioEncoding`** (see below). |
| **`speed`** | Mapped to **`audioConfig.speakingRate`** (clamped roughly to **0.5–1.5**). |
| **`stream: true`** | Call Inworld **[Synthesize speech (stream)](https://docs.inworld.ai/api-reference/ttsAPI/texttospeech/synthesize-speech-stream)** at **`POST {base}/tts/v1/voice:stream`**. The router reads a **stream of JSON** messages, decodes each **`result.audioContent`** (base64), and writes **concatenated raw audio** to the client (same wire shape as non-streaming TTS: one audio body, streaming via HTTP chunking). Messages with **empty** `audioContent` (e.g. timestamp metadata) are skipped. A non-empty top-level **`error`** in a stream message fails the response. **Encoding:** streaming is supported for **`mp3`**, **`opus`**, **`wav`**, and **`flac`** (OpenAI `response_format` / Inworld `audioEncoding`); **`pcm`**, **LINEAR16**, etc. return **400** for streaming until a safe concat strategy exists. |

### Audio formats

Rough mapping from OpenAI **`response_format`** to Inworld **`audioEncoding`**:

| OpenAI `response_format` | Inworld encoding |
|--------------------------|----------------|
| **`mp3`** or empty | **`MP3`** |
| **`opus`** | **`OGG_OPUS`** |
| **`wav`** | **`WAV`** |
| **`pcm`** | **`PCM`** |
| **`flac`** | **`FLAC`** |
| **`aac`** | **`MP3`** (fallback) |
| Other | **`MP3`** (fallback) |

The Inworld response JSON’s **`audioContent`** (base64) is decoded and returned as the HTTP body with **`Content-Type`** derived from that encoding (for example **`audio/mpeg`** for MP3).

Upstream HTTP errors are passed through when possible so status codes and bodies stay close to Inworld’s responses.

---

## Speech-to-text (STT)

### Request mapping

The client sends **`multipart/form-data`** like OpenAI **`/v1/audio/transcriptions`**:

- **`model`**: Logical id in the multipart body is rewritten to **`upstream_model`** (or account override) for Inworld **`transcribeConfig.modelId`**.
- **`file`**: Audio bytes are base64-encoded into Inworld **`audioData.content`**.
- **`language`**: Passed through to **`transcribeConfig.language`** when non-empty.
- **`response_format`**: Only **`json`** (default), **`text`**, or empty are supported; **`verbose_json`**, **`vtt`**, **`srt`**, etc. return **400**.

### Encoding inference

[`inferSTTAudioEncoding`](../internal/upstream/inworld_audio.go) picks **`AUTO_DETECT`** for common containers (**WAV**, **MP3**/ID3, **FLAC**, **Ogg**) when magic bytes match; otherwise it assumes **`LINEAR16`** at **16 kHz**, **mono**, for raw PCM-style payloads.

---

## Voice catalogs (`GET /v1/audio/voices`)

Clients keep using **`GET /v1/audio/voices?model=<logical>`**. Two behaviors:

### Static voices (YAML)

- Inline **`speech_voices`** list (**`id`**, **`name`**, **`description`**), or
- **`speech_voices_profile`** referencing **`speech_voice_profiles`**.

Mutually exclusive with the dynamic adapter row (validated at load time).

### Dynamic Inworld list

Declare exactly **one** row without **`id`**:

```yaml
speech_voices:
  - adapter: inworld
    languages:
      - EN_US    # optional; becomes repeated ?languages= query params on Inworld
```

At config load this normalizes into **`Model.SpeechVoicesAdapter`** / **`SpeechVoicesAdapterLanguages`** (runtime fields). The handler calls **`GET {base}/voices/v1/voices`** with the **same Basic auth** as other Inworld calls, using the **first** routing account whose effective kind is **`inworld`**.

Responses map **OpenAI-shaped** items: **`voiceId` → `id`**, **`displayName` → `name`**, **`description` → `description`**.

Failure modes:

- **502**: upstream list-voices error (network or non-2xx).
- **500**: **`adapter: inworld`** configured but **no** **`inworld`** provider appears on the model’s **`routing.accounts`** (misconfiguration).

Pools with multiple Inworld credentials: listing uses **one** account only (deterministic **first** **`inworld`** account); document this for operators.

---

## Operational limits (current behavior)

| Topic | Behavior |
|-------|-----------|
| **TTS streaming** | **`stream: true`** → **400** in this router. Inworld’s streaming API: [Synthesize speech stream](https://docs.inworld.ai/api-reference/ttsAPI/texttospeech/synthesize-speech-stream). |
| **STT formats** | **`verbose_json`**, **`vtt`**, **`srt`**, etc. → **400**. |
| **`auto` model** | Supported for TTS routing where the router already resolves **`auto`**; **not** supported for multipart transcriptions (**`auto`** rejected). |
| **Caching** | No server-side cache for **`GET /v1/audio/voices`**; clients may cache. |

---

## OpenAPI

Bundled contract for **`GET /v1/audio/voices`**, **`POST /v1/audio/speech`**, and **`POST /v1/audio/transcriptions`**: [`openapi.json`](openapi.json).

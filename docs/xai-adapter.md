# xAI adapter

This note describes how **hysp-llm-router** exposes **OpenAI-shaped** HTTP routes to clients while routing traffic to **[xAI](https://docs.x.ai/overview)** when the resolved upstream provider kind is **`xai`**.

For the broader router design (routing pools, fallbacks, auth), see [`design.md`](design.md). For Inworld-only audio translation, see [`inworld-audio-adapter.md`](inworld-audio-adapter.md).

---

## Official xAI documentation (source of truth)

**Treat xAI’s own docs as authoritative** for model IDs, pricing, limits, and JSON shapes. This file only describes how the router maps **inbound** OpenAI-style calls to **outbound** xAI HTTP APIs.

| Area | Documentation |
|------|----------------|
| Overview, base URL | [Get started with xAI](https://docs.x.ai/overview) (`https://api.x.ai/v1`) |
| Text (Responses API) | [Generate text](https://docs.x.ai/developers/model-capabilities/text/generate-text) |
| Images | [Image generation](https://docs.x.ai/developers/model-capabilities/images/generation) |
| Video | [Video generation](https://docs.x.ai/developers/model-capabilities/video/generation) |
| TTS | [Text to speech](https://docs.x.ai/developers/model-capabilities/audio/text-to-speech) |
| STT | [Speech to text](https://docs.x.ai/developers/model-capabilities/audio/speech-to-text) |

If anything here disagrees with xAI’s docs, **the docs win**.

---

## When it applies

The adapter is used when **target resolution** picks an account whose **effective kind** is **`xai`**:

- The **`providers`** entry uses **`kind: xai`**.
- **`routing.accounts`** references that provider.

Logical **`model`** ids come from **`models`** in YAML. As with **`kind: openai`**, the router rewrites inbound **`model`** to **`upstream_model`** (or per-account **`upstream_model`**) for JSON bodies where **`model`** is present (chat, responses, images, video generation). **TTS** and **STT** use the same rewrite step for consistency, but the outbound xAI TTS/STT requests do not forward an OpenAI **`model`** field to xAI (see below).

**Satisfiable inbound client APIs** for **`xai`** (for **`GET /v1/models`** / **`inbound_client_apis`** when configured): **`openai_chat`**, **`openai_responses`**, **`openai_images`**, **`openai_audio_speech`**, **`openai_audio_transcriptions`**, and **`openai_videos`** when the model row includes the **`video`** capability.

---

## Implementation entry points

| Concern | Location |
|---------|----------|
| Provider kind, **`client_apis`** satisfaction | [`internal/config/kind.go`](../internal/config/kind.go) |
| **`kind: xai`**, default **`base_url`** | [`internal/config/config.go`](../internal/config/config.go) (`Index`) |
| Chat / Responses / Images URL build + forward | [`internal/upstream/forward.go`](../internal/upstream/forward.go), [`internal/upstream/url.go`](../internal/upstream/url.go) |
| TTS / STT translation | [`internal/upstream/xai_audio.go`](../internal/upstream/xai_audio.go) |
| Video POST/GET to xAI | [`internal/upstream/forward.go`](../internal/upstream/forward.go) (`ForwardXAIVideoGenerations`, `ForwardXAIVideoRetrieve`), [`internal/upstream/url.go`](../internal/upstream/url.go) |
| Routing pools, retries | [`internal/router/engine.go`](../internal/router/engine.go) (`RouteChat`, `RouteResponses`, `RouteImages`, `RouteAudioSpeech`, `RouteAudioTranscription`, `RouteXAIVideoGenerations`, `RouteXAIVideoRetrieve`) |
| OpenAI-shaped **POST /v1/videos** + poll + MP4 download | [`internal/api/videos.go`](../internal/api/videos.go) |

Shared HTTP auth for upstream:

- [`applyProviderHTTPAuth`](../internal/upstream/inworld_audio.go) — for **`xai`**, **`auth_header`** defaults to **`bearer`**: **`Authorization: Bearer <key>`** from **`api_key_env`**.

---

## Provider configuration

Minimal pattern:

```yaml
providers:
  - id: xai_default
    kind: xai
    api_key_env: XAI_API_KEY
    # base_url defaults to https://api.x.ai/v1 when omitted
```

- **`base_url`**: Defaults to **`https://api.x.ai/v1`** when empty. Trailing path segments are preserved when appending resource paths (same GIS-style rules as OpenAI compat in **`url.go`**).
- **`endpoint_mode`**: Only **`openai`** is valid for **`kind: xai`** (the **`configured`** deployment style is restricted to **`kind: openai`** in config validation).
- **`query`**: Optional; merged into upstream URLs (same as other providers).

Example model rows (abbreviated; see tracked **`config.yaml`** in-repo):

```yaml
speech_voice_profiles:
  xai_tts_voices:
    - { id: eve, name: Eve }
    - { id: ara, name: Ara }
    # … rex, sal, leo (see xAI TTS docs)

models:
  xai-grok-4.3:
    upstream_model: grok-4.3
    capabilities_profile: openai_chat
    client_apis: [openai_chat, openai_responses]
    routing:
      strategy: round_robin
      accounts: [{ provider: xai_default }]

  xai-grok-imagine-image:
    upstream_model: grok-imagine-image
    capabilities_profile: openai_image
    client_apis: [openai_images]
    routing:
      strategy: round_robin
      accounts: [{ provider: xai_default }]

  xai-grok-imagine-video:
    upstream_model: grok-imagine-video
    capabilities: [video]
    client_apis: [openai_videos]
    routing:
      strategy: round_robin
      accounts: [{ provider: xai_default }]

  xai-tts:
    upstream_model: xai-tts
    capabilities_profile: openai_audio
    client_apis: [openai_audio_speech]
    speech_voices_profile: xai_tts_voices
    routing:
      strategy: round_robin
      accounts: [{ provider: xai_default }]

  xai-stt:
    upstream_model: xai-stt
    capabilities_profile: openai_transcript
    client_apis: [openai_audio_transcriptions]
    routing:
      strategy: round_robin
      accounts: [{ provider: xai_default }]
```

**Runtime env:** The API key referenced by **`api_key_env`** must be non-empty at **config load** time (same as other providers).

---

## Passthrough routes (OpenAI-compatible paths)

For **`kind: xai`**, these inbound routes forward JSON to the matching xAI path under **`base_url`** with **Bearer** auth. Request/response bodies are **not** rewritten beyond the usual **`model`** substitution.

| Inbound route | Upstream (typical) |
|---------------|--------------------|
| **`POST /v1/chat/completions`** | **`POST {base}/chat/completions`** |
| **`POST /v1/responses`** | **`POST {base}/responses`** |
| **`POST /v1/images/generations`** (**`POST /images`** legacy alias) | **`POST {base}/images/generations`** |

Streaming behaves like **`kind: openai`**: the router proxies the upstream stream. Use **xAI’s documented models** (for example **`grok-4.3`** on Responses) in YAML **`upstream_model`**.

**Not covered here:** xAI features that require **native** xAI-only paths or **multipart** image **edit** flows that are **not** OpenAI **`images.edit`** compatible (xAI documents JSON **`/v1/images/edits`** vs OpenAI multipart). The router’s image generations handlers (**`/v1/images/generations`** and **`/images`**) forward **generation** requests only.

---

## Text-to-speech (TTS) adapter

| Inbound | Outbound |
|---------|----------|
| **`POST /v1/audio/speech`** | **`POST {base}/tts`**, or **`wss://…/tts`** (streaming) when **`stream: true`** |

### Request mapping (OpenAI → xAI)

| OpenAI field | xAI usage |
|--------------|-----------|
| **`input`** (preferred) or **`text`** | **`text`** |
| **`voice`** | **`voice_id`** on **`POST /tts`**; **`voice`** query parameter on **`wss://…/tts`** when **`stream: true`** |
| **`model`** | Rewritten for routing consistency; **not** sent on xAI TTS JSON (xAI TTS uses **`voice_id`**, not deployment-style **`model`**) |
| **`language`** | Not read from OpenAI payload today; adapter sends **`language: en`**. Extend in code if you need **`auto`** or per-request BCP-47 codes. |
| **`stream: true`** | **WebSocket** to **`wss://{base as wss}/tts`** with query **`voice`**, **`language`** (adapter sends **`en`** today), and **`codec`** from OpenAI **`response_format`** ( **`mp3`**, **`wav`**, or **`pcm`**; **`flac`**, **`opus`**, etc. map to **`mp3`** for this API). The client sends JSON **`text.delta`** / **`text.done`**; the router decodes **`audio.delta`** (base64) and writes one concatenated audio body to the client (same HTTP response shape as non-streaming: raw bytes, **`Content-Type`** from codec). See [xAI TTS streaming](https://docs.x.ai/developers/rest-api-reference/inference/voice#text-to-speech---streaming). |
| **`response_format`** | Maps to WebSocket **`codec`**: **`wav`→`wav`**, **`pcm`→`pcm`**, default **`mp3`**. (Non-streaming path still does not set xAI **`output_format`**; defaults apply.) |

Response: **raw audio bytes** from xAI (**`Content-Type`**: non-streaming as returned by xAI; streaming uses **`audio/mpeg`**, **`audio/wav`**, or **`application/octet-stream`** for **`pcm`** from the chosen codec).

---

## Speech-to-text (STT) adapter

| Inbound | Outbound |
|---------|----------|
| **`POST /v1/audio/transcriptions`** (`multipart/form-data`) | **`POST {base}/stt`** (`multipart/form-data`) |

xAI requires **`file`** to be the **last** part in the multipart form; the adapter rebuilds the form accordingly.

| OpenAI part / field | xAI usage |
|---------------------|-----------|
| **`file`** | Same bytes; filename from client part when present, else **`audio.mp3`** |
| **`language`** | **`language`** (default **`en`** when omitted) |
| **`response_format`** | **`json`** / **`text`** supported → xAI **`format=true`** for normalized text; **`verbose_json`**, **`vtt`**, **`srt`**: **400** (not implemented) |
| **`model`** | Rewritten to **`upstream_model`** in the **inbound** multipart for routing; xAI STT request does not require a model field. |

Response:

- **`response_format`** empty or **`json`**: **`{"text":"…"}`**
- **`text`**: **`text/plain`**

---

## Video (OpenAI-shaped job API)

xAI video is **asynchronous**: create returns a **`request_id`**, then clients poll until **`status`** is terminal.

| Inbound | xAI outbound |
|---------|----------------|
| **`POST /v1/videos`** | **`POST {base}/videos/generations`** |
| **`GET /v1/videos/{video_id}`** | **`GET {base}/videos/{request_id}`** ( **`request_id`** is carried inside the router-issued opaque **`video_id`** token) |
| **`GET /v1/videos/{video_id}/content`** | Same GET as above; when **`done`**, download **`video.url`** bytes and return **`video/mp4`** |

### Backend selection vs Vertex Veo

If a logical model supports **xAI** video routing (`kind: xai` plus **`video`** capability), **`POST /v1/videos`** uses the **xAI** path. **Vertex Veo** (`kind: vertexai-native` plus LRO) is used when the model does **not** resolve to xAI video but does support Vertex video. Do not combine both backends on the same logical id unless you intend **xAI to take precedence** (current rule: prefer xAI when `modelSupportsXAIVideo`).

### Body mapping (**`POST /v1/videos`**)

The router builds xAI JSON from the OpenAI-shaped create payload:

- **`model`** → xAI **`model`** (after **`upstream_model`** resolution)
- **`prompt`** → **`prompt`**
- **`seconds`** → **`duration`** (integer seconds, clamped **4–60**, default **8**)
- **`size`** → **`aspect_ratio`** (via existing **`sizeToVeoAspect`** heuristic: **`16:9`** / **`9:16`**) and a coarse **`resolution`** (**`720p`** default, **`1080p`** if the size string suggests 1080)
- **`negative_prompt`** → **`negative_prompt`** when set

### Job token (**opaque `video_id`**)

For xAI jobs, the encoded **`videoJobToken`** includes **`vendor: xai`** and **`op: <request_id>`**. Older tokens without **`vendor`** remain **Vertex LRO** jobs (`op` = operation name).

---

## Limits and operational notes

- **URLs:** xAI returns **temporary** asset URLs (images/video); clients should fetch soon after completion.
- **Moderation / errors:** Pass through upstream status and bodies when possible; video polling maps xAI **`status`** into OpenAI-style job **`status`** strings where applicable.
- **Realtime / WebSocket STT:** **`kind: xai`** does **not** enable **`GET /v1/realtime`** or xAI streaming STT; those would be separate work.

---

## Related

- [`design.md`](design.md) — endpoint matrix and YAML model schema
- [`inworld-audio-adapter.md`](inworld-audio-adapter.md) — parallel pattern for **`kind: inworld`** audio only
- [`ltx-native-api.md`](ltx-native-api.md) — native vendor subtree for Lightricks LTX (not OpenAI-shaped)

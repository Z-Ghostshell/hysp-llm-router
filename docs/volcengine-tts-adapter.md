# Volcengine (Doubao) TTS adapter

This note describes how **hysp-llm-router** exposes **OpenAI-shaped** TTS to clients while routing to **Volcengine Doubao speech synthesis** when the resolved upstream kind is **`volcengine`** or **`volcengine-ark`**.

For the broader router design, see [`design.md`](design.md). For the other audio adapters, see [`inworld-audio-adapter.md`](inworld-audio-adapter.md), [`elevenlabs-adapter.md`](elevenlabs-adapter.md), and [`xai-adapter.md`](xai-adapter.md).

---

## Current status

**Implemented.** **`POST /v1/audio/speech`** maps OpenAI TTS onto the Volcengine **v3 unidirectional (HTTP chunked)** endpoint — see [`volcengine_audio.go`](../internal/upstream/volcengine_audio.go). Both streaming and buffered responses are supported. Voice cloning (`seed-icl-2.0`) and ASR (`doubao-seed-asr-2.0`) are **not** implemented; see [Not implemented](#not-implemented).

---

## Two channels, two kinds

Volcengine ships the same TTS protocol behind two consoles with different endpoints, credentials, and billing. They are separate router kinds rather than one kind with a magic `base_url`, so the channel is visible in YAML, in **`GET /v1/models`**, and in route logs.

| Kind | Endpoint | Credential | Billing |
|------|----------|------------|---------|
| **`volcengine`** | `https://openspeech.bytedance.com/api/v3/tts/unidirectional` | New console: `X-Api-Key`. Legacy console: `X-Api-App-Id` + `X-Api-Access-Key`. | per synthesized character |
| **`volcengine-ark`** | `https://openspeech.bytedance.com/api/v3/plan/tts/unidirectional` | Ark dedicated API Key (`X-Api-Key` only) | Agent Plan AFP quota, then overage pay-as-you-go |

The two kinds are **not interchangeable via `routing.accounts[].kind`** (unlike `vertexai` / `vertexai-native`, which share one credential across two protocols). Attempting to override one with the other fails at config load.

### Credential format

`api_key_env` holds either form; the adapter picks the header scheme from the value:

- Contains **`|`** → split as `<app_id>|<access_token>` and send `X-Api-App-Id` + `X-Api-Access-Key` (legacy speech console).
- Otherwise → send `X-Api-Key` (new speech console, or Ark).

Because the Ark channel never issues the piped form, `kind: volcengine-ark` **rejects a `|` credential at startup** with a message pointing at `kind: volcengine`.

---

## Provider and model configuration

```yaml
providers:
  - id: volcengine-tts
    kind: volcengine                  # or volcengine-ark
    api_key_env: VOLCENGINE_TTS_API_KEY
    # base_url defaults to https://openspeech.bytedance.com; the per-kind path is appended.

models:
  "doubao-seed-tts-2.0":
    upstream_model: seed-tts-2.0      # becomes X-Api-Resource-Id
    capabilities_profile: openai_audio
    client_apis: [openai_audio_speech]
    speech_voices_profile: doubao_seed_tts_2_0
    routing:
      strategy: round_robin
      accounts:
        - provider: volcengine-tts
```

### `upstream_model` → `X-Api-Resource-Id`

The vendor's resource id selects **both** the model family and the billing tier — exactly the router's notion of a logical model. So one provider can back several logical models:

| Logical model | `upstream_model` | Vendor meaning |
|---------------|------------------|----------------|
| `doubao-seed-tts-2.0` | `seed-tts-2.0` | TTS 2.0; 2.0 voices only |
| `doubao-seed-tts-1.0` | `seed-tts-1.0` | TTS 1.0; 1.0 voices only |
| `doubao-seed-tts-1.0-concurr` | `seed-tts-1.0-concurr` | 1.0, concurrency-billed |
| `doubao-seed-icl-2.0` | `seed-icl-2.0` | Voice cloning (ICL) 2.0 (synthesis with a cloned voice; pass the cloned speaker id as `voice`, and omit `speech_voices` since cloned ids are per-account) |

> **A voice belongs to exactly one generation.** Pairing a 1.0 voice with `seed-tts-2.0` (or vice versa) returns vendor code `45000000`; the adapter surfaces this as **403** with a message naming the mismatch. 2.0 voice ids typically end in `_uranus_bigtts`.

### `base_url` override

A `base_url` that contains a path is used **verbatim** as the full endpoint; otherwise the per-kind path is appended. This covers regional hosts and the SSE variant without code changes:

```yaml
base_url: "https://voice.ap-southeast-1.bytepluses.com/api/v3/tts/unidirectional"  # BytePlus
base_url: "https://openspeech.bytedance.com/api/v3/tts/unidirectional/sse"         # SSE framing
```

The frame parser tolerates the SSE `event:` / `data:` envelope, so the SSE endpoint works through the same code path.

---

## Inbound route

| Router route | Upstream |
|--------------|----------|
| **`POST /v1/audio/speech`** | **`POST {base}/api/v3/tts/unidirectional`** (or `…/plan/…` for Ark) |

### Request mapping

| OpenAI field | Volcengine | Notes |
|--------------|------------|-------|
| **`model`** | `X-Api-Resource-Id` header | Rewritten to `upstream_model` by the engine before dispatch |
| **`input`** (or `text`) | `req_params.text` | |
| **`voice`** | `req_params.speaker` | Required; must match the resource id's generation |
| **`response_format`** | `audio_params.format` | `mp3` \| `opus`→`ogg_opus` \| `pcm` \| `wav`→`pcm` (see [Audio formats](#audio-formats)) |
| **`speed`** | `audio_params.speech_rate` | `clamp(round((speed − 1) × 100), −50, 100)` |
| **`instructions`** | `additions.context_texts[0]` | Free-form delivery prompt (TTS 2.0 only) |
| **`emotion`** | `audio_params.emotion` | Router extension; see [Expression](#expression-emotion-and-instructions) |
| **`emotion_scale`** | `audio_params.emotion_scale` | Router extension; clamped to `[1, 5]` |
| **`stream`** | streaming vs buffered read of the same endpoint | |

Fixed request headers: `X-Api-Request-Id` (random UUID per request) and `X-Control-Require-Usage-Tokens-Return: *` (asks for billable character counts).

**`speed` ceiling:** OpenAI allows up to `4.0`, but the vendor tops out at `2.0` (`speech_rate: 100`) and bottoms at `0.5` (`−50`). Values beyond the range clamp silently.

### Expression: `emotion` and `instructions`

Two complementary per-request mechanisms, both documented top-level fields on the request body (the router does **not** support `extra_body`; see design §3.5):

| Mechanism | Field | Character |
|-----------|-------|-----------|
| **Discrete** | `emotion` + `emotion_scale` | Deterministic and reproducible. Best for batch production. |
| **Free-form** | `instructions` | Richer delivery control, but the vendor notes results vary between runs. Not billed as characters. |

```jsonc
{
  "model": "doubao-seed-tts-2.0",
  "input": "你怎么能这样",
  "voice": "zh_female_vv_uranus_bigtts",
  "emotion": "angry",
  "emotion_scale": 5,
  "instructions": "语速快一点"                 // -> additions.context_texts[0]
}
```

`emotion` values are **not** validated by the router: the supported set differs per voice, so an unsupported value surfaces as a vendor `45000000`. Only the first `context_texts` entry is honoured upstream.

> **Known gap:** which emotions a given voice supports cannot be discovered through **`GET /v1/audio/voices`** — that catalog only carries id, name, and description. Consult the [vendor voice list](https://www.volcengine.com/docs/6561/1257544).

### Voice catalog

**`GET /v1/audio/voices?model=<logical>`** serves a **static** catalog from YAML `speech_voices` / `speech_voices_profile`. The [voice profile](../voices/doubao-seed-tts-2.0.yaml) ships the full 2.0 catalog as `doubao_seed_tts_2_0` — **443 voices**: 93 base (general / role-play / dubbing / support / education / audiobook), 199 ICL role voices (`ICL_uranus_*_tob`), and 151 multilingual (Arabic, German, English, Spanish, French, Indonesian, Japanese, Korean, Malay, Mexican Spanish, Brazilian Portuguese, Russian, Thai, Filipino, Vietnamese, Italian). Each row carries an optional **`group`** (`base` | `icl` | `multilingual`) so clients can filter the three vendor tables without mixing them; **`?group=`** applies the same filter server-side.

Because it is large, the catalog lives in its own file and is pulled in with `speech_voice_profiles_files` (paths relative to the main config; see design §11.4):

```yaml
# config.yaml
speech_voice_profiles_files:
  - voices/doubao-seed-tts-2.0.yaml   # doubao_seed_tts_2_0 · 443 voices

# voices/doubao-seed-tts-2.0.yaml — a bare profile map, no wrapper key
doubao_seed_tts_2_0:
  - id: zh_female_vv_uranus_bigtts
    name: Vivi 2.0
  # …
```

Two properties of the catalog worth being explicit about:

- **It does not gate synthesis.** `POST /v1/audio/speech` forwards whatever `voice` the caller sends, catalogued or not. So a voice the vendor released after this file was written is usable immediately — refreshing the list is a convenience for pickers, never a prerequisite for a call. (Pinned by `TestAudioSpeech_voiceCatalogIsNotAFilter`.)
- **It is advertisement, not entitlement.** Voices must also be enabled for your account in the console. Calling one you do not hold returns vendor `45000000` → **403**.

**No dynamic adapter (deliberate).** Volcengine does expose list endpoints — `ListSpeakers` ([6561/2160690](https://www.volcengine.com/docs/6561/2160690), the newer one) and `ListBigModelTTSTimbres` ([6561/1770994](https://www.volcengine.com/docs/6561/1770994)) — but they are **console OpenAPI** actions (`Action` / `Version` with Volcengine signature v4 over an account-level AccessKey/SecretKey), a different credential system from the `X-Api-Key` used for synthesis. Wiring a `speech_voices: [{adapter: volcengine}]` dynamic catalog (as `adapter: inworld` does) would require adding AK/SK fields to the provider schema and implementing the signing algorithm. Deferred; refresh the static list from the docs when the vendor adds voices.

> Two notes for whoever refreshes the list. Third-party voice tables in the wild carry transcription errors — 魅力苏菲 (Sophie) is `zh_female_sophie_…` (female, not male), and Tim is `en_male_tim_uranus_bigtts`. And the multilingual table marks 15 voices "single-stream only, bidirectional calls error"; that restriction does not apply here, because this adapter *is* the unidirectional endpoint.

### Operational defaults: `speech_params`

Everything that is *not* per-utterance lives on the model row, keyed by vendor. Both Volcengine kinds share the **`volcengine`** key (identical parameter surface). Inline `speech_params`, or a reusable `speech_param_profiles` entry:

```yaml
speech_param_profiles:
  doubao_zh_narration:
    volcengine:
      sample_rate: 48000
      additions:
        explicit_language: zh-cn
        disable_markdown_filter: true
        silence_duration: 300

models:
  "doubao-seed-tts-2.0":
    speech_params_profile: doubao_zh_narration   # or inline speech_params:
```

**Precedence: request field > `speech_params` > vendor default.**

Vendor is the first-level key because one logical model may fall back across vendors; a flat map could not tell which allowlist applies. Each adapter reads only its own block, and a block whose vendor no routed account can serve is rejected at load.

Accepted keys (validated at config load — unknown keys, wrong types, and out-of-range values fail startup rather than surfacing as upstream 4xx):

| Group | Keys |
|-------|------|
| Audio | `sample_rate` (vendor enum), `bit_rate`, `loudness_rate` (−50…100) |
| Model variant | `model` (`seed-tts-2.0-standard` \| `seed-tts-2.0-expressive`) |
| Text handling | `additions.disable_markdown_filter`, `disable_emoji_filter`, `enable_latex_tn`, `latex_parser`, `max_length_to_filter_parenthesis`, `unsupported_char_ratio_thresh` |
| Language | `additions.explicit_language`, `context_language`, `explicit_dialect`, `enable_language_detector` |
| Post-processing | `additions.silence_duration` (0…30000 ms), `post_process.pitch` (−12…12) |
| Compliance | `additions.aigc_watermark`, `aigc_metadata.{enable,content_producer,produce_id,content_propagator,propagate_id}` |
| Caching | `additions.cache_config.{text_type,use_cache}` |
| ICL 2.0 | `additions.use_tag_parser` |
| Bitrate control | `additions.disable_default_bit_rate` |

The vendor types `additions` as a **JSON-encoded string**, not an object; the adapter serializes it accordingly.

### Audio formats

| `response_format` | Sent upstream | Response `Content-Type` | Streamable |
|-------------------|---------------|-------------------------|------------|
| `mp3` (default), `aac` | `mp3` | `audio/mpeg` | ✅ |
| `opus`, `ogg_opus`, `ogg` | `ogg_opus` | `audio/ogg` | ✅ |
| `pcm` | `pcm` | `application/octet-stream` | ❌ |
| `wav` | `pcm` | `audio/wav` | ❌ |

**`wav` is requested as `pcm`.** The vendor accepts `wav` but, per its own docs, emits a WAV header *per frame* in streaming mode — concatenating those yields a corrupt file. The adapter therefore asks for raw PCM and prepends a single 44-byte RIFF header (16-bit mono at the effective `sample_rate`).

Raw `pcm` and `wav` have no framing that survives concatenation mid-stream, so **`stream: true` with either returns 400**. Use `mp3` or `opus` for streaming.

---

## Response handling

The upstream answers **HTTP 200** and then streams newline-delimited JSON frames:

| Frame | Meaning | Adapter behavior |
|-------|---------|------------------|
| `{"code":0,…,"data":"<base64>"}` | Audio slice | Decode and append/pipe |
| `{"code":0,…,"sentence":{…}}` | Timestamp / subtitle | **Skipped** (no place in an audio-bytes response) |
| `{"code":20000000,…,"usage":{"text_words":N}}` | Success terminator | End of stream; record `N` as billable units |
| `{"code":>0,…}` | Error | Mapped to an HTTP status (below) |

### In-band error codes → HTTP status

Critical for correct routing: the router's circuit breaker and account fallback key off the **HTTP status**. Left untranslated, a concurrency throttle would look like a successful 200 with truncated audio, and the breaker would never trip.

| Vendor code | Message contains | → HTTP | Router effect |
|-------------|------------------|--------|---------------|
| `450000xx` | `concurrency` | **429** | Trips the breaker, moves to the next account |
| `450000xx` | `AgentPlanDeductNotEnabled` | **403** | Hint: enable Agent Plan deduction in the Ark console |
| `450000xx` | `speaker` | **403** | Hint: the voice and `upstream_model` must be the same generation |
| `450000xx` | other | **403** | Hint: check credential / resource id / voice entitlement |
| `40402003` | text length limit | **400** | Client error |
| `55000000` / other | — | **502** | Upstream error (retryable) |

**`450000xx` is a family, not one code.** The vendor reuses it for unrelated authorization failures — `45000000` for voice entitlement and concurrency, `45000030` for "Agent Plan deduction is not enabled for this account or seat", and so on. The adapter maps the whole `45000000`–`45999999` range to a terminal status, because a permanent configuration error must not land on a retryable 502 and make the engine walk the entire account pool. The appended hint is chosen from the message so a billing-plan failure is not misreported as a voice mismatch.

> **`AgentPlanDeductNotEnabled`** means the Ark plan exists but *deduction* has not been switched on for the account/seat — activating the plan and enabling deduction are separate steps in the console. Enable it under Activation Management, or route the model through `kind: volcengine` (the speech console channel, billed per character) instead.

### Streaming vs buffered

Both paths defer committing a `200` until the **first audio frame decodes**, so an error frame arriving before any audio still produces a real status code instead of an empty body.

- **Buffered** (`stream` unset/false): the whole frame stream is read, so a failure *after* partial audio still returns a structured error rather than truncated bytes. The terminal `usage.text_words` is captured.
- **Streaming** (`stream: true`): audio is piped as it arrives. Once headers are sent, a late error can only close the stream, and the terminal usage frame is **no longer reportable** — usage falls back to the request-side character estimate.

### Usage accounting

With `X-Control-Require-Usage-Tokens-Return: *`, the terminal frame carries `usage.text_words` — the vendor's **authoritative billable character count**. On the buffered path the adapter passes it to the API layer via the internal `X-Router-Upstream-Units` header, which overrides the request-side estimate and is **stripped before the response reaches the client**.

Request-side estimation ([`ExtractTTSSpeechUnits`](../internal/usage/extract.go)) counts **runes, not bytes**, so CJK text is not overstated threefold.

### Logging

The vendor's `X-Tt-Logid` response header is preserved on the router response. The vendor's docs ask callers to record it; quote it in support requests.

---

## Not implemented

| Capability | Why |
|------------|-----|
| **ASR** (`doubao-seed-asr-2.0`) | WebSocket-only with a custom binary framing (bit-packed header, big-endian sequence numbers, gzipped JSON payloads, client-side WAV chunking). The inbound `/v1/audio/transcriptions` contract is one-shot multipart HTTP. This is a separate project, not an adapter case. |
| **Voice cloning** (`seed-icl-2.0` training) | Needs the `VoiceProvider` interface, a vendor constant, `provider_workspaces`, and `llm_voices` registration — see [`voice-consolidation-phase2.md`](voice-consolidation-phase2.md). *Synthesis* with an already-cloned voice works today: set `upstream_model: seed-icl-2.0` and pass the cloned speaker id as `voice`. |
| **WebSocket bidirectional TTS** | Requires streaming text *input*; `POST /v1/audio/speech` delivers the full text in one request, so there is nothing to gain. |
| **`ssml`**, **`mute_cut_*`** | Not supported by 2.0 voices per the vendor docs. |
| **`mix_speaker`** | 1.0 voices only. |
| **`enable_timestamp` / `enable_subtitle`** | The frames exist, but an OpenAI audio-bytes response has nowhere to carry them. Exposing timestamps needs a new response shape (a separate design). |
| **`section_id`** (multi-turn context) | Per-session rather than per-model, so it fits neither a standard OpenAI field nor static YAML. The router has a precedent for opaque session keys (`X-Route-Affinity`) but deliberately does not forward it upstream; adding a forwarded session header is a router-wide change, not a vendor adapter's call. |

---

## Implementation entry points

- TTS adapter: [`internal/upstream/volcengine_audio.go`](../internal/upstream/volcengine_audio.go)
- Internal headers: [`internal/upstream/headers.go`](../internal/upstream/headers.go)
- Kind registration: [`internal/config/kind.go`](../internal/config/kind.go), [`internal/config/config.go`](../internal/config/config.go)
- Synthesis parameter layer: [`internal/config/speech_params.go`](../internal/config/speech_params.go)
- Dispatch: [`internal/upstream/kind_route.go`](../internal/upstream/kind_route.go), [`internal/upstream/forward.go`](../internal/upstream/forward.go)
- Routing: [`internal/router/engine.go`](../internal/router/engine.go) (`RouteAudioSpeech`)
- Usage passthrough: [`internal/api/usage_handler.go`](../internal/api/usage_handler.go)

---

## Official Volcengine documentation

| What you need | Documentation |
|---------------|----------------|
| HTTP Chunked / SSE unidirectional TTS (v3) | [HTTP unidirectional streaming TTS](https://www.volcengine.com/docs/6561/1598757) |
| WebSocket bidirectional TTS (v3) | [WebSocket bidirectional streaming](https://www.volcengine.com/docs/6561/1329505) |
| Voice list (per model generation) | [Voice list](https://www.volcengine.com/docs/6561/1257544) |
| Voice list APIs (console OpenAPI, AK/SK) | [ListSpeakers](https://www.volcengine.com/docs/6561/2160690) · [ListBigModelTTSTimbres](https://www.volcengine.com/docs/6561/1770994) |
| Instruction following (`instructions` / `context_texts`) | [Instruction following](https://www.volcengine.com/docs/6561/1871062) |
| Ark Agent Plan speech integration | [Speech model integration](https://www.volcengine.com/docs/82379/2516286) |
| Speech console API key management | [Console API key management](https://www.volcengine.com/docs/6561/2119699) |

Treat the Volcengine docs as authoritative when extending the adapter.

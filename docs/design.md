# hysp-llm-router

A **Go** implementation of an LLM routing layer that replaces the Inworld stack (`llm-router` runtime, Runtime library, gRPC api-engine coupling, and Inworld-specific IDs). It keeps a small, sharp surface: **unified API**, **routing** (model resolution + target resolution), and **fallbacks**.

For a short quick start, build notes, and a compact config overview, see ``hysp-llm-router/README.md``. This document is the longer **design and behavior reference**.

---

## 1. Goals

| Goal | Intent |
|------|--------|
| **Unified API** | One HTTP surface so clients use familiar shapes: OpenAI-compatible chat completions (and related) plus Anthropic-compatible messages where we choose to support them. Providers are reached through a small internal adapter layer, not separate SDKs per app. |
| **Routing** | Two consistent steps (see **§5**): **(1) Model resolution** chooses the **logical model** (direct id, or **`auto`** using catalog metadata and sort keys such as price or latency). **(2) Target resolution** chooses the **provider virtual account** (API key + base URL) for that logical model using a **pool strategy** (round-robin, weighted, random) across configured accounts. |
| **Fallbacks** | If the chosen upstream call fails (errors, rate limits, timeouts), automatically try the next configured candidate (another account in the pool, another logical model, etc.) without the client redoing the request. See **§4**. |

---

## 2. Non-goals (explicitly out of scope for v1)

- Inworld Runtime, `api-engine`, or any `inworld/*` model identifiers.
- Workspace-scoped router CRUD matching `llm-router-designtime` (unless we later add a minimal config API).
- Experimentation (A/B), KPI analytics, or billing: **not** in this document; they can follow once unified API, routing, and fallbacks are stable.

---

## 3. Unified API

### 3.1 Principles

- **Stable external contracts**: match widely used OpenAI and Anthropic request/response shapes closely enough that existing clients can point at `hysp-llm-router` with minimal changes.
- **Single binary**: one process (or horizontally scaled replicas behind a load balancer) serving HTTP; TLS is usually handled by a reverse proxy in front of the router.

### 3.2 Endpoints (initial target)

| Method / path | Purpose |
|---------------|---------|
| `POST /v1/chat/completions` | Chat completions (OpenAI-compatible). Primary path for unified routing; **Gemini** is reached through this path when using Google’s OpenAI-compatible endpoint or the internal adapter (see §3.4). |
| `POST /v1/responses` | OpenAI **Responses** API passthrough for **`kind: openai`** or **`kind: xai`**. See [`xai-adapter.md`](xai-adapter.md). |
| `POST /v1/images/generations`, `POST /images` | OpenAI **Images** generations: **canonical inbound** **`POST /v1/images/generations`** and legacy **`POST /images`** (same handler; **`…/v1/images/generations`** upstream) for **`kind: openai`** or **`kind: xai`**. See [`xai-adapter.md`](xai-adapter.md). |
| `POST /v1/videos` | OpenAI-shaped async video jobs: **Vertex Veo** (`vertexai-native` + **`video`** capability) or **xAI** (`kind: xai` + **`video`**; see [`xai-adapter.md`](xai-adapter.md)). |
| `GET /v1/videos/{video_id}` | Poll job status (Vertex LRO or xAI `request_id` inside opaque id). |
| `GET /v1/videos/{video_id}/content` | Download **MP4** when the job is complete. |
| `POST /v2/video_generation` | MiniMax H3 v2 create for **`kind: minimax`** (local h3-api). See [`minimax-h3-local.md`](minimax-h3-local.md). |
| `GET /v2/query/video_generation/{task_id}` | MiniMax H3 v2 poll; **`content.url`** rewritten to the router origin. |
| `DELETE /v2/video_generation/{task_id}` | MiniMax H3 v2 cancel (Queueing) or delete (Success/Fail). |
| `GET /v2/files/{file_id}` | MiniMax H3 v2 MP4 download. |
| `POST /v1/audio/speech` | **TTS**: **`kind: openai`** forwards to OpenAI **`…/v1/audio/speech`**; **`kind: inworld`** adapts the same inbound JSON to Inworld **`POST …/tts/v1/voice`** (non-stream) or **`POST …/tts/v1/voice:stream`** when **`stream: true`** (`Authorization: Basic` upstream); **`kind: xai`** adapts to **`POST …/tts`** (Bearer), or **`stream: true`** opens **`wss://…/tts`** (bidirectional streaming per xAI docs); **`kind: elevenlabs`** adapts to **`POST …/v1/text-to-speech/{voice_id}`** (**`xi-api-key`**); **`kind: fish`** adapts to **`POST …/v1/tts`** (model in the **`model:`** header); **`kind: volcengine`** / **`kind: volcengine-ark`** adapt to Volcengine (Doubao) **`POST …/api/v3/tts/unidirectional`** (Ark: **`…/api/v3/plan/tts/unidirectional`**), where **`upstream_model`** becomes **`X-Api-Resource-Id`** and the newline-delimited JSON audio frames are decoded to raw bytes. Streaming (`stream: true`) is supported for OpenAI, Inworld, xAI, ElevenLabs, and Volcengine (`mp3` / `opus` only). Beyond the OpenAI fields, the body accepts **`instructions`** (free-form delivery prompt) and the router extensions **`emotion`** / **`emotion_scale`** (discrete, reproducible expression); adapters whose vendor lacks an equivalent ignore them. See [`inworld-audio-adapter.md`](inworld-audio-adapter.md), [`xai-adapter.md`](xai-adapter.md), [`elevenlabs-adapter.md`](elevenlabs-adapter.md), [`volcengine-tts-adapter.md`](volcengine-tts-adapter.md). |
| `POST /v1/messages` | Messages (Anthropic-compatible). |
| `POST /v1/embeddings` | OpenAI-shaped embeddings; logical ids must exist under **`embedding_models`** in YAML (see **§11.5**). |
| `POST /v1/audio/transcriptions` | OpenAI-shaped multipart STT when configured; logical ids live under **`models`**. **`kind: openai`** forwards upstream; **`kind: inworld`** adapts to **`POST …/stt/v1/transcribe`** (JSON response mapped to **`{"text":…}`** or plain text when `response_format=text`; **`verbose_json` / `vtt` / `srt`** are not supported); **`kind: xai`** adapts to **`POST …/stt`** (multipart; see [`xai-adapter.md`](xai-adapter.md)). |
| `POST /v1/ocr` | Azure Mistral Document AI OCR. Logical **`model`** must have **`ocr`** capability and route to a configured OpenAI-kind provider whose **`base_url`** is the Azure Mistral OCR endpoint. JSON body: **`model`** + **`document`** (`type: image_url` / `document_url`). Advertised as **`inbound_client_apis` `mistral_ocr`**. |
| `GET /v1/audio/voices` | OpenAI-shaped TTS voice catalog for a logical model (**`?model=`** required). **Static:** inline **`speech_voices`** or **`speech_voices_profile`**. **Dynamic:** YAML **`speech_voices: [{ adapter: inworld, languages: […] }]`** proxies to Inworld **`GET …/voices/v1/voices`** (first **`inworld`** account on routing; optional language filters). **502** if upstream list fails; **500** if **`adapter: inworld`** but no **`inworld`** route. Same optional inbound auth as **`GET /v1/models`**. **The catalog is discovery metadata, not an allowlist:** **`POST /v1/audio/speech`** forwards whatever **`voice`** the caller sends, so a voice absent from (or newly added by) the vendor works without a config change — the same way **`capabilities`** affects only discovery (**§3.7**). Large catalogs can live in separate files via **`speech_voice_profiles_files`** (**§11.4**). |
| `GET /v1/models` | List models configured in YAML (**union** of **`models`** and **`embedding_models`**). Optional **`?q=`** filters by substring on model id (case-insensitive). Optional **`?capability=`** (repeat or comma-separated, AND semantics): `chat`, `realtime`, `image`, `video`, `audio`, `ocr`, `embedding`. **`capabilities`** on each row come from YAML (**`capabilities`** or **`capabilities_profile`**); there is no inference from model id strings. See **§3.7**. |
| `HEAD /v1/models` | Same inbound auth as **`GET /v1/models`**; **200** with empty body for probes that cannot use GET. |
| `GET /health` | Liveness/readiness. |
| `GET /v1/admin/overview` | Read-only JSON (logical model ids, build version) when **`router.admin_api_key_env`** is set; not registered if unset. Auth: same header scheme, **different** key from the client `api_key_env`. |
| `GET /metrics` | Prometheus; exposed on the **main** `server.listen` address. Optional **`server.metrics_listen`** duplicates the same handler on another port (e.g. internal scrape only). |
| `GET /v1/realtime` | WebSocket upgrade (query **`?model=<logical>`**). Transparent proxy: **OpenAI Realtime** in default **`endpoint_mode: openai`** uses subprotocol **`realtime`** toward **`wss://…/v1/realtime?model=<upstream_model>`** (or **`realtime_base_url`** + **`model=`**). For **`kind: openai`** with **`endpoint_mode: configured`** (e.g. Azure), the upstream URL is **`base_url`/`realtime_base_url` with `http`→`ws` / `https`→`wss`**, provider **`query`** merged, and **no `model=` query parameter**—deployment is taken from config (**§11.2**). The **upstream** auth header is controlled by **`auth_header`** (**`bearer`** default vs **`api-key`**), and **`http1_only`** can force HTTP/1.1 when the upstream rejects HTTP/2 upgrade—both are generic provider transport settings, not tied to **`endpoint_mode`**. **Vertex Gemini Live** (`vertexai-native` provider with a **regional** `location` or `realtime_base_url`) uses **no** WebSocket subprotocol and forwards to Google’s **BidiGenerateContent** endpoint; the client speaks [Vertex Live JSON](https://docs.cloud.google.com/vertex-ai/generative-ai/docs/live-api/start-manage-session) (model is set in the client’s `setup` message, not the upstream URL). Realtime-capable logical ids are listed via **`GET /v1/models?capability=realtime`**. |

**Deferred (not v1):** `POST /v1/messages/count_tokens` (Anthropic token counting). Add in a later milestone when we need parity with Anthropic clients.

**Inbound auth (optional):** If **`router.api_key_env`** is set in YAML, the router loads that env var as the shared **router API key** and requires it on **`POST /v1/chat/completions`**, **`POST /v1/responses`**, **`POST /v1/images/generations`**, **`POST /images`**, **`POST /v1/videos`**, **`GET /v1/videos/{video_id}`**, **`GET /v1/videos/{video_id}/content`**, **`POST /v1/audio/speech`**, **`POST /v1/audio/transcriptions`**, **`POST /v1/ocr`**, **`GET /v1/audio/voices`**, **`POST /v1/embeddings`**, **`POST /v1/messages`**, **`GET /v1/models`**, and **`HEAD /v1/models`**, via **`Authorization: Bearer <key>`** or **`x-api-key`**. **`GET /health`** and **`GET /metrics`** stay unauthenticated so probes and scrapes work without the router key.

**Admin key (optional):** If **`router.admin_api_key_env`** is set, the route **`GET /v1/admin/overview`** is served and uses the named environment variable for inbound auth (independent of **`router.api_key_env`**). If the field is **omitted or empty**, the admin route is **not registered**. A **web dashboard** for operators lives under **`fe-projects/llm-router-gw`** (`make frontend-dev PRJ=llm-router-gw` from the monorepo root; Vite on **18473** per **`fe-projects/projects.yaml`**; **`configs/dashboard/servers.yaml`** supplies loopback **`local.api_port`** default **28473**, **dev** and optional **prod** remote bases for an in-UI **local / dev / prod** API picker when **`prod.vite`** is set, with **`ENV=local|dev|prod`** selecting the picker’s default until session storage overrides). API traffic from the UI targets the chosen base (loopback or remote), not only the Vite proxy.

**Upstream auth (to vendors):** **`POST /v1/chat/completions`** typically uses `Authorization: Bearer <upstream token>` toward OpenAI-style providers (**including `kind: xai`**). **`kind: inworld`** audio routes use **`auth_header: basic`** (default for that kind): **`Authorization: Basic <credential>`** per Inworld docs. **`POST /v1/messages`** must also accept **`x-api-key`** (and `anthropic-version`) the same way Anthropic’s API does, so **GIS / Ghost** can point `ANTHROPIC_BASE_URL` at the router without code changes (**§12**). The router forwards those headers to Anthropic when the target provider is Anthropic. Vendor-specific OpenAI→xAI mapping details: [`xai-adapter.md`](xai-adapter.md).

### 3.3 Model identifier

- Support **`provider/model`** (or equivalent) for direct calls.
- Support an **`auto`** (or reserved) name that triggers **model resolution** via the catalog (**§5.1**).

### 3.4 Providers in v1 (HTTP)

Ship **three** upstream families in the first milestone:

| Provider | Typical integration |
|----------|---------------------|
| **OpenAI** | Native OpenAI Chat Completions API. |
| **Anthropic** | Native Messages API for `/v1/messages`; align request/response with Anthropic docs. |
| **Google Gemini** | Prefer the **OpenAI-compatible** Gemini HTTP API where it fits `chat/completions`; otherwise call Gemini’s REST/SDK as needed inside the adapter. |

### 3.5 Router hints (no `extra_body`)

Some gateways use a nested **`extra_body`** blob for vendor-specific parameters. **hysp-llm-router does not support `extra_body`.**

Routing controls are expressed only through **documented top-level fields** on the request body (where we extend the OpenAI/Anthropic shapes in a controlled way), **server-side YAML** (**§11**), and env.

**Implemented top-level JSON fields (beyond vendor shapes):**

| Field | Where | Purpose |
|-------|--------|---------|
| `sort` | Chat when `model` is **`auto`** | Array of keys, e.g. `["price","latency"]` or include **`context_window`** (**§5.1**). |
| `allow_fallbacks` | Chat and messages | Optional boolean; if `false`, disables walking the account pool and model-level **`fallback`** list for that request. |
| `fallback_timeout` | Chat and messages | Optional duration string (e.g. `"800ms"`); per-attempt timeout: **non-streaming** full upstream response, **streaming** time to first byte before trying the next candidate (**§11.4**). Overrides YAML when set. |

Other vendor fields (`stream`, `temperature`, etc.) pass through as usual. **`model`** remains the primary routing input (concrete logical id or **`auto`**).

**HTTP headers (not JSON body):**

| Header | Where | Purpose |
|--------|-------|---------|
| `X-Route-Affinity` | `POST /v1/chat/completions`, `POST /v1/messages`, native Gemini `POST /v1beta/models/...` | Optional. Opaque session key. When set, the router hashes this value to deterministically select the **first** provider account in the pool (consistent hashing). Fallback on failure still walks other accounts (**§5.2**). The router does not interpret the value; the caller chooses granularity (agent, task, session, etc.). The header is **not** forwarded to upstream vendors. |

**Route affinity** enables consistent routing: requests sharing the same `X-Route-Affinity` value hit the same upstream provider account (given a stable account list). The value is an **opaque string** — the router only hashes it. Callers may use an agent id, `agent_id:task_id`, a session UUID, or any stable identifier. This helps when a task involves multiple sequential LLM calls that benefit from provider consistency (e.g. Gemini replay semantics, caching, quota locality).

### 3.6 Planned: body-based affinity (future)

**Planned:** In a future version, the router may also read affinity from the request body `user` field (OpenAI) or `metadata.user_id` (Anthropic), with precedence: **`X-Route-Affinity` header** > body field > no affinity. This allows clients that cannot set custom headers to use consistent routing. Value semantics are the same: an opaque key chosen by the caller. The Gemini native Generative Language API has no equivalent body field; the header remains the only option for that endpoint.

### 3.7 Model discovery (`GET /v1/models`)

**Purpose:** Clients and the bundled dashboard need a single place to enumerate logical ids, tag them for UX (chat vs realtime vs embeddings, etc.), and optionally narrow the list.

**Union list:** The handler returns **all** logical ids from **`models`** plus **`embedding_models`**, sorted by id. There are **no** separate routes such as `/v1/embedding/models` or `/v1/realtime/models`; filters are expressed only through **`GET /v1/models`**.

**`capabilities` field:** Each list row includes a **`capabilities`** array. Values are **exactly** what YAML declares:

- Either inline **`capabilities: [chat, image, …]`** on the model row, or
- **`capabilities_profile: <name>`** referencing a top-level **`capability_profiles`** map, resolved at config load into **`capabilities`**.

The router does **not** infer tags from provider kind or model id substrings (no hidden `gpt-realtime*` / `gemini-live*` heuristics). Mis-tagged models only affect discovery and dashboard pickers, not whether **`POST`** routes accept traffic—operators must keep YAML accurate.

**Filter:** **`?capability=`** may be repeated or comma-separated. A model is included only if its **`capabilities`** contain **every** listed token (**AND** semantics). Allowed tokens: **`chat`**, **`realtime`**, **`image`**, **`video`**, **`audio`**, **`embedding`**.

**Embedding rows:** Entries under **`embedding_models`** must resolve to a capability set that **includes `embedding`** (typically **`capabilities_profile`** pointing at a one-element profile such as **`embedding_only: [embedding]`**).

**`inbound_client_apis`:** Optional YAML **`client_apis`** constrains which inbound API labels appear in the JSON for that row (metadata for tooling); it does not disable **`POST`** endpoints at runtime. Rows derived from **`models`** may advertise chat, responses, images, audio, Gemini native, Anthropic messages, or realtime client APIs depending on routing; rows derived from **`embedding_models`** advertise **`openai_embeddings`** and/or **`openai_embeddings_vertex`** when those upstream shapes apply.

---


## 4. Fallbacks

Fallbacks run **after** **§5 Routing** has chosen a candidate (logical model + provider account). They define what to try next when that call fails.

### 4.1 Layers

1. **Account pool retry**
   If the logical model has **multiple** provider accounts, try the **next** account in the pool (according to pool policy) on error, rate limit, or timeout, before leaving that logical model.

2. **Model-level fallback**
   Switch to another **logical model id** (or explicit override) from an ordered list on timeout or on configured error classes.

3. **Streaming**
   Define behavior when the first chunk has not arrived within `fallback.timeout` (for example cancel upstream, then retry the next candidate).

### 4.2 Configuration source

- Expressed in **YAML** together with routing (**§11**): `fallback` lists on model entries, timeouts, `allow_fallbacks`. Optional **config store** (Redis, etc.) later.

---

## 5. Routing (model resolution + target resolution)

**Routing** is one pipeline with **two steps**. **`models`** YAML entries name **logical model ids** used by chat, responses, images, audio, messages, Gemini native paths, realtime WebSocket, etc., and define **`routing.accounts`** for target resolution. **`embedding_models`** is a **separate** map for **`POST /v1/embeddings`** only (a logical id cannot appear in both maps). **`embedding_models`** uses the same **`routing`** shape as **`models`** but participates in **`GET /v1/models`** as part of the union list (**§3.7**). The **`catalog`** (and request fields such as `sort`) feed model resolution when the client uses **`auto`**.

```mermaid
flowchart TD
  A[Request: model field] --> B{model auto?}
  B -->|yes| C[Model resolution: pick logical model from catalog]
  B -->|no| D[Model resolution: use logical id as given]
  C --> E[Target resolution: pick provider account from routing.accounts]
  D --> E
  E --> F[Execute upstream call]
  F --> G{success?}
  G -->|no| H[Fallbacks §4]
  G -->|yes| I[Response]
```

### 5.1 Model resolution (dynamic selection)

**Question:** which **logical model** (and thus which YAML `models` entry and `upstream_model` string) applies?

| Client `model` | Behavior |
|----------------|----------|
| Concrete id (e.g. `google/gemini-2.0-flash`) | Use that string as the logical model key; load its YAML entry. |
| **`auto`** | Use the **catalog**: candidate logical models with metadata (price tier, latency class, context window, …). Apply request **`sort`** keys (e.g. `price`, `latency`) to pick one. If metadata is missing for a candidate, use deterministic rules (skip or last resort). |

**Inputs:** top-level request fields (e.g. `sort: ["price", "latency"]`), plus **catalog** in YAML (**§11.4**).

### 5.2 Target resolution (pool strategy across accounts)

**Question:** which **provider virtual account** (credential + base URL) do we use for this request?

For the resolved logical model, read **`models.<id>.routing`**:

| Field | Role |
|-------|------|
| `strategy` | How to pick among **`accounts`**: `round_robin`, `weighted`, `random`, or **`pin`**. |
| `accounts` | Ordered list of `{ provider: <provider_id>, weight?: n }` referencing **`providers`** (**§11.2**). |

- **Round-robin:** cycle across `accounts` per request (implementation may coordinate later for multi-replica fairness).
- **Weighted:** choose proportional to `weight` (required when strategy is `weighted`).
- **Random:** uniform among listed accounts.
- **Pin:** always use **account index 0** (YAML order = the default). Operators can temporarily switch to another listed account via **`PUT /v1/admin/routing/{model}`** (dashboard Routing page). That override lives **only in process memory**; a restart or rollout discards it and traffic returns to index 0. While `strategy` is `pin`, or while an in-memory pin is set, the engine **does not** walk the rest of the account pool on 429/5xx — the operator switches in the dashboard. Admin GET/PUT only applies to models whose YAML strategy is **`pin`**. Round-robin / weighted / random pools keep spreading load and are not listed.

**Affinity override:** When the request includes the **`X-Route-Affinity`** header (**§3.5**), the hash of that value determines the **first** account pick regardless of configured `strategy`, unless an operator pin is set (pin wins for new requests). Vertex LRO / xAI video retrieve still honor an affinity value that **equals a YAML provider id**, so in-flight jobs stay on the account that created them. If the first pick fails, fallback proceeds from that index as usual (next accounts in the pool, then model-level fallbacks) **except** under `strategy: pin` or a live overlay pin.

This is **load spreading across keys/endpoints** for the **same** logical model. The client still sends one model string; blending is server-side only.

**Vocabulary note:** **pool strategies** (`round_robin`, `weighted`, `random`, `pin`) apply to **provider accounts**. They are **not** the same thing as **`sort`** keys for **`auto`** (`price`, `latency`), which apply to **catalog** rows during model resolution.

**Replicas stay at 1.** Vendor quota is per provider × model (admission gates / RPM / TPM windows). Request QPS is not the bottleneck; two pods would each enforce the same vendor ceiling unless in-cluster quota sharing exists. Today's `cluster.peers` federates **across instances**, not N replicas of one Deployment. The in-memory pin is consistent because ClusterIP talks to a single process. Scaling out requires **shared pin state and in-cluster quota windows first** — do not raise `replicaCount` until those exist.

### 5.3 Relationship to fallbacks

- **Routing** picks the **first** upstream attempt (one logical model + one account, unless implementation retries inside the pool on certain errors as part of the same request).
- **§4 Fallbacks** define **what happens next** on failure: next account in pool, then next logical model in `fallback` list, timeouts for streaming, etc.

---

## 6. Architecture (high level)

```mermaid
flowchart LR
  subgraph clients [Clients]
    O[OpenAI-shaped clients]
    A[Anthropic-shaped clients]
    G[Gemini via OpenAI compat or native]
  end
  subgraph hysp [hysp-llm-router Go]
    HTTP[HTTP server]
    R[Router engine]
    MR[Model resolution]
    TR[Target resolution]
    FB[Fallback orchestrator]
    P[Provider adapters]
  end
  subgraph upstream [Upstream]
    U1[OpenAI]
    U2[Anthropic]
    U3a[Gemini account A]
    U3b[Gemini account B]
  end
  O --> HTTP
  A --> HTTP
  G --> HTTP
  HTTP --> R
  R --> MR
  MR --> TR
  TR --> FB
  FB --> P
  P --> U1
  P --> U2
  P --> U3a
  P --> U3b
```

- **Router engine** parses the request and loads YAML context.
- **Model resolution** resolves `auto` via catalog + `sort`, or accepts a concrete logical model id (**§5.1**).
- **Target resolution** applies **`routing.strategy`** across **`routing.accounts`** (**§5.2**).
- **Fallback orchestrator** applies **§4** on failure (next account, next model, streaming timeouts).
- **Provider adapters** call each vendor’s HTTP API with the chosen account.

---

## 7. Dependencies

- **HTTP**: Go **`net/http`** (stdlib) and Go 1.22+ route patterns on `ServeMux`.
- **Upstream**: direct HTTPS to OpenAI, Anthropic, Google, etc., or an **optional** compatibility layer (e.g. OpenRouter-style gateway) **without** embedding Inworld code.

---

## 8. Relationship to existing notes

- ``inworld-router.md`` describes the current Inworld product and platform mapping. **hysp-llm-router** is a deliberate **clean-room** Go design with no Inworld runtime dependency.

---

## 9. Resolved decisions

| Topic | Decision |
|-------|----------|
| Token counting | **Deferred.** Do not ship `/v1/messages/count_tokens` in v1. |
| Providers in first milestone | **OpenAI, Anthropic, and Google Gemini** (see §3.4). |
| `extra_body` | **Not supported.** Use top-level fields and/or server config only (see §3.5). |
| Routing | **In scope.** Single pipeline: **model resolution** (`auto` + catalog) + **target resolution** (account pools + pool strategies); see **§5**. |
| Config format | **YAML** is the primary config. Layers: **`providers`**, **`models`**, optional **`embedding_models`**, optional **`capability_profiles`**, **`catalog`**; see **§11**. |
| Exposure tags (`capabilities`) | **YAML-only.** Every **`models`** and **`embedding_models`** row must declare **`capabilities`** or **`capabilities_profile`** after load; **`embedding_models`** must include **`embedding`**. No inference from model id or provider kind. |
| Model discovery | **Single endpoint:** **`GET /v1/models`** returns the union of **`models`** + **`embedding_models`**, with **`?capability=`** filters; no separate listing paths for embeddings or realtime. |

---

## 10. Milestones (suggested)

1. **M1**: `POST /v1/chat/completions` and `POST /v1/messages`, direct `provider/model`, **adapters for OpenAI + Anthropic + Gemini**, health + metrics.
2. **M2**: **Target resolution**: account pools, round-robin and weighted; compose with **§4** fallbacks (retry next account); **`GET /v1/models`** union list with YAML **`capabilities`** / **`capability_profiles`**.
3. **M3**: **Model resolution**: `auto` + `sort` + **catalog** file.
4. **M4**: Timeout-based fallback for streaming and non-streaming (global defaults).
5. **Later**: `POST /v1/messages/count_tokens` if needed.

---

## 11. Server configuration (YAML)

**All server behavior** that is not hard-coded (listen address, log level, etc.) is driven by a **single primary YAML file**. Secrets (API keys) are **not** inlined in YAML in production; the file **references** environment variable names or a secret manager path.

### 11.1 Layers

| Layer | Purpose |
|-------|---------|
| **1. Provider accounts** | Declares **who we are** to each upstream: one row per **virtual account** (multiple API keys, multiple base URLs, multiple “tenants” of the same vendor). This is the credential + endpoint catalog. |
| **2. Logical models** | **`models`**: ids used by chat, responses, images, audio, messages, native Gemini, realtime WebSocket, etc. **`embedding_models`**: ids used **only** by **`POST /v1/embeddings`**; same routing shape as **`models`**, but a given id cannot appear in both maps. Both maps require explicit **capabilities** (see **§11.3**, **§11.5**). |
| **3. Catalog** | **`catalog`**: entries for **`auto`** model resolution (**§5.1**). |

Optional **DRY** bundle: top-level **`capability_profiles`** maps names to capability arrays; a model row sets **`capabilities_profile: <name>`** instead of repeating **`capabilities`** on every similar model (e.g. many Gemini rows sharing **`[chat, image]`**).

Flow (chat path): client sends `model: "google/gemini-2.0-flash"` (or `auto`) → **§5** resolves logical model → YAML **`models`** entry → **`routing.accounts`** pick provider account → adapter uses key + base URL.

Flow (embeddings path): client sends `model: "<logical>"` on **`POST /v1/embeddings`** → lookup **`embedding_models.<logical>`** only → same target resolution against **`routing.accounts`**.

### 11.2 Layer 1: `providers` (virtual accounts)

Each entry is a **named account** you can reference from models. One vendor can have many accounts (different keys, different proxies, different regions).

Suggested fields per account:

| Field | Meaning |
|-------|---------|
| `id` | Stable string referenced by `models` (for example `gemini-pool-east`, `openai-prod`). |
| `kind` | `openai`, `anthropic`, `google`, Gemini / Vertex variants (`google-native`, `vertexai`, `vertexai-native`, `vertex-ai`), **`xai`** (OpenAI-compat chat/responses/images + TTS/STT/video adapters; see [`xai-adapter.md`](xai-adapter.md)), **`inworld`** (Inworld TTS/STT adapters on the OpenAI-shaped **`/v1/audio/*`** routes only), or **`elevenlabs`** (ElevenLabs TTS scaffold on **`POST /v1/audio/speech`**; see [`elevenlabs-adapter.md`](elevenlabs-adapter.md)). |
| `base_url` | HTTP base for that account (omit to use vendor default). |
| `endpoint_mode` | Optional; **`openai`** (default when empty): OpenAI-compatible **`/v1`** surface; body **`model`** selects deployment upstream. **`configured`**: **`kind: openai` only**—explicit deployment-style **`base_url`** plus optional **`query`** (Azure **`api-version`**, **`deployment`** on realtime, etc.); HTTP paths still append **`/images/generations`**, **`/audio/speech`**, **`/audio/transcriptions`** as today; **realtime** builds **`wss`** from **`base_url`** (or **`realtime_base_url`**) and merges **`query`** without **`model=`**. |
| `realtime_base_url` | Optional override for the WebSocket root (OpenAI / Vertex); for **`endpoint_mode: configured`** OpenAI realtime, takes precedence over **`base_url`** when both are set. |
| `auth_header` | Optional; **`bearer`** (default when empty for most kinds): **`Authorization: Bearer <key>`**. **`api-key`**: **`api-key: <key>`** (e.g. Azure OpenAI). **`basic`**: **`Authorization: Basic <key>`** (Inworld). **`xi-api-key`**: **`xi-api-key: <key>`** (ElevenLabs). **`kind: inworld`** defaults **`basic`** when **`auth_header`** is omitted; **`kind: elevenlabs`** defaults **`xi-api-key`**. |
| `http1_only` | Optional boolean; default **`false`**. When **`true`**, forces HTTP/1.1 and disables HTTP/2 ALPN negotiation for upstream connections. Use when the upstream returns errors on HTTP/2 (e.g. Azure WebSocket upgrade). |
| `api_key_env` | Name of env var holding the key (preferred). |
| `query` | Optional map of query keys merged into upstream HTTP URLs and into configured OpenAI realtime WSS URLs (e.g. Azure `api-version`). Omit or leave a value empty to skip that key. **Do not** attach Azure **`api-version`** to a shared **`…/openai/v1`** provider that is also used for **`POST /v1/embeddings`**—split embeddings/chat (**`/v1`**, no query) from deployment-specific rows (**`configured`** + **`query`**). |
| Optional | Extra headers, timeout overrides, labels for ops. |

Example:

```yaml
providers:
  - id: gemini-account-a
    kind: google
    base_url: "https://generativelanguage.googleapis.com/..."  # or OpenAI-compat host
    api_key_env: GEMINI_KEY_A

  - id: gemini-account-b
    kind: google
    base_url: "https://proxy.internal.example/gemini/"
    api_key_env: GEMINI_KEY_B

  - id: openai-prod
    kind: openai
    base_url: "https://api.openai.com/v1"
    api_key_env: OPENAI_API_KEY

  # Azure OpenAI: chat + embeddings on /v1 with no query; image + realtime on dedicated rows.
  - id: azure-openai-shared-v1
    kind: openai
    base_url: "https://MYRESOURCE.openai.azure.com/openai/v1"
    api_key_env: AZURE_OPENAI_API_KEY

  - id: azure-openai-realtime
    kind: openai
    endpoint_mode: configured
    auth_header: api-key
    http1_only: true
    base_url: "https://MYRESOURCE.openai.azure.com/openai/realtime"
    api_key_env: AZURE_OPENAI_API_KEY
    query:
      api-version: "2024-10-01-preview"
      deployment: "gpt-realtime"
```

### 11.3 Layer 2: `models` (logical models + routing)

Each key under `models` is a **logical model id** exposed in the API (for example `google/gemini-2.0-flash`). It defines:

| Field | Meaning |
|-------|---------|
| `capabilities` | Required (unless **`capabilities_profile`** is set): normalized tags for **`GET /v1/models`** (**§3.7**). Use **`chat`**, **`realtime`**, **`image`**, **`video`**, **`audio`** on **`models`** as appropriate; **`embedding_models`** rows must include **`embedding`** (often only that tag). |
| `capabilities_profile` | Alternative to inline **`capabilities`**: references **`capability_profiles.<name>`**. Exactly **one** of **`capabilities`** vs **`capabilities_profile`** must be supplied per row (not both). |
| `client_apis` | Optional. Subset of inbound API ids (**`openai_chat`**, **`openai_responses`**, **`openai_images`**, **`openai_videos`**, **`openai_audio_speech`**, **`openai_audio_transcriptions`**, **`gemini_native`**, **`anthropic_messages`**, **`openai_realtime`**, **`ltx_native`**, **`minimax_video`**, …) that **`GET /v1/models`** should list under **`inbound_client_apis`**; omission means infer labels from routing provider kinds. Does **not** gate **`POST`** at runtime. **`kind: xai`** supports the same OpenAI-shaped ids as **`kind: openai`**, plus **`openai_videos`** when the model has **`video`** (see [`xai-adapter.md`](xai-adapter.md)). **`kind: minimax`** advertises **`minimax_video`** (`POST /v2/video_generation`). |
| `upstream_model` | Optional. Model name sent to the vendor if different from the logical id. |
| `allow_fallbacks` | Optional, default true. If false, only one pool pick is attempted and **`fallback`** model list is skipped. |
| `fallback_timeout` | Optional. Overrides **`defaults.fallback_timeout`** for this model (per-attempt / first-byte semantics per §11.4). |
| `routing` | **Target resolution** (**§5.2**): how to pick among **provider accounts** for this logical model. |
| `routing.strategy` | `round_robin`, `weighted`, `random`, or **`pin`** (pool strategy across accounts; not the same as **`sort`** for `auto`). **`pin`** always uses the first YAML account unless an operator sets an ephemeral overlay (**`PUT /v1/admin/routing/{model}`**). |
| `routing.accounts` | List of `{ provider: <id>, weight: <n> }`. Weights optional unless `strategy` is `weighted`. |
| `fallback` | Optional ordered list for **§4** (other logical model ids or overrides on timeout / errors). |

Example: one logical Gemini model that **blends** two virtual accounts with round-robin:

```yaml
capability_profiles:
  gemini_chat: [chat]

models:
  "google/gemini-2.0-flash":
    upstream_model: "gemini-2.0-flash"
    capabilities_profile: gemini_chat
    routing:
      strategy: round_robin
      accounts:
        - provider: gemini-account-a
        - provider: gemini-account-b
```

Weighted example (inline capabilities):

```yaml
models:
  "google/gemini-2.0-flash":
    upstream_model: "gemini-2.0-flash"
    capabilities: [chat]
    routing:
      strategy: weighted
      accounts:
        - provider: gemini-account-a
          weight: 1
        - provider: gemini-account-b
          weight: 3
```

A model can instead name a **single** account (no pool) by listing one entry under `accounts`, or a shorthand in the implementation for `primary_provider: gemini-account-a`.

### 11.4 Other top-level YAML

Typical additions:

- **Server**: `listen` (main HTTP address). Optional **`metrics_listen`**: second listener that serves the **same** Prometheus handler; omit it to use only the main address. **`GET /metrics`** is always registered on the main **`listen`**; `metrics_listen` does not disable metrics on the main port.
- **`router`**: optional **`api_key_env`** / **`admin_api_key_env`** for inbound vs admin keys (**§3.2**).
- **`capability_profiles`**: map of string → list of capability tokens; referenced by **`capabilities_profile`** on **`models`** / **`embedding_models`** rows (**§11.3**, **§11.5**).
- **`speech_voice_profiles_files`**: optional list of extra YAML files whose contents are merged into **`speech_voice_profiles`** at load. Paths are **relative to the main config file** (absolute paths are rejected), and each file holds a bare **`<profile id>: [voices…]`** map with **no** `speech_voice_profiles:` wrapper. A profile id may be defined only once across the main file and all includes — shadowing would make the effective catalog depend on load order, so it is a load error. Use this to keep large vendor catalogs (hundreds of voices) out of the main config. Deployments must ship the referenced files next to the config (see the `voices/` bind mount in `docker-compose.yml`).
- **`speech_param_profiles`**: map of string → vendor-scoped TTS synthesis defaults, referenced by **`speech_params_profile`** on a **`models`** row (or set inline as **`speech_params`**; the two are mutually exclusive). The first-level key is the **vendor** (currently **`volcengine`**, shared by kinds `volcengine` and `volcengine-ark`) because one logical model may fall back across vendors; each adapter reads only its own block, and a block that no routed account can serve is rejected at load. These carry **operational** knobs (sample rate, language, text filtering, watermark, caching) — per-utterance expression belongs on the request body (**`speed`**, **`instructions`**, **`emotion`**, **`emotion_scale`**), which always overrides YAML. Keys, types, and ranges are validated at config load. See [`volcengine-tts-adapter.md`](volcengine-tts-adapter.md).
- **`catalog`**: rows used by **model resolution** when `model: auto` (**§5.1**): candidate logical model ids, metadata for **`sort`** keys: `price`, `latency`, **`context_window`** (larger window sorts first when that key is used).
- **Defaults**: `upstream_timeout` (outer request budget, including admission-queue wait), **`fallback_timeout`** (per-attempt: for **non-streaming** applies to the full upstream round-trip; for **streaming** applies to **time to first byte** before trying the next account or fallback). **`models` entries** may override with `fallback_timeout` and **`allow_fallbacks`** (default true; set false to disable pool walk and model-level fallbacks).
- **Quota** (`routing.accounts[].quota`): names the upstream rate-limit boundary a routing row draws on. Rows sharing a key — in the same model or across models — share **one** gate and one set of sliding windows, which is what two client APIs pointed at the same Vertex project × region × base model actually do. Left empty, a row gets a boundary of its own (`<section>/<model>|<provider>|<kind>`), matching the previous per-account behaviour. The key is lowercase `[a-z0-9._/-]`; its shape is a convention (`<account>/<boundary…>`) rather than a rule, because an Azure boundary is resource × deployment, a Vertex one is project × region × base model, and an ElevenLabs one is the whole account. Azure OpenAI quota is per deployment, so those rows should **not** be merged. The grouping is printed at startup (`quota group` log lines) because merging two independent boundaries halves capacity without any error.
- **`quotas`** / **`quota_defs_file`**: a quota key may also be **defined**, which is where its limits then live: `max_rpm`, `rpm_window`, `max_tpm`, `tpm_window`, plus defaults for `max_concurrency` and `queue_capacity`, an optional `providers` allowlist, `upstream_model`, and a free-text `note`. A row referencing a defined key must **not** also write `max_rpm` / `max_tpm` / windows — two numbers for one boundary drift apart — and must use a provider the definition lists. An explicit key with **no** definition is just a grouping label: the limits still come from the account entries, which then have to agree, since one gate holds one value. `quota_defs_file` loads `providers:` + `quotas:` from a file next to the main config (relative paths only, unknown keys rejected, no shadowing of an inline definition), so several deployments can share one copy of what the vendor allows. Two keys with the same `(providers, upstream_model)` are rejected: one allowance must not be handed out twice.
- **`quota_overrides`**: per-key instance deviations for `max_concurrency` / `queue_capacity` only — those protect this router, not the vendor, so a smaller cluster may run lower. Merge order is override → shared default → whatever the account entries carry, and an explicit `0` (unlimited) is kept distinct from unset. An override naming a key that is neither defined nor referenced is a load error, since a typo would otherwise silently leave the default in place.
- **`cluster.peers`**: the instances that draw on the same vendor accounts as this one, so their spending has to be part of the same windows (**§13.2**). Each entry is `id` (that instance's `cluster.instance_id` — the source label its usage is filed under), `base_url`, `api_key_env` (that peer's inbound credential, presented when calling it), and `enabled` (default false, so an edge can be deployed dark). `cluster.peer_key_env` names *this* instance's inbound credential; enabling any peer makes it and a stable `instance_id` required, because a peer refuses ids it has no entry for. `cluster.broadcast` tunes the exchange: `interval` (1s), `threshold_ratio` (0.02 — exchange early once unreported usage passes that share of a limit, so a burst is not held for a whole tick), `timeout` (2s), `stale_after` (15s, must cover at least two intervals), `stale_clamp_ratio` (0.6), `headroom_ratio` (0.95).
- **`observability`**: `quota_sampling` records every window in-process (**§13.1**); `alerts` runs a fixed rule catalog over those same snapshots and the exchange state (**§13.3**), with only its thresholds (`quota_utilization`, `peer_staleness`, `queue_eta`) and an optional `webhook_url_env` to configure. Both default to on and both work without a database — that only costs history.
- **Providers are resolved by reference**: an entry in `providers` whose id no routing row uses is skipped — its shape is still checked, but its `api_key_env` is not read. That is what lets one shared file carry the union of several deployments' accounts; a provider a row *does* use must still have its credential present, so typos remain load errors. Quota keys defined but unused here only log a warning (another instance may be using them).
- **Admission queue**: every routed account has a FIFO gate; the limits alone decide whether it throttles. An account that sets none of `max_concurrency` / `max_rpm` / `max_tpm` admits every request immediately (no dispatcher goroutine, no wait) but still counts usage, so `GET /v1/admin/overview` and quota sampling report traffic for unlimited rows too. `max_concurrency` limits in-flight requests; `max_rpm` / `max_tpm` are sliding windows over **actual starts** (not future reservations). All four come from the row's resolved quota, so a shared key applies one set of numbers to every row on it. Excess requests wait in `queue_capacity` (0 = unlimited). Size `queue_capacity` by memory and `upstream_timeout` (a waiter that cannot finish before the deadline is wasted), not by a target latency. `max_tpm` is only valid on models that report token usage (`openai_chat`, `openai_responses`, `anthropic_messages`); image/audio/realtime/video models are rejected at load. Token need is estimated from request bytes (EWMA of bytes/token, plus `max_tokens` when present); responses without usage fall back to treating bytes as tokens. Clients should wait or disconnect — not retry on silence — or the queue amplifies load. Successful responses may include **`X-Router-Queue-Wait-Ms`**. `GET /v1/admin/overview` includes live `gates` snapshots.
- Request JSON may also set **`allow_fallbacks`** and **`fallback_timeout`** (duration string, e.g. `"800ms"`) on chat completions and messages bodies; request wins over YAML when present.

### 11.5 `embedding_models` and `capability_profiles`

**`embedding_models`:** Same structural fields as **`models`** for **`upstream_model`**, **`routing`**, optional **`fallback`**, etc. Used **only** by **`POST /v1/embeddings`**. Validation requires that resolved **`capabilities`** include **`embedding`** (use **`capabilities: [embedding]`** or a profile such as **`embedding_only: [embedding]`**).

**`capability_profiles`:** Reduces duplication when many logical ids share the same tag set:

```yaml
capability_profiles:
  openai_chat: [chat]
  vertex_gemini_chat_image: [chat, image]
  embedding_only: [embedding]

models:
  "gemini-3.1-flash-image":
    capabilities_profile: vertex_gemini_chat_image
    routing:
      strategy: round_robin
      accounts:
        - provider: vertex-a
          kind: vertexai-native

embedding_models:
  "text-embedding-3-small":
    capabilities_profile: embedding_only
    upstream_model: text-embedding-3-small
    routing:
      strategy: round_robin
      accounts:
        - provider: openai-prod
```

At startup the loader resolves **`capabilities_profile`** into **`capabilities`** before validation; unknown profile names or specifying **both** **`capabilities`** and **`capabilities_profile`** on the same row are errors.

### 11.6 Loading

- **CLI**: e.g. `hysp-llm-router -config /etc/hysp-llm-router/config.yaml`.
- **Env**: e.g. `HYSP_LLM_ROUTER_CONFIG=/path/to/config.yaml`.
- Validate at startup; fail fast on unknown `provider` references, missing env vars for required keys, missing/invalid **`capabilities`**, duplicate ids across **`models`** and **`embedding_models`**, or **`capabilities_profile`** errors.

### 11.7 Multi-tenant API keys (`account_keys`)

When **`account_keys.enabled: true`** and **`database.dsn_env`** is set (shared with usage tracking):

| Key | Prefix | Scope |
|-----|--------|--------|
| Root admin | env `router.admin_api_key_env` | `GET/POST /v1/admin/accounts`, usage admin API |
| Account admin | `ak-hysp-…` | `GET /v1/account/me`, `POST/GET/PATCH/DELETE /v1/account/keys`, `GET /v1/account/usage`, `GET /v1/account/usage/timeseries` (own account only) |
| Service | `sk-hysp-…` | All business endpoints (`/v1/chat/completions`, …) |
| Portal bootstrap | `pb-hysp-…` | One-time, 120s TTL; minted by root admin (`POST /v1/admin/accounts/{id}/portal-bootstrap`), consumed at `POST /v1/account/portal-bootstrap/consume` (returns `ak-hysp-…`). Not valid on business or account-admin routes. Stored in process memory (hash → account id); future multi-replica may use Redis. |

- Keys are stored as SHA-256 hashes in Postgres (`llm_accounts`, `llm_api_keys`); plaintext returned once on create.
- Hot-path auth uses an in-memory LRU cache (positive TTL 60s, negative 10s); invalid CRC/format rejected without DB.
- **`router.api_key_env`** legacy shared key remains as migration fallback (account id `legacy`).
- Per-account and per-key **`model_allowlist`** (glob): a model must pass **both** layers (AND). Empty list on a layer means no restriction at that layer. Key allowlists can only tighten account limits at runtime; literal key patterns are validated on issuance when the account allowlist is set. Models blocked by allowlist (or unknown to the caller) return **404** with `unknown model "…"` — the same message as an unknown logical model id.
- **`limits`** (`rpm`, `concurrent`, `tokens_per_day`): key-level values override account-level where set.
- Usage rows gain **`account_id`** / **`api_key_id`** when tracking is enabled.

---

## 12. Deployment: GIS (Ghost) integration

[GIS](https://github.com/Z-Ghostshell/ghost-agent-stack) (`gis` repo) already supports **three LLM flavors** with **configurable base URLs** and API keys (`internal/llm/openai.go`, `anthropic.go`, `gemini.go`). The goal is to point those URLs at **hysp-llm-router** and use **one router-issued API key** per flavor (or one shared key, depending on router auth config), without changing Ghost’s `Provider` interface.

### 12.1 What GIS sends today

| Flavor | Env (base URL) | Env (secret) | HTTP surface GIS calls |
|--------|----------------|--------------|-------------------------|
| OpenAI | `OPENAI_BASE_URL` (optional; default `api.openai.com`) | `OPENAI_API_KEY` | `POST …/v1/chat/completions`, `Authorization: Bearer` |
| Anthropic | `ANTHROPIC_BASE_URL` (optional) | `ANTHROPIC_API_KEY` | `POST …/v1/messages`, `x-api-key`, `anthropic-version` |
| Gemini | `GEMINI_API_BASE` or `GEMINI_BASE_URL` | `GOOGLE_API_KEY` (query `?key=`) | **Native** Generative Language API `…:generateContent` / `streamGenerateContent` |

**Implementation requirement:** hysp-llm-router must expose **OpenAI-compatible** `POST /v1/chat/completions` and **Anthropic-compatible** `POST /v1/messages` with the same auth headers GIS already sets. For Anthropic, that means accepting **`x-api-key`** (and `anthropic-version`) on `/v1/messages`, not only `Authorization: Bearer`.

### 12.2 Drop-in: OpenAI and Anthropic via router

Set Ghost’s env to the router’s origin (replace host with your internal service):

| Env | Example value |
|-----|----------------|
| `OPENAI_BASE_URL` | `https://hysp-llm-router.internal/v1` |
| `OPENAI_API_KEY` | `<router API key>` |
| `ANTHROPIC_BASE_URL` | `https://hysp-llm-router.internal` |
| `ANTHROPIC_API_KEY` | `<router API key>` |

GIS builds:

- OpenAI: `{OPENAI_BASE_URL}/chat/completions` (see `OpenAIChatCompletionsURL()`).
- Anthropic: `{ANTHROPIC_BASE_URL}/v1/messages` when base has no `/v1` suffix (see `AnthropicMessagesURL()`).

Configure **hysp-llm-router** YAML so the **`model`** string Ghost sends (see below) matches a **`models`** key in router config.

**Route affinity:** GIS sends **`X-Route-Affinity: <session-key>`** on LLM HTTP requests. The session key is an opaque string generated in GIS (e.g. `agent_id:task_id` for per-task affinity) so iterations, whisper, and consolidation for one task consistently reach the same upstream provider account. Granularity is controlled entirely by GIS; the router only hashes the header value (**§3.5**, **§5.2**).

### 12.3 Gemini upstream: use Ghost’s OpenAI provider (canonical)

Ghost’s **`provider: gemini`** uses **`:generateContent`** (not `chat/completions`). For hysp-llm-router, the supported approach is:

1. Set **`OPENAI_BASE_URL`** / **`OPENAI_API_KEY`** to the router (same as §12.2).
2. In **`agent.md`**, use **`provider: openai`** and a **logical model id** the router maps to Gemini, for example:

   ```markdown
   provider: openai
   model: google/gemini-2.5-flash
   ```

3. Ghost’s OpenAI client sends `POST /v1/chat/completions` with `"model": "google/gemini-2.5-flash"` (or whatever id you configure). **No Ghost code changes** are required if this string matches router YAML.

**Example router fragment** (keys and env names illustrative):

```yaml
providers:
  - id: gemini-a
    kind: google
    base_url: "https://generativelanguage.googleapis.com/..."  # or OpenAI-compat Gemini base
    api_key_env: GOOGLE_API_KEY_A

  - id: gemini-b
    kind: google
    base_url: "https://generativelanguage.googleapis.com/..."
    api_key_env: GOOGLE_API_KEY_B

models:
  "google/gemini-2.5-flash":
    upstream_model: "gemini-2.5-flash"
    capabilities: [chat]
    routing:
      strategy: round_robin
      accounts:
        - provider: gemini-a
        - provider: gemini-b
```

The adapter inside the router translates **Chat Completions** requests to the configured Gemini upstream (OpenAI-compatible Gemini HTTP or native API, per implementation). **`capabilities`** (or **`capabilities_profile`**) must be set so **`GET /v1/models`** exposes the id correctly (**§3.7**, **§11.3**).

**Not in scope for this integration:** pointing **`provider: gemini`** + `GEMINI_*` at the router without changing `agent.md` (would require a **Generative Language–compatible** endpoint on the router).

### 12.4 Doc cross-reference

- Ghost / GIS provider wiring and env vars are documented in the **`gis`** repo: `docs/llm-providers.md` (section **Internal LLM router**).

---

## 13. Shared quotas across instances

### 13.1 Quota observability (`observability.quota_sampling`)

The gates are the only place that knows how close a vendor allowance runs to its
limit, and that state lives in memory. A sampler ticks over every gate
(default every 10s) and keeps a snapshot plus, when `database.dsn_env` is set,
one row per active quota in `llm_quota_samples` (default 24h retention,
`skip_idle` omits quotas with no traffic and no counter movement). Postgres is
optional: without it **`GET /v1/admin/quotas`** still answers from memory and
only history is unavailable. Sampling must never be able to fail a request, so
every write is best-effort and drops are counted, not retried.

Read it through **`GET /v1/admin/quotas`** (live, per `quota_key`, with the
routing rows sharing it), **`…/quotas/meta`** (is history available, and for
what range) and **`…/quotas/timeseries`** (bucketed, same shape as the usage
timeseries). Counters in history are cumulative — difference consecutive buckets
for a rate.

Once quotas are shared across instances (§13.2), a window holds spending this
instance did not do, and the first question about a throttle is whose traffic
caused it. So every window is also reported split by source — `local_*` versus
`peer_*`, plus a per-peer breakdown live — and rows carry the same split into
history. A quota busy only with peer traffic is not idle: it is recorded, because
that row is the explanation for a throttle here. Two numbers are deliberately
kept apart: `max_*` is what the vendor allows and `effective_max_*` is the
reduced ceiling admission actually enforces, while utilization is measured
against `max_*` so the curve tracks real pressure on the account instead of
stepping whenever the clamp moves.

**`?scope=fleet`** adds `by_instance`, attributing the live window to this
instance and each reporting peer. Instances sharing a quota converge on the same
window totals, so history is best read one `instance_id` at a time — a sum across
instances counts the same requests once per instance.

### 13.2 Cross-instance usage exchange (`cluster.peers`)

Each instance limits against its own windows, so several routers pointed at one
vendor account each admit up to the full limit and the vendor sees the sum.
Instances therefore exchange usage: every `broadcast.interval` (and early, once a
quota's unreported usage passes `threshold_ratio` of its limit) each peer is sent
the **delta** since the last successful exchange with it, and folds the reply
back into the same windows admission reads.

What travels is always an activity delta, never a window snapshot: entries age
out on the receiver's own clock, so sending totals would age the same usage
twice. A delta may be negative — a token estimate corrected downward by the real
usage owes the peer a refund. One exchange is a single round trip carrying
deltas **both ways** (the response body brings the receiver's delta back), so an
instance that cannot dial out stays in sync as long as something dials it.
Usage is filed per source, which is what lets the exchange stay correct without
any global clock or coordinator.

Failure degrades to the local view, never to a dropped request:

- A failed exchange hands the drained deltas back to the gates, so nothing is
  lost and nothing is sent twice.
- A delta older than the window it belongs to is dropped rather than sent: those
  requests have aged out of everyone's view, and reporting them would pin a
  window shut for spending nobody is doing.
- Admission runs at `headroom_ratio` (0.95) of each configured limit while any
  peer exists, which absorbs the lag between a peer's spend and our knowing about
  it. When a peer goes silent for `stale_after`, the ceiling tightens further to
  `stale_clamp_ratio` — that peer is probably still spending the quota unseen, so
  admitting at full rate would overshoot the vendor.
- A quota key the local config does not route is ignored on receipt;
  configurations are allowed to differ per cluster.

**`POST /v1/peer/usage`** is the endpoint, authenticated with `X-Peer-Key`
against `cluster.peer_key_env` — never the client or admin key, because a
credential shared between routers has to be revocable without taking down client
traffic. Each instance owns exactly one inbound key and peers reference it
through their own `peers[].api_key_env`, so keys rotate one at a time. A body
whose `instance_id` is not an enabled peer is refused, which keeps a
decommissioned router from holding down a quota it no longer draws on. The
endpoint is registered only when a peer is enabled.

**`GET /v1/admin/peers`** reports the local view: per peer whether it has ever
answered, when it was last heard from, the last error, exchange and applied-quota
counts, and the fleet-wide `limit_scale` currently in force. It answers
`enabled: false` rather than an error when no peer is configured, since "nobody
is federated" is the thing most often being checked.

### 13.3 Built-in alerting (`observability.alerts`)

Sampling answers "what is happening"; something still has to notice. That
something is in-process for the same reason the sampling is: three instances,
three databases, and no external monitoring stack to depend on. Each instance
evaluates its own view every `interval` over the sampler's snapshot and the
exchange state.

The catalog is **fixed** and only its thresholds are configurable. There is no
expression language, because the failures worth alerting on here are known and
few, and a generic engine would be a second system to operate:

| Rule | Severity | Meaning |
|------|----------|---------|
| `peer_stale` | critical | A peer that was reporting went quiet, so shared quotas are being spent unseen. |
| `peer_unreachable` | critical | An enabled peer has never answered — wrong URL, missing key, or no route. |
| `peer_unknown_quota_key` | warning | A peer reports keys this instance does not route: the configs disagree. |
| `peer_no_contribution` | warning | A peer exchanges normally but reports nothing while we have traffic. |
| `upstream_throttling` | warning | A breaker is tripping: the vendor is refusing traffic. |
| `quota_utilization_high` | warning | A quota is running near its configured limit. |
| `queue_eta_high` | warning | The admission wait is longer than callers will sit through. |
| `quota_samples_dropped` | warning | The sampler is dropping rows, so history has gaps. |

The peer rules outrank the rest deliberately. Every other condition is visible
from the request path — throttles, queueing, breaker trips — but a broken
exchange looks like nothing at all while limiting silently reverts to
per-instance and the vendor sees the sum.

Two rule shapes, and `for` means the opposite thing in each. A **gauge** compares
a value against a threshold: the condition must hold for `for` before it fires
(a dip resets the timer, so only sustained breaches wake anyone) and it resolves
as soon as the value comes back. A **counter** watches a cumulative total: any
movement fires at once, since a counter that only goes up is already evidence,
and `for` is instead the quiet period before it resolves. Counters also ignore
whatever total they find on the first pass — that describes something that
happened before this process started.

Rules avoid raising the same fault twice: a peer that has never answered is
reported as unreachable and not also as stale, a silent peer is not also accused
of contributing nothing, and an unlimited quota is never "near its limit". The
no-contribution rule only applies while this instance has local traffic,
otherwise an idle fleet would alert about itself.

Each transition goes three places, in this order of dependency: a structured log
line (`quota.alert_firing` / `quota.alert_resolved`), a row in
`llm_router_alert_events`, and — if `webhook_url_env` is set — a POST to that
URL. Only the log is unconditional. Persistence and delivery are asynchronous and
drop rather than retry, so a full disk or a dead webhook cannot slow down
evaluation, and the transition is never lost entirely because the log already has
it.

**`GET /v1/admin/alerts`** returns what is firing (critical first, longest-running
first within a severity), recent transitions, and the catalog itself with each
rule's description — so a UI can explain an alert without hardcoding the rules,
and an operator can see what is watched at all.

---

This document is the **design anchor** for scope; update it when milestones or non-goals change.

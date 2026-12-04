# Voice consolidation design

This note specifies how **hysp-llm-router** becomes the single control plane for **voice cloning**, the **voice library**, and **multi-provider voice routing** — folding logic that lives today in the Python libs ``libs/voice-db`` and ``libs/inworld-ai`` into the router.

For the broader router design (routing pools, accounts, usage), see [`design.md`](design.md). For the per-vendor speech adapters this builds on, see [`inworld-audio-adapter.md`](inworld-audio-adapter.md), [`xai-adapter.md`](xai-adapter.md), and [`elevenlabs-adapter.md`](elevenlabs-adapter.md).

Status: **phase-1 implemented** (Inworld clone + design/publish, registry, routes). ElevenLabs/Fish adapters, the portal UI, and the caller migration are still pending — see [Rollout](#rollout).

Implemented in this repo:

- Registry store `llm_voices` — ``internal/voices``.
- Provider-workspace registry (config `provider_workspaces`) — [`internal/config/voice_workspaces.go`](../internal/config/voice_workspaces.go).
- Inworld clone / design / publish / delete adapters — [`internal/upstream/inworld_voice_mgmt.go`](../internal/upstream/inworld_voice_mgmt.go).
- Voice routes + ephemeral preview flow — [`internal/api/voices.go`](../internal/api/voices.go).
- `sub_owner` on the auth identity via the trusted `X-Sub-Owner` header — [`internal/accounts/identity.go`](../internal/accounts/identity.go), [`internal/api/auth.go`](../internal/api/auth.go).

---

## Goals

- **One place** to clone voices, manage a voice library, and synthesize — across **Inworld**, **ElevenLabs**, and **Fish Audio** (Inworld first; the other two follow the same surface).
- Reuse the router's existing **account / API-key / usage / dashboard** machinery so voices ride the same tenancy, tracking, and portal.
- Retire the Python **`voice-db`** + **`inworld-ai`** libraries in favor of a **thin Python SDK** over the router's HTTP API, eliminating the current library→app dependency inversion (`voice-db` reaches back into caller's `cloned_voices` table).

## Non-goals (for phase 1)

- **Azure Neural / MAI-Voice-2** voices are **dropped from the router**. They stay reachable through the thin Python client's direct `azure-speech` path for the few callers that need them.
- **Local Qwen-TTS voice design** stays in the Python client as a documented exception — the router never learns about it.
- **Zero-shot inline cloning** (Fish `references`, per-request reference audio) is a future `/v1/audio/speech` extension, **not** part of the stored-voice registry.

---

## Two planes: consumer vs. provider

The core new job of the router is to **map between two separate planes**. Keeping them separate is what makes "which account clones into which vendor workspace, and who can see the result" tractable.

| Plane | Question it answers | Where it lives |
|-------|---------------------|----------------|
| **Consumer plane** | *Who asked to clone? Who owns the voice? Who can see it? Who pays?* | Existing `llm_accounts` / `llm_api_keys` + a new **`sub_owner`** dimension. |
| **Provider plane** | *Which upstream vendor credential/workspace does the voice physically live in?* | New **`llm_provider_workspaces`** registry (replaces the env-alias `WorkspaceManager`). |

A clone request flows: **consumer identity** → router picks a **provider workspace** (clone target for that vendor) → clone upstream → **register** the resulting voice with `owner = consumer`, `provider_binding = (vendor, workspace, vendor_voice_id)`, and a `visibility`.

### Consumer identity and `sub_owner`

caller is **first-party and trusted**. It maps to **exactly one** router account. Its own workspaces are carried as a **`sub_owner`** value (= caller `workspace_id`) that caller passes explicitly on each server-to-server call. The router trusts caller to set `sub_owner` honestly and to keep per-workspace voices from leaking into each other.

- **Portal users** (phase 2) are caller-app **developers** (us). They manage voices scoped to their own account, with `sub_owner` empty — the clean per-account path.
- **caller end users** are our **customers** (many), represented as `sub_owner` values under the single caller account.

So `sub_owner` is **optional**: present for caller's many-workspaces case, absent for the portal's one-account case. The same registry serves both.

### Visibility

Three levels, replacing today's `source = "EXAMPLE"` / `catalog = "example"` tag hack:

| Visibility | Who can see it |
|------------|----------------|
| **`private`** | One `sub_owner` (one caller workspace). |
| **`account`** | All `sub_owner`s within the owning account (today's "Example / shared-with-everyone" case inside caller). |
| **`global`** | Across accounts — a true public library (room to grow; not required for phase 1). |

---

## Provider-workspace registry

Cloned voices must physically live in a **vendor-side workspace/account** with credentials. Rather than the env-alias scan in `voice-db`'s `WorkspaceManager`, the router keeps a small **static** registry (config-driven, 1–2 per vendor). Vendor workspaces hold **500+ voices**, so a single shared clone target per vendor is sufficient for now; a capacity-aware pool allocator is deferred.

```yaml
provider_workspaces:
  - id: inworld_clone_a
    vendor: inworld
    role: clone_target            # clone_target | shared_pool | public
    api_key_env: INWORLD_API_KEY_A
    workspace_id: "ws-uuid"       # vendor-side workspace id (Inworld); or workspace_id_env to read from env
  - id: eleven_clone_a
    vendor: elevenlabs
    role: clone_target
    api_key_env: ELEVENLABS_API_KEY
  - id: fish_clone_a
    vendor: fish
    role: clone_target
    api_key_env: FISH_API_KEY
```

`base_url` and `auth_header` default per vendor (Inworld `basic`, ElevenLabs `xi-api-key`, Fish `bearer`); override either if needed. An empty `provider_workspaces` block is valid — clone/design routes then return `503` until a clone target is configured.

Isolation between caller workspaces is by **`sub_owner` filtering in `llm_voices`**, not by separate vendor workspaces — mirroring today's Inworld model (one workspace, filter by workspace_id).

---

## Data model (new Postgres tables)

Voices ride the existing usage plane; only two new tables are needed.

### `llm_voices` — the canonical voice registry (source of truth)

| Column | Notes |
|--------|-------|
| `id` | Router voice id (opaque). The **single** id space clients use. |
| `owner_account_id` | FK → `llm_accounts`. |
| `sub_owner` | Nullable. caller `workspace_id`; empty for portal-owned voices. |
| `visibility` | `private` \| `account` \| `global`. |
| `origin` | `clone` \| `design` \| `import` \| `system`. |
| `status` | `active` \| `training` \| `failed`. Async clones (EL PVC, Fish) start `training`. |
| `vendor` | `inworld` \| `elevenlabs` \| `fish`. |
| `provider_workspace_id` | FK → the provider-workspace registry entry. |
| `vendor_voice_id` | The upstream handle (Inworld `voiceId`, EL `voice_id`, Fish model `_id`). |
| `display_name`, `description`, `tags` | Denormalized metadata. |
| `gender`, `age`, `accent`, `languages` | **Structured** columns for filtering, even though vendors take free-text prompts. |
| `created_at`, `updated_at`, `deleted_at` | Soft delete via `deleted_at`. |

`(vendor, provider_workspace_id, vendor_voice_id)` is unique. Resolving a router `id` → `provider_binding` at synth time **collapses the three legacy Inworld ID spaces** (`subaru`, `example__subaru`, `{uuid}__subaru`) into one.

### `llm_provider_workspaces` — the provider plane

Materializes the YAML `provider_workspaces` block above (or lives purely in config if we prefer no table). Columns: `id`, `vendor`, `credential_env`, `workspace_ref`, `role`, `capacity`, `disabled`.

### Usage

Add `voice_id` to `llm_usage_records` so per-voice synthesis is trackable in the existing dashboard. No new usage table.

---

## Unified voice API

New routes, OpenAI-adjacent, under the existing audio surface. `POST /v1/audio/speech` is **unchanged on the wire** but its voice resolution now goes through `llm_voices` → `provider_binding`.

| Route | Purpose |
|-------|---------|
| **`POST /v1/audio/voices`** | **Create** a voice. Discriminated by `origin`: `clone` (multipart audio) or `design` (materialize a picked preview). |
| **`POST /v1/audio/voices:design`** | Prompt → ephemeral preview candidates (see [Voice design](#voice-design-designpicksave)). |
| **`GET /v1/audio/voices`** | **List** — registry (owned + `account` + `global`, filtered by caller + `sub_owner`) unioned with vendor **system** voices. Supersedes today's static-YAML / Inworld-proxy list. |
| **`GET /v1/audio/voices/{id}`** | Get one; includes `status` for async clones. |
| **`PATCH /v1/audio/voices/{id}`** | Edit metadata. |
| **`DELETE /v1/audio/voices/{id}`** | Soft delete locally + best-effort upstream delete. |
| **`POST /v1/audio/voices/{id}/visibility`** | Flip `private`/`account`/`global`. Admin-gated. |
| **`POST /v1/audio/speech`** | Unchanged; resolves `voice` → registry → provider binding. |

### Cloning (audio → persistent voice)

All three vendors unify onto `POST /v1/audio/voices` with `origin=clone`, `multipart/form-data`, and a `mode: instant | professional`.

| | Inworld | ElevenLabs | Fish |
|---|---------|-----------|------|
| Upstream | `POST /voices/v1/workspaces/{ws}/voices:clone` | `POST /v1/voices/add` (IVC) | `POST /model` (`train_mode: fast`) |
| Samples | 1–3, base64 in JSON | up to ~25, multipart | 1+, multipart; optional transcripts |
| Sync/async | sync | IVC sync; **PVC** = create→add-samples→train→poll | `state: created→training→trained` |
| Handle | `voiceId` | `voice_id` | model `_id` |
| Auth | `Authorization: Basic <rawkey>` | `xi-api-key: <key>` | `Authorization: Bearer <key>` |

- `mode=instant` → Inworld clone / EL IVC / Fish fast model; row is written `status=active` (Inworld/IVC) or `status=training` (Fish, until `trained`).
- `mode=professional` → EL **PVC** (create → add samples → train). Row starts `status=training`; the router polls `GET /v1/voices/{id}` `fine_tuning_state` and flips to `active`/`failed`. Inworld/Fish reject `professional` for now.
- The create **response always carries `status`**, so clients handle async uniformly even when Inworld fills it instantly.

### Voice design (design → pick → save)

Modeled on **ElevenLabs' two-phase** shape (the most mature), which you asked to target. Design produces **ephemeral previews**; a second call **materializes** the chosen one into `llm_voices`.

| | Inworld | ElevenLabs | Fish |
|---|---------|-----------|------|
| Design | `voices:design` → ≤3 drafts | `POST /v1/text-to-voice/design` → previews | `POST /v1/voice-design` → candidates |
| Preview handle | real `voiceId` | `generated_voice_id` + base64 | **base64 audio only — no id** |
| Save | `voices/{id}:publish` (metadata only) | `POST /v1/text-to-voice` w/ `generated_voice_id` | **none — re-feed audio into `POST /model`** |

The snag: Inworld and ElevenLabs hand back a **vendor-side handle** per preview, so "save" is cheap and audio-free. **Fish is stateless** — the preview is only base64 audio; persisting it means re-uploading that audio as a clone.

**Mechanism — ephemeral previews, no durable drafts.** The router does **not** persist drafts in `llm_voices` (honoring "the Go layer doesn't own draft/design state"). Instead it reuses the existing in-memory TTL KV (``internal/kvstore``, already used for one-time portal-bootstrap tokens):

1. `POST /v1/audio/voices:design` calls the vendor, returns candidates each with a **router-issued opaque `preview_id`** (TTL ~30 min) plus preview audio for the client to play.
2. Behind each `preview_id` the router stashes a discriminated handle:
   - Inworld / ElevenLabs → `{kind: vendor_handle, vendor, value: voiceId|generated_voice_id}`.
   - Fish → `{kind: audio, vendor, value: <preview audio bytes>}`.
3. `POST /v1/audio/voices` with `origin=design, preview_id=…` materializes it:
   - Inworld → `:publish`; ElevenLabs → text-to-voice save; Fish → `POST /model` with the cached audio.
   - Only **this** step writes a durable `llm_voices` row.

The unified API accepts **structured** attribute hints (gender/age/accent) and composes them into the vendor's free-text prompt, while storing them as real columns for filtering.

---

## Normalization the adapter layer must absorb

Confirmed against current vendor docs:

- **Auth**: Inworld `Authorization: Basic <rawkey>` (not base64 creds), ElevenLabs `xi-api-key`, Fish `Authorization: Bearer` **plus a required `model:` HTTP header** (model selected by header, not body). The router's per-provider auth injection ([`applyProviderHTTPAuth`](../internal/upstream/inworld_audio.go)) already handles header-style auth; extend it for Fish's header-model quirk.
- **Output shapes**: TTS returns **binary** everywhere; **design** returns JSON + base64. The router already base64-decodes Inworld audio, so this pattern exists.
- **Attributes**: none of the three take structured gender/age on design — all free-text prompt. Compose on the way out; store structured on the way in.

---

## Implementation entry points

- Adapters: extend `ForwardAudioSpeech` dispatch in [`internal/upstream/forward.go`](../internal/upstream/forward.go); implement clone/design per vendor (pattern: [`inworld_audio.go`](../internal/upstream/inworld_audio.go), [`xai_audio.go`](../internal/upstream/xai_audio.go); the **ElevenLabs 501 stub** [`elevenlabs_audio.go`](../internal/upstream/elevenlabs_audio.go) is the template).
- Capability gates: [`internal/upstream/kind_route.go`](../internal/upstream/kind_route.go).
- Routing: [`internal/router/engine.go`](../internal/router/engine.go) (`RouteAudioSpeech` and new voice routes).
- Registry + provider-workspace store: new package under `internal/` (alongside ``internal/accounts`` and ``internal/usage``).
- Ephemeral previews: ``internal/kvstore``.
- HTTP routes + auth: [`internal/api/server.go`](../internal/api/server.go), [`internal/api/auth.go`](../internal/api/auth.go).

---

## Rollout

1. **Router core.** `llm_voices` + provider-workspace registry + **Inworld** clone/design + the new `/v1/audio/voices*` routes. Standalone; no caller dependency.
2. **Portal Voices UI.** Per-user (caller-app developers) clone + library management in the account portal.
3. **ElevenLabs + Fish adapters.** Clone + design + synth behind the same surface. EL adds PVC/async; Fish adds re-upload-on-save.
4. **Migrate caller.** Swap `voice-db` / `inworld-ai` for the thin Python SDK. Backfill existing `cloned_voices` → `llm_voices`. caller keeps a **denormalized read cache** (metadata + `workspace_id → router voice id` mapping), refreshed on create/update/delete, so its casting/production pipelines stay fast and survive a router blip. The cache shrinks over time as more responsibility moves to the router; the router stays the source of truth.

---

## Open questions

- **Provider-workspace registry: table vs. pure config?** Static YAML is simpler and matches "1–2 per vendor"; a table is needed only once operators must add clone targets without a redeploy. Lean config for phase 1.
- **Capacity/pool allocator.** Deferred while a single clone target per vendor holds 500+ voices. Revisit if any vendor's per-workspace cap bites.
- **`import` origin.** Phase-4 backfill of caller's Example bulk-import voices maps to `origin=import`; confirm those land as `visibility=account` (or `global`).
- **PVC exposure.** Whether to surface `mode=professional` in phase 3 or keep EL to IVC first.

---

## Vendor documentation (source of truth)

Treat each vendor's own docs as authoritative for request/response shapes, enums, and limits; this file only defines the router's unified mapping.

| Vendor | Key docs |
|--------|----------|
| **Inworld** | [Models](https://docs.inworld.ai/models) · [TTS](https://docs.inworld.ai/api-reference/ttsAPI/texttospeech/synthesize-speech) · [List voices](https://docs.inworld.ai/api-reference/voiceAPI/voiceservice/list-voices) |
| **ElevenLabs** | [IVC create](https://elevenlabs.io/docs/api-reference/voices/ivc/create) · [PVC create](https://elevenlabs.io/docs/api-reference/voices/pvc/create) · [Voice design](https://elevenlabs.io/docs/api-reference/text-to-voice/design) · [Create from preview](https://elevenlabs.io/docs/api-reference/text-to-voice/create) · [TTS](https://elevenlabs.io/docs/api-reference/text-to-speech/convert) · [List voices](https://elevenlabs.io/docs/api-reference/voices/search) |
| **Fish Audio** | [TTS](https://docs.fish.audio/api-reference/endpoint/openapi-v1/text-to-speech) · [Voice design](https://docs.fish.audio/api-reference/endpoint/openapi-v1/voice-design) · [Create model](https://docs.fish.audio/api-reference/endpoint/model/create-model) · [List models](https://docs.fish.audio/api-reference/endpoint/model/list-models) |

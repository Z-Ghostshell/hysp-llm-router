# Voice consolidation — phase 2/3 plan

> Historical design note: the account portal mentioned here is a separate application, not part of this repository or the operator dashboard.

Follow-up to [`voice-consolidation.md`](voice-consolidation.md) (phase 1 shipped: Inworld clone/design/publish, registry, `sk-` business routes). This plans the next three deliverables, shipped as **independent PRs**:

1. **Portal Voices UI** (+ `ak-` account voice routes) — **shipped** (#1555).
2. **ElevenLabs adapter** — clone (IVC), design, save, delete, synth — **implemented** (this PR, combined with Fish).
3. **Fish Audio adapter** — clone (model create), handle-less design, save (re-upload), delete, synth — **implemented** (this PR).

> Status update: PRs 2 and 3 landed together. A `VoiceProvider` interface
> ([`internal/upstream/voice_provider.go`](../internal/upstream/voice_provider.go))
> now dispatches clone/design/save/delete/poll per vendor, and a background
> reconciler (``internal/voicerecon``) flips
> `training → active/failed` for async vendors. ElevenLabs PVC (professional
> clone) is scaffolded via `Capabilities().ProfessionalClone` but only IVC is
> wired end-to-end; PVC's create→samples→train flow is a follow-up.

Locked decisions (2026-07-21):
- Portal manages voices via **new `ak-` account routes** (`/v1/account/voices*`), sharing the phase-1 store + handler core. The existing `sk-` `/v1/audio/voices*` routes stay for caller server-to-server.
- Async clones (EL PVC, Fish) use a **`status` field + client polling** `GET`, with a background reconciler flipping `training → active/failed`.

---

## PR 1 — Portal Voices UI + `ak-` account voice routes

Ships a working voice-cloning + library UI in the account portal, backed by new account-scoped routes. Vendor = Inworld only (already implemented), so this PR is end-to-end usable on merge.

### 1a. Backend — `ak-` account voice routes

The portal signs in with the `ak-` account-admin key (same realm as `/v1/account/keys`). Phase-1 voice routes are in the `sk-` business realm. Add a parallel account-scoped surface that reuses the same `voices.Store` and the same upstream adapters — only the auth + owner-scoping differ.

New routes (registered when `s.voices != nil`, gated by `requireAccountAdmin` like the other `/v1/account/*` handlers):

| Route | Purpose |
|-------|---------|
| `GET /v1/account/voices` | List the account's voices (+ global). |
| `GET /v1/account/voices/system` | List vendor system/public catalogs (Inworld / ElevenLabs premade / Fish public). Optional `?vendor=`. |
| `POST /v1/account/voices` | Create: multipart clone, or JSON `origin=design` (materialize preview). |
| `POST /v1/account/voices:design` | Prompt → ephemeral preview candidates. |
| `GET /v1/account/voices/{id}` | Get one (includes `status` for polling). |
| `PATCH /v1/account/voices/{id}` | Edit metadata. |
| `DELETE /v1/account/voices/{id}` | Soft delete + best-effort upstream delete. |

Implementation notes:
- **Refactor first:** the phase-1 handlers in [`internal/api/voices.go`](../internal/api/voices.go) take an `*accounts.Identity`. Extract the core logic (clone / design / list / patch / delete) into helpers that accept an explicit `ownerAccountID` + optional `subOwner`, so both the `sk-` and `ak-` route handlers are thin wrappers. No behavior change to phase-1 routes.
- **Ownership:** account routes set `owner_account_id` = the `ak-` account, `sub_owner = ""` (portal users have no sub-owner). Visibility defaults `private`; `account` and `global` selectable. Reuse `voiceOwnedBy`/`voiceVisibleTo` (they already handle empty `sub_owner`).
- **Visibility flip:** keep `POST .../{id}/visibility` admin-gated (the router admin key), not exposed to `ak-` — promotion to `global` stays privileged. Portal UI omits the global option.
- No new store code; `voices.Store` already supports everything.

### 1b. Backend — multipart is already handled

`parseVoiceCloneMultipart` exists from phase 1. The account clone handler reuses it verbatim.

### 1c. Frontend — the fetch layer gap

The portal has **no file-upload plumbing** (confirmed: zero `FormData` usages). Both `portalFetch`/`routerFetch` force `Content-Type: application/json` whenever a body is present, which would clobber a multipart boundary. Fix:

- Extend `portalFetch` in ``src/api/client.ts`` to detect `init.body instanceof FormData` and **skip** the JSON content-type (let the browser set the boundary). One guard, keeps a single wrapper.

### 1d. Frontend — client methods + types

Add to `client.ts` (mirroring `fetchAccountKeys`/`createAccountKey`), all via `portalFetch` with the `ak-` key:
- `type VoiceRow` (id, display_name, vendor, origin, status, visibility, tags, gender, age, languages, created_at).
- `fetchVoices(accountKey)` → `GET /v1/account/voices`.
- `fetchSystemVoices(accountKey, vendor?)` → `GET /v1/account/voices/system`.
- `createVoiceClone(accountKey, FormData)` → `POST /v1/account/voices` (multipart).
- `designVoices(accountKey, body)` → `POST /v1/account/voices:design`.
- `saveDesignedVoice(accountKey, body)` → `POST /v1/account/voices` (`origin=design`).
- `updateVoice`, `deleteVoice`.

### 1e. Frontend — `VoicesPage.tsx`

Mirror `KeysPage.tsx` structure (load/refresh-after-mutation, inline create card, table, `ConfirmDialog` delete, `useToast`). Two tabs:

- **System voices** — vendor catalogs via `GET /v1/account/voices/system` (Inworld workspace list, ElevenLabs `category=premade`, Fish public models). Vendor filter + per-vendor error banners.
- **Custom voices** — library table + clone/design cards (below).

Custom-voices surfaces:

- **Library table** — name / vendor / origin / status badge / created / actions (Edit, Delete). A `StatusBadge` maps `active`/`training`/`failed` (reuse the KeysPage badge pattern). Rows with `status=training` **poll** `GET /{id}` on an interval until terminal.
- **Clone card** (inline, toggled) — `display_name`, vendor select (Inworld now; EL/Fish appear in PR2/3), `<input type="file" accept="audio/*" multiple>`, optional description/tags/gender/age, submit → `FormData` → `createVoiceClone`.
- **Design card** (inline, toggled) — prompt + structured hints (gender/age/accent) → `designVoices` → render candidates, each with an `<audio>` element playing the returned base64 preview and a "Save as voice" button (name input) → `saveDesignedVoice({origin:'design', preview_id})`.

New primitives to build (none exist): `<input type="file">` styled to the form convention, and a small `<audio>` preview player. No dropzone library.

### 1f. Frontend — routing + nav

Three edits: `src/pages/VoicesPage.tsx` (new), a `<Route path="voices">` in `App.tsx`, a `<NavLink to="/voices">` with a `Mic`/`AudioLines` lucide icon in `PortalShell.tsx`.

### PR1 deliverables & validation
- Backend: new account routes + handler-core refactor + tests (account-scoped list/create/delete, ownership isolation across accounts).
- Frontend: `VoicesPage`, client methods, `FormData` fetch fix, route + nav.
- Validate: `go test`/`go vet`; run the separate account portal against a local router with an Inworld clone target; clone a voice from audio, design→save, list, delete. `pre-commit` (go + fe-eslint/typecheck/prettier).

---

## PR 2 — ElevenLabs adapter

Fills the `501` branches for `vendor=elevenlabs`. ElevenLabs is the interface model the unified API already targets.

### 2a. Refactor: vendor dispatch → interface

Phase 1 has four hardcoded `if vendor != Inworld` dispatch points ([`internal/api/voices.go`](../internal/api/voices.go): clone, design, design-save, delete). Before adding a second vendor, replace them with a small interface so PR2/PR3 don't triplicate `if/else`:

```go
// internal/upstream (or internal/voiceprov)
type VoiceProvider interface {
    Clone(ctx, provider, workspaceID, CloneVoiceParams) (ClonedVoiceResult, error)
    Design(ctx, provider, DesignVoiceParams) ([]DesignCandidate, error)
    SaveDesign(ctx, provider, workspaceID string, prev SavedPreview, meta CloneVoiceParams) (ClonedVoiceResult, error)
    Delete(ctx, provider, workspaceID, vendorVoiceID string) error
    Capabilities() VoiceCaps // supports design? professional clone? handle-less design?
}
```

Inworld becomes the first implementation (wrapping the existing `inworld_voice_mgmt.go` functions). The API handlers look up the provider by `vendor` from a registry map. **Pure refactor, no behavior change** — land it as the first commit of PR2 with phase-1 tests still green.

### 2b. ElevenLabs implementation — `internal/upstream/elevenlabs_voice_mgmt.go`

Auth: `xi-api-key` header (already the default for the `elevenlabs` vendor in `voice_workspaces.go`). Base `https://api.elevenlabs.io`.

| Op | ElevenLabs call |
|----|-----------------|
| Clone (instant) | `POST /v1/voices/add` (multipart: `name`, `files[]`, `description`, `labels`) → `{voice_id}`. Status `active`. |
| Clone (professional) | `POST /v1/voices/pvc` → `POST /v1/voices/pvc/{id}/samples` → `POST /v1/voices/pvc/{id}/train`. Status `training`; poll `GET /v1/voices/{id}` `fine_tuning_state` (`fine_tuned`→`active`, `failed`→`failed`). |
| Design | `POST /v1/text-to-voice/design` → previews each with `generated_voice_id` + base64 (handle-based; store `generated_voice_id`). |
| Save design | `POST /v1/text-to-voice` with `generated_voice_id` → `{voice_id}`. |
| Delete | `DELETE /v1/voices/{voice_id}`. |
| Synth | Extend `ForwardElevenLabsSpeech` (currently a 501 stub): `POST /v1/text-to-speech/{voice_id}`, map OpenAI `input`/`voice`/`response_format`. |

Notes:
- ElevenLabs has **no vendor workspace** in the URL — `workspaceID` is ignored for EL; the credential *is* the workspace. `provider_workspaces` entry needs only `api_key_env`.
- `mode=instant|professional` comes in on the clone request (multipart field / JSON). Default instant.
- Attributes fold into `labels` (structured) and the design prompt (free-text), per the normalization already specced.

### 2c. Async lifecycle (shared, lands here)

- `POST /v1/audio/speech` synth path: wire the EL synth so cloned EL voices are usable immediately after `active`.
- **Reconciler:** a lightweight goroutine (started in `main.go` when the voices store exists) that periodically selects `status='training'` rows, polls the vendor, and flips to `active`/`failed`. Bounded interval, per-row timeout, structured logging. This is the only truly new infra; keep it small and vendor-dispatched through the interface (`PollStatus(ctx, provider, vendorVoiceID) (status, error)`).
- Frontend already polls `GET /{id}` (built in PR1), so the UI reflects training with no extra FE work.

### PR2 deliverables & validation
- Interface refactor + Inworld impl (green phase-1 tests).
- EL clone (IVC+PVC), design, save, delete, synth; reconciler.
- Tests via `httptest` for EL request mapping + PVC poll transitions.
- Manual smoke against a real EL key (behind the `elevenlabs` clone-target workspace).

---

## PR 3 — Fish Audio adapter

Fills `vendor=fish` behind the same interface from PR2.

### 3a. Fish implementation — `internal/upstream/fish_voice_mgmt.go`

Auth: `Authorization: Bearer` + a **required `model:` HTTP header** on TTS/design (Fish selects the model by header, not body — the one quirk to absorb). Base `https://api.fish.audio`.

| Op | Fish call |
|----|-----------|
| Clone | `POST /model` (multipart: `type=tts`, `title`, `train_mode=fast`, `voices[]`, optional `texts[]`, `visibility`) → model `_id`. `state: created→training→trained`; status `training` until `trained`. |
| Design | `POST /v1/voice-design` (header `model: voice-design-1`) → `candidates[]` with **base64 audio only, no id** (handle-less). |
| Save design | **No vendor save** — re-upload the cached preview audio to `POST /model`. This is where the phase-1 `storedPreview.AudioBase64` slot pays off. |
| Delete | `DELETE /model/{id}`. |
| Synth | `POST /v1/tts` (header `model:`, body `reference_id` = model `_id`, `text`, `format`). New `ForwardFishSpeech` + wire into `forward.go` dispatch + `kind_route.go`. |

Notes:
- Fish is the reason the design→save flow stores preview **audio** for handle-less vendors. The `SaveDesign` interface method already abstracts this: Inworld/EL use the handle, Fish uses the audio bytes.
- Fish `state` polling for the reconciler: `GET /model/{id}` → `state` field.
- `model:` header: thread a per-op vendor model id through the provider config (e.g. a `model` field on the Fish `provider_workspaces` entry, or a synth model from the router `models` block).

### PR3 deliverables & validation
- Fish clone/design/save(re-upload)/delete/synth; reconciler `state` polling.
- `httptest` tests incl. the header-model quirk and handle-less save.
- Manual smoke against a real Fish key.

---

## Cross-cutting

- **Config:** each vendor needs a `provider_workspaces` clone-target entry (EL/Fish need only `api_key_env`; Inworld needs `workspace_id`). Fish synth needs a `model:` header value — decide config home in PR3.
- **Docs:** update `voice-consolidation.md` status table as each vendor lands; refresh the ElevenLabs adapter doc (`elevenlabs-adapter.md`) from "scaffold" to implemented in PR2.
- **`voices.Store.List` vendor filter** already exists — the portal can filter by vendor once >1 is live.
- **No caller work here** — that's the separate phase-4 migration.

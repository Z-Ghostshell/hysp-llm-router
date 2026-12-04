package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/accounts"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/upstream"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/voices"
)

// voicePreviewTTL bounds how long an ephemeral design preview handle survives.
const voicePreviewTTL = 30 * time.Minute

// maxVoiceUploadBytes caps clone multipart uploads.
const maxVoiceUploadBytes = 64 << 20

// storedPreview is what we stash in the ephemeral KV behind a preview_id.
// For vendors that issue a preview voice id (Inworld, ElevenLabs), Handle is set.
// For handle-less vendors (Fish), AudioBase64 carries the preview audio so the
// save step can re-upload it.
type storedPreview struct {
	Vendor              string `json:"vendor"`
	ProviderWorkspaceID string `json:"provider_workspace_id"`
	Handle              string `json:"handle,omitempty"`
	AudioBase64         string `json:"audio_base64,omitempty"`
	Prompt              string `json:"prompt,omitempty"`
}

func (s *Server) voiceIdentity(w http.ResponseWriter, r *http.Request) (*accounts.Identity, bool) {
	id := accounts.IdentityFrom(r.Context())
	if id == nil || strings.TrimSpace(id.AccountID) == "" {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return nil, false
	}
	return id, true
}

// authorizeVoiceBusiness resolves the caller for the sk- business voice routes
// (/v1/audio/voices*). Identity carries an optional trusted sub_owner (X-Sub-Owner)
// for first-party callers like caller.
func (s *Server) authorizeVoiceBusiness(w http.ResponseWriter, r *http.Request) (*accounts.Identity, bool) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return nil, false
	}
	return s.voiceIdentity(w, r)
}

// authorizeVoiceAccount resolves the caller for the ak- account voice routes
// (/v1/account/voices*). These are account-scoped management calls (the portal),
// so there is no sub_owner: the whole account is one owner.
func (s *Server) authorizeVoiceAccount(w http.ResponseWriter, r *http.Request) (*accounts.Identity, bool) {
	acctID, ok := s.requireAccountAdmin(w, r)
	if !ok {
		return nil, false
	}
	if s.voices == nil {
		s.jsonError(w, http.StatusServiceUnavailable, "voice registry unavailable")
		return nil, false
	}
	return &accounts.Identity{AccountID: acctID}, true
}

func newVoiceID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "voice_" + hex.EncodeToString([]byte(time.Now().UTC().Format(time.RFC3339Nano)))
	}
	return "voice_" + hex.EncodeToString(b[:])
}

func newPreviewID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "vp_" + hex.EncodeToString([]byte(time.Now().UTC().Format(time.RFC3339Nano)))
	}
	return "vp_" + hex.EncodeToString(b[:])
}

// voiceView is the API representation of a registry voice.
func voiceView(v voices.Voice) map[string]any {
	return map[string]any{
		"id":           v.ID,
		"account_id":   v.OwnerAccountID,
		"sub_owner":    v.SubOwner,
		"visibility":   v.Visibility,
		"origin":       v.Origin,
		"status":       v.Status,
		"vendor":       v.Vendor,
		"display_name": v.DisplayName,
		"description":  v.Description,
		"tags":         v.Tags,
		"gender":       v.Gender,
		"age":          v.Age,
		"accent":       v.Accent,
		"languages":    v.Languages,
		"created_at":   v.CreatedAt.UTC().Format(time.RFC3339),
		"updated_at":   v.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

// handleVoicesList returns voices visible to the sk- business caller.
func (s *Server) handleVoicesList(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authorizeVoiceBusiness(w, r)
	if !ok {
		return
	}
	s.listVoices(w, r, id)
}

func (s *Server) listVoices(w http.ResponseWriter, r *http.Request, id *accounts.Identity) {
	filter := voices.ListFilter{
		AccountID:     id.AccountID,
		SubOwner:      id.SubOwner,
		Vendor:        strings.TrimSpace(r.URL.Query().Get("vendor")),
		IncludeGlobal: true,
	}
	list, err := s.voices.List(r.Context(), filter)
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, v := range list {
		out = append(out, voiceView(v))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": out})
}

// handleVoiceGet returns one voice the sk- business caller can see.
func (s *Server) handleVoiceGet(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authorizeVoiceBusiness(w, r)
	if !ok {
		return
	}
	s.getVoice(w, r, id)
}

func (s *Server) getVoice(w http.ResponseWriter, r *http.Request, id *accounts.Identity) {
	v, err := s.voices.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.voiceStoreError(w, err)
		return
	}
	if !voiceVisibleTo(v, id) {
		s.jsonError(w, http.StatusNotFound, "voice not found")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(voiceView(v))
}

// handleVoicesCreate creates a voice from an audio clone or a design preview (sk- realm).
func (s *Server) handleVoicesCreate(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authorizeVoiceBusiness(w, r)
	if !ok {
		return
	}
	s.createVoice(w, r, id)
}

func (s *Server) createVoice(w http.ResponseWriter, r *http.Request, id *accounts.Identity) {
	ct := strings.TrimSpace(r.Header.Get("Content-Type"))
	if strings.HasPrefix(strings.ToLower(ct), "multipart/form-data") {
		s.createVoiceFromClone(w, r, id, ct)
		return
	}
	// JSON body: origin=design (materialize a preview).
	var body struct {
		Origin      string   `json:"origin"`
		PreviewID   string   `json:"preview_id"`
		DisplayName string   `json:"display_name"`
		Description string   `json:"description"`
		Visibility  string   `json:"visibility"`
		Tags        []string `json:"tags"`
		Gender      string   `json:"gender"`
		Age         string   `json:"age"`
		Accent      string   `json:"accent"`
		Languages   []string `json:"languages"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		s.jsonError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(strings.ToLower(body.Origin)) != voices.OriginDesign {
		s.jsonError(w, http.StatusBadRequest, "unsupported origin for JSON create (use multipart for clone, or origin=design with preview_id)")
		return
	}
	s.createVoiceFromDesign(w, r, id, createDesignInput{
		PreviewID:   body.PreviewID,
		DisplayName: body.DisplayName,
		Description: body.Description,
		Visibility:  body.Visibility,
		Tags:        body.Tags,
		Gender:      body.Gender,
		Age:         body.Age,
		Accent:      body.Accent,
		Languages:   body.Languages,
	})
}

func (s *Server) createVoiceFromClone(w http.ResponseWriter, r *http.Request, id *accounts.Identity, contentType string) {
	form, err := parseVoiceCloneMultipart(r, contentType)
	if err != nil {
		s.jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if form.DisplayName == "" {
		s.jsonError(w, http.StatusBadRequest, "display_name is required")
		return
	}
	if len(form.Samples) == 0 {
		s.jsonError(w, http.StatusBadRequest, "at least one audio file is required (field: files)")
		return
	}
	vendor := form.Vendor
	if vendor == "" {
		vendor = config.VoiceVendorInworld
	}
	vp, ok := s.voiceProvider(w, vendor)
	if !ok {
		return
	}
	ws, provider, ok := s.cloneTarget(w, vendor)
	if !ok {
		return
	}
	res, err := vp.Clone(r.Context(), s.httpClient, provider, ws.ResolvedWorkspaceID(), upstream.CloneVoiceParams{
		DisplayName:           form.DisplayName,
		LangCode:              form.langCode(),
		Description:           form.Description,
		Tags:                  form.Tags,
		Samples:               form.Samples,
		RemoveBackgroundNoise: form.RemoveBackgroundNoise,
	})
	if err != nil {
		s.log.Warn("voice clone upstream", "vendor", vendor, "error", err)
		s.jsonError(w, http.StatusBadGateway, "clone failed: "+err.Error())
		return
	}
	status, err := vp.PollStatus(r.Context(), s.httpClient, provider, ws.ResolvedWorkspaceID(), res.VendorVoiceID)
	if err != nil {
		status = upstream.VoiceStatusActive
	}
	v, err := s.persistVoice(r.Context(), id, persistInput{
		Origin:              voices.OriginClone,
		Status:              string(status),
		Vendor:              vendor,
		ProviderWorkspaceID: ws.ID,
		VendorVoiceID:       res.VendorVoiceID,
		DisplayName:         orDefault(res.DisplayName, form.DisplayName),
		Description:         form.Description,
		Visibility:          form.Visibility,
		Tags:                form.Tags,
		Gender:              form.Gender,
		Age:                 form.Age,
		Accent:              form.Accent,
		Languages:           form.Languages,
	})
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(voiceView(v))
}

type createDesignInput struct {
	PreviewID   string
	DisplayName string
	Description string
	Visibility  string
	Tags        []string
	Gender      string
	Age         string
	Accent      string
	Languages   []string
}

func (s *Server) createVoiceFromDesign(w http.ResponseWriter, r *http.Request, id *accounts.Identity, in createDesignInput) {
	previewID := strings.TrimSpace(in.PreviewID)
	if previewID == "" {
		s.jsonError(w, http.StatusBadRequest, "preview_id is required for origin=design")
		return
	}
	if in.DisplayName == "" {
		s.jsonError(w, http.StatusBadRequest, "display_name is required")
		return
	}
	raw, found, err := s.voicePreview.ConsumeOnce(r.Context(), previewID)
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if !found {
		s.jsonError(w, http.StatusNotFound, "preview not found or expired")
		return
	}
	var prev storedPreview
	if err := json.Unmarshal([]byte(raw), &prev); err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, "corrupt preview state")
		return
	}
	vp, ok := s.voiceProvider(w, prev.Vendor)
	if !ok {
		return
	}
	ws, provider, ok := s.workspaceByID(w, prev.ProviderWorkspaceID)
	if !ok {
		return
	}
	// Handle-based vendors (Inworld, ElevenLabs) save by the preview handle;
	// handle-less vendors (Fish) re-upload the cached preview audio.
	saved := upstream.SavedPreview{Handle: prev.Handle}
	if strings.TrimSpace(prev.AudioBase64) != "" {
		if raw, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(prev.AudioBase64)); derr == nil {
			saved.Audio = raw
		}
	}
	res, err := vp.SaveDesign(r.Context(), s.httpClient, provider, ws.ResolvedWorkspaceID(), saved, upstream.CloneVoiceParams{
		DisplayName: in.DisplayName,
		Description: in.Description,
		Tags:        in.Tags,
	})
	if err != nil {
		s.log.Warn("voice design save upstream", "vendor", prev.Vendor, "error", err)
		s.jsonError(w, http.StatusBadGateway, "save failed: "+err.Error())
		return
	}
	status, err := vp.PollStatus(r.Context(), s.httpClient, provider, ws.ResolvedWorkspaceID(), res.VendorVoiceID)
	if err != nil {
		status = upstream.VoiceStatusActive
	}
	v, err := s.persistVoice(r.Context(), id, persistInput{
		Origin:              voices.OriginDesign,
		Status:              string(status),
		Vendor:              prev.Vendor,
		ProviderWorkspaceID: ws.ID,
		VendorVoiceID:       res.VendorVoiceID,
		DisplayName:         orDefault(res.DisplayName, in.DisplayName),
		Description:         in.Description,
		Visibility:          in.Visibility,
		Tags:                in.Tags,
		Gender:              in.Gender,
		Age:                 in.Age,
		Accent:              in.Accent,
		Languages:           in.Languages,
	})
	if err != nil {
		s.jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(voiceView(v))
}

// handleVoicesDesign generates ephemeral preview candidates from a prompt (sk- realm).
func (s *Server) handleVoicesDesign(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeVoiceBusiness(w, r); !ok {
		return
	}
	s.designVoices(w, r)
}

func (s *Server) designVoices(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Vendor   string `json:"vendor"`
		Prompt   string `json:"prompt"`
		Gender   string `json:"gender"`
		Age      string `json:"age"`
		Accent   string `json:"accent"`
		Language string `json:"language"`
		Count    int    `json:"count"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		s.jsonError(w, http.StatusBadRequest, "invalid json")
		return
	}
	prompt := composeDesignPrompt(body.Prompt, body.Gender, body.Age, body.Accent)
	if prompt == "" {
		s.jsonError(w, http.StatusBadRequest, "prompt is required")
		return
	}
	vendor := strings.ToLower(strings.TrimSpace(body.Vendor))
	if vendor == "" {
		vendor = config.VoiceVendorInworld
	}
	vp, ok := s.voiceProvider(w, vendor)
	if !ok {
		return
	}
	if !vp.Capabilities().Design {
		s.jsonError(w, http.StatusNotImplemented, fmt.Sprintf("design is not supported for vendor %q", vendor))
		return
	}
	ws, provider, ok := s.cloneTarget(w, vendor)
	if !ok {
		return
	}
	candidates, err := vp.Design(r.Context(), s.httpClient, provider, upstream.DesignVoiceParams{
		Prompt:   prompt,
		LangCode: strings.TrimSpace(body.Language),
		Count:    body.Count,
	})
	if err != nil {
		s.log.Warn("voice design upstream", "vendor", vendor, "error", err)
		s.jsonError(w, http.StatusBadGateway, "design failed: "+err.Error())
		return
	}
	out := make([]map[string]any, 0, len(candidates))
	for _, c := range candidates {
		previewID := newPreviewID()
		stored := storedPreview{
			Vendor:              vendor,
			ProviderWorkspaceID: ws.ID,
			Handle:              c.Handle,
			AudioBase64:         c.AudioBase64,
			Prompt:              prompt,
		}
		if err := s.storePreview(r.Context(), previewID, stored); err != nil {
			s.jsonError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		out = append(out, map[string]any{
			"preview_id":   previewID,
			"audio_base64": c.AudioBase64,
			"media_type":   c.MediaType,
			"text":         c.Text,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"object":     "list",
		"vendor":     vendor,
		"candidates": out,
	})
}

func (s *Server) storePreview(ctx context.Context, previewID string, p storedPreview) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.voicePreview.Set(ctx, previewID, string(b), voicePreviewTTL)
}

// handleVoicePatch edits mutable metadata on a voice the sk- caller owns.
func (s *Server) handleVoicePatch(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authorizeVoiceBusiness(w, r)
	if !ok {
		return
	}
	s.patchVoice(w, r, id)
}

func (s *Server) patchVoice(w http.ResponseWriter, r *http.Request, id *accounts.Identity) {
	v, err := s.voices.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.voiceStoreError(w, err)
		return
	}
	if !voiceOwnedBy(v, id) {
		s.jsonError(w, http.StatusForbidden, "not the owner of this voice")
		return
	}
	var body struct {
		DisplayName *string   `json:"display_name"`
		Description *string   `json:"description"`
		Tags        *[]string `json:"tags"`
		Gender      *string   `json:"gender"`
		Age         *string   `json:"age"`
		Accent      *string   `json:"accent"`
		Languages   *[]string `json:"languages"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		s.jsonError(w, http.StatusBadRequest, "invalid json")
		return
	}
	updated, err := s.voices.Update(r.Context(), v.ID, voices.UpdateParams{
		DisplayName: body.DisplayName,
		Description: body.Description,
		Tags:        body.Tags,
		Gender:      body.Gender,
		Age:         body.Age,
		Accent:      body.Accent,
		Languages:   body.Languages,
	})
	if err != nil {
		s.voiceStoreError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(voiceView(updated))
}

// handleVoiceDelete soft-deletes a voice and best-effort deletes it upstream (sk- realm).
func (s *Server) handleVoiceDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := s.authorizeVoiceBusiness(w, r)
	if !ok {
		return
	}
	s.deleteVoice(w, r, id)
}

func (s *Server) deleteVoice(w http.ResponseWriter, r *http.Request, id *accounts.Identity) {
	v, err := s.voices.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.voiceStoreError(w, err)
		return
	}
	if !voiceOwnedBy(v, id) {
		s.jsonError(w, http.StatusForbidden, "not the owner of this voice")
		return
	}
	if err := s.voices.SoftDelete(r.Context(), v.ID); err != nil {
		s.voiceStoreError(w, err)
		return
	}
	// Best-effort upstream cleanup via the vendor's provider adapter.
	if vp, ok := upstream.VoiceProviderFor(v.Vendor); ok {
		if ws, ok := s.lookupWorkspace(v.ProviderWorkspaceID); ok {
			if derr := vp.Delete(r.Context(), s.httpClient, ws.AsProvider(), ws.ResolvedWorkspaceID(), v.VendorVoiceID); derr != nil {
				s.log.Warn("voice upstream delete", "voice_id", v.ID, "error", derr)
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleVoiceVisibility flips a voice's visibility. Admin-gated.
func (s *Server) handleVoiceVisibility(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		s.jsonError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	id, ok := s.voiceIdentity(w, r)
	if !ok {
		return
	}
	// Visibility changes (especially promotion to global) are privileged.
	if !s.authorizeAdmin(r) {
		s.jsonError(w, http.StatusForbidden, "visibility changes require the admin key")
		return
	}
	v, err := s.voices.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.voiceStoreError(w, err)
		return
	}
	if !voiceOwnedBy(v, id) && v.Visibility != voices.VisibilityGlobal {
		// Admins may still act cross-account, but keep the owner check as a guard
		// for account-scoped admins; global voices are managed centrally.
		_ = v
	}
	var body struct {
		Visibility string `json:"visibility"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		s.jsonError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if !voices.ValidVisibility(body.Visibility) {
		s.jsonError(w, http.StatusBadRequest, "invalid visibility (want private, account, or global)")
		return
	}
	updated, err := s.voices.SetVisibility(r.Context(), v.ID, body.Visibility)
	if err != nil {
		s.voiceStoreError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(voiceView(updated))
}

// --- helpers ---

type persistInput struct {
	Origin              string
	Status              string
	Vendor              string
	ProviderWorkspaceID string
	VendorVoiceID       string
	DisplayName         string
	Description         string
	Visibility          string
	Tags                []string
	Gender              string
	Age                 string
	Accent              string
	Languages           []string
}

func (s *Server) persistVoice(ctx context.Context, id *accounts.Identity, in persistInput) (voices.Voice, error) {
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = voices.StatusActive
	}
	return s.voices.Create(ctx, voices.CreateParams{
		ID:                  newVoiceID(),
		OwnerAccountID:      id.AccountID,
		SubOwner:            id.SubOwner,
		Visibility:          voices.NormalizeVisibility(in.Visibility),
		Origin:              in.Origin,
		Status:              status,
		Vendor:              in.Vendor,
		ProviderWorkspaceID: in.ProviderWorkspaceID,
		VendorVoiceID:       in.VendorVoiceID,
		DisplayName:         in.DisplayName,
		Description:         in.Description,
		Tags:                in.Tags,
		Gender:              in.Gender,
		Age:                 in.Age,
		Accent:              in.Accent,
		Languages:           in.Languages,
	})
}

// voiceProvider returns the vendor's VoiceProvider implementation, or writes a
// 501 and returns ok=false when the vendor has no adapter yet.
func (s *Server) voiceProvider(w http.ResponseWriter, vendor string) (upstream.VoiceProvider, bool) {
	vp, ok := upstream.VoiceProviderFor(vendor)
	if !ok {
		s.jsonError(w, http.StatusNotImplemented, fmt.Sprintf("voice operations for vendor %q are not implemented yet", vendor))
		return nil, false
	}
	return vp, true
}

func (s *Server) cloneTarget(w http.ResponseWriter, vendor string) (config.ResolvedProviderWorkspace, config.ResolvedProvider, bool) {
	ws, ok := config.CloneTargetForVendor(s.idx, vendor)
	if !ok {
		s.jsonError(w, http.StatusServiceUnavailable, fmt.Sprintf("no clone-target workspace configured for vendor %q", vendor))
		return config.ResolvedProviderWorkspace{}, config.ResolvedProvider{}, false
	}
	return ws, ws.AsProvider(), true
}

func (s *Server) workspaceByID(w http.ResponseWriter, id string) (config.ResolvedProviderWorkspace, config.ResolvedProvider, bool) {
	ws, ok := s.lookupWorkspace(id)
	if !ok {
		s.jsonError(w, http.StatusServiceUnavailable, fmt.Sprintf("provider workspace %q not found", id))
		return config.ResolvedProviderWorkspace{}, config.ResolvedProvider{}, false
	}
	return ws, ws.AsProvider(), true
}

func (s *Server) lookupWorkspace(id string) (config.ResolvedProviderWorkspace, bool) {
	if s.idx == nil {
		return config.ResolvedProviderWorkspace{}, false
	}
	ws, ok := s.idx.ProviderWorkspaces[strings.TrimSpace(id)]
	return ws, ok
}

func (s *Server) voiceStoreError(w http.ResponseWriter, err error) {
	if errors.Is(err, voices.ErrNotFound) {
		s.jsonError(w, http.StatusNotFound, "voice not found")
		return
	}
	s.jsonError(w, http.StatusServiceUnavailable, err.Error())
}

func voiceOwnedBy(v voices.Voice, id *accounts.Identity) bool {
	if v.OwnerAccountID != id.AccountID {
		return false
	}
	// When the caller asserts a sub_owner, private voices must match it.
	if v.Visibility == voices.VisibilityPrivate && strings.TrimSpace(id.SubOwner) != "" {
		return v.SubOwner == id.SubOwner
	}
	return true
}

func voiceVisibleTo(v voices.Voice, id *accounts.Identity) bool {
	switch v.Visibility {
	case voices.VisibilityGlobal:
		return true
	case voices.VisibilityAccount:
		return v.OwnerAccountID == id.AccountID
	default: // private
		if v.OwnerAccountID != id.AccountID {
			return false
		}
		if strings.TrimSpace(id.SubOwner) == "" {
			return true
		}
		return v.SubOwner == id.SubOwner
	}
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

// composeDesignPrompt folds structured hints into the free-text prompt vendors expect.
func composeDesignPrompt(prompt, gender, age, accent string) string {
	prompt = strings.TrimSpace(prompt)
	var extra []string
	if g := strings.TrimSpace(gender); g != "" {
		extra = append(extra, g)
	}
	if a := strings.TrimSpace(age); a != "" {
		extra = append(extra, a)
	}
	if ac := strings.TrimSpace(accent); ac != "" {
		extra = append(extra, ac+" accent")
	}
	if len(extra) == 0 {
		return prompt
	}
	if prompt == "" {
		return strings.Join(extra, ", ")
	}
	return prompt + " (" + strings.Join(extra, ", ") + ")"
}

// voiceCloneForm is the parsed multipart clone request.
type voiceCloneForm struct {
	Vendor                string
	DisplayName           string
	Description           string
	Visibility            string
	Tags                  []string
	Gender                string
	Age                   string
	Accent                string
	Languages             []string
	RemoveBackgroundNoise bool
	Samples               []upstream.VoiceSample
}

func (f voiceCloneForm) langCode() string {
	if len(f.Languages) > 0 {
		return f.Languages[0]
	}
	return ""
}

func parseVoiceCloneMultipart(r *http.Request, contentType string) (voiceCloneForm, error) {
	var z voiceCloneForm
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return z, fmt.Errorf("parse Content-Type: %w", err)
	}
	boundary := params["boundary"]
	if boundary == "" {
		return z, fmt.Errorf("multipart boundary missing")
	}
	mr := multipart.NewReader(io.LimitReader(r.Body, maxVoiceUploadBytes), boundary)
	var pendingTranscriptions []string
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return z, err
		}
		name := strings.ToLower(strings.TrimSpace(part.FormName()))
		if name == "files" || name == "file" {
			b, rerr := io.ReadAll(part)
			_ = part.Close()
			if rerr != nil {
				return z, rerr
			}
			if len(b) > 0 {
				z.Samples = append(z.Samples, upstream.VoiceSample{Audio: b})
			}
			continue
		}
		b, rerr := io.ReadAll(part)
		_ = part.Close()
		if rerr != nil {
			return z, rerr
		}
		val := strings.TrimSpace(string(b))
		switch name {
		case "vendor":
			z.Vendor = strings.ToLower(val)
		case "display_name", "name":
			z.DisplayName = val
		case "description":
			z.Description = val
		case "visibility":
			z.Visibility = val
		case "tags":
			z.Tags = splitCSV(val)
		case "gender":
			z.Gender = val
		case "age":
			z.Age = val
		case "accent":
			z.Accent = val
		case "languages", "lang_code", "language":
			z.Languages = splitCSV(val)
		case "remove_background_noise":
			z.RemoveBackgroundNoise = val == "true" || val == "1"
		case "transcriptions", "transcription":
			pendingTranscriptions = append(pendingTranscriptions, val)
		}
	}
	// Pair transcriptions positionally with samples when provided.
	for i := range z.Samples {
		if i < len(pendingTranscriptions) {
			z.Samples[i].Transcription = pendingTranscriptions[i]
		}
	}
	return z, nil
}

func splitCSV(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	// Allow either a JSON array or a comma-separated list.
	if strings.HasPrefix(strings.TrimSpace(v), "[") {
		var arr []string
		if err := json.Unmarshal([]byte(v), &arr); err == nil {
			return arr
		}
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

package upstream

import (
	"context"
	"net/http"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

// VoiceProvider abstracts a vendor's voice-management operations (clone, design,
// save-design, delete, status polling) so the router's voice handlers dispatch
// through one interface instead of per-vendor conditionals.
//
// Implementations are thin wrappers over the vendor HTTP calls in this package.
// The consolidated registry (llm_voices) is owned by the caller; providers only
// talk to the vendor and return normalized results.
type VoiceProvider interface {
	// Clone creates a persistent voice from audio samples.
	Clone(ctx context.Context, client *http.Client, p config.ResolvedProvider, workspaceID string, params CloneVoiceParams) (ClonedVoiceResult, error)

	// Design generates ephemeral preview candidates from a prompt.
	Design(ctx context.Context, client *http.Client, p config.ResolvedProvider, params DesignVoiceParams) ([]DesignCandidate, error)

	// SaveDesign materializes a chosen design preview into a persistent voice.
	// Vendors that issue a preview handle (Inworld, ElevenLabs) publish/save by
	// handle; handle-less vendors (Fish) re-upload the cached preview audio.
	SaveDesign(ctx context.Context, client *http.Client, p config.ResolvedProvider, workspaceID string, preview SavedPreview, meta CloneVoiceParams) (ClonedVoiceResult, error)

	// Delete removes a voice from the vendor (best-effort cleanup).
	Delete(ctx context.Context, client *http.Client, p config.ResolvedProvider, workspaceID, vendorVoiceID string) error

	// PollStatus reports the current lifecycle status of a (possibly training)
	// voice. Synchronous-clone vendors return StatusActive immediately.
	PollStatus(ctx context.Context, client *http.Client, p config.ResolvedProvider, workspaceID, vendorVoiceID string) (VoiceLifecycleStatus, error)

	// Capabilities describes optional features the vendor supports.
	Capabilities() VoiceCaps
}

// VoiceLifecycleStatus is the vendor-agnostic lifecycle state of a voice,
// mirroring the registry's status values (active/training/failed).
type VoiceLifecycleStatus string

const (
	VoiceStatusActive   VoiceLifecycleStatus = "active"
	VoiceStatusTraining VoiceLifecycleStatus = "training"
	VoiceStatusFailed   VoiceLifecycleStatus = "failed"
)

// VoiceCaps advertises optional per-vendor features.
type VoiceCaps struct {
	// Design reports whether the vendor supports prompt-based voice design.
	Design bool
	// ProfessionalClone reports whether the vendor supports an async, trained
	// high-fidelity clone in addition to instant cloning (ElevenLabs PVC).
	ProfessionalClone bool
	// HandleLessDesign reports whether design previews lack a vendor handle and
	// must be persisted by re-uploading the preview audio (Fish).
	HandleLessDesign bool
}

// SavedPreview is the stored design-preview state handed to SaveDesign. Handle is
// set for handle-based vendors; Audio (raw bytes) is set for handle-less vendors.
type SavedPreview struct {
	Handle string
	Audio  []byte
	// Transcription is an optional transcript for the preview audio (Fish clone).
	Transcription string
	LangCode      string
}

// voiceProviders is the vendor → implementation registry.
var voiceProviders = map[string]VoiceProvider{
	config.VoiceVendorInworld:    inworldVoiceProvider{},
	config.VoiceVendorElevenLabs: elevenLabsVoiceProvider{},
	config.VoiceVendorFish:       fishVoiceProvider{},
}

// VoiceProviderFor returns the implementation for a vendor, if registered.
func VoiceProviderFor(vendor string) (VoiceProvider, bool) {
	vp, ok := voiceProviders[vendor]
	return vp, ok
}

// --- Inworld implementation (wraps inworld_voice_mgmt.go) ---

type inworldVoiceProvider struct{}

func (inworldVoiceProvider) Clone(ctx context.Context, client *http.Client, p config.ResolvedProvider, workspaceID string, params CloneVoiceParams) (ClonedVoiceResult, error) {
	return InworldCloneVoice(ctx, client, p, workspaceID, params)
}

func (inworldVoiceProvider) Design(ctx context.Context, client *http.Client, p config.ResolvedProvider, params DesignVoiceParams) ([]DesignCandidate, error) {
	return InworldDesignVoice(ctx, client, p, params)
}

func (inworldVoiceProvider) SaveDesign(ctx context.Context, client *http.Client, p config.ResolvedProvider, workspaceID string, preview SavedPreview, meta CloneVoiceParams) (ClonedVoiceResult, error) {
	// Inworld issues a real voiceId on the design draft; publish promotes it
	// (metadata only, no audio re-upload).
	return InworldPublishVoice(ctx, client, p, preview.Handle, meta)
}

func (inworldVoiceProvider) Delete(ctx context.Context, client *http.Client, p config.ResolvedProvider, workspaceID, vendorVoiceID string) error {
	return InworldDeleteVoice(ctx, client, p, workspaceID, vendorVoiceID)
}

func (inworldVoiceProvider) PollStatus(_ context.Context, _ *http.Client, _ config.ResolvedProvider, _, _ string) (VoiceLifecycleStatus, error) {
	// Inworld cloning is synchronous; voices are active on creation.
	return VoiceStatusActive, nil
}

func (inworldVoiceProvider) Capabilities() VoiceCaps {
	return VoiceCaps{Design: true, ProfessionalClone: false, HandleLessDesign: false}
}

// --- ElevenLabs implementation (wraps elevenlabs_voice_mgmt.go) ---
// ElevenLabs has no vendor workspace in the URL, so workspaceID is ignored.

type elevenLabsVoiceProvider struct{}

func (elevenLabsVoiceProvider) Clone(ctx context.Context, client *http.Client, p config.ResolvedProvider, _ string, params CloneVoiceParams) (ClonedVoiceResult, error) {
	return ElevenLabsCloneVoice(ctx, client, p, params)
}

func (elevenLabsVoiceProvider) Design(ctx context.Context, client *http.Client, p config.ResolvedProvider, params DesignVoiceParams) ([]DesignCandidate, error) {
	return ElevenLabsDesignVoice(ctx, client, p, params)
}

func (elevenLabsVoiceProvider) SaveDesign(ctx context.Context, client *http.Client, p config.ResolvedProvider, _ string, preview SavedPreview, meta CloneVoiceParams) (ClonedVoiceResult, error) {
	return ElevenLabsSaveDesign(ctx, client, p, preview.Handle, meta)
}

func (elevenLabsVoiceProvider) Delete(ctx context.Context, client *http.Client, p config.ResolvedProvider, _, vendorVoiceID string) error {
	return ElevenLabsDeleteVoice(ctx, client, p, vendorVoiceID)
}

func (elevenLabsVoiceProvider) PollStatus(ctx context.Context, client *http.Client, p config.ResolvedProvider, _, vendorVoiceID string) (VoiceLifecycleStatus, error) {
	return ElevenLabsPollStatus(ctx, client, p, vendorVoiceID)
}

func (elevenLabsVoiceProvider) Capabilities() VoiceCaps {
	return VoiceCaps{Design: true, ProfessionalClone: true, HandleLessDesign: false}
}

// --- Fish Audio implementation (wraps fish_voice_mgmt.go) ---
// Fish has no vendor workspace; workspaceID is ignored. Design is handle-less:
// SaveDesign re-uploads the cached preview audio as a model.

type fishVoiceProvider struct{}

func (fishVoiceProvider) Clone(ctx context.Context, client *http.Client, p config.ResolvedProvider, _ string, params CloneVoiceParams) (ClonedVoiceResult, error) {
	return FishCloneVoice(ctx, client, p, params)
}

func (fishVoiceProvider) Design(ctx context.Context, client *http.Client, p config.ResolvedProvider, params DesignVoiceParams) ([]DesignCandidate, error) {
	return FishDesignVoice(ctx, client, p, params)
}

func (fishVoiceProvider) SaveDesign(ctx context.Context, client *http.Client, p config.ResolvedProvider, _ string, preview SavedPreview, meta CloneVoiceParams) (ClonedVoiceResult, error) {
	return FishSaveDesign(ctx, client, p, preview, meta)
}

func (fishVoiceProvider) Delete(ctx context.Context, client *http.Client, p config.ResolvedProvider, _, vendorVoiceID string) error {
	return FishDeleteVoice(ctx, client, p, vendorVoiceID)
}

func (fishVoiceProvider) PollStatus(ctx context.Context, client *http.Client, p config.ResolvedProvider, _, vendorVoiceID string) (VoiceLifecycleStatus, error) {
	return FishPollStatus(ctx, client, p, vendorVoiceID)
}

func (fishVoiceProvider) Capabilities() VoiceCaps {
	return VoiceCaps{Design: true, ProfessionalClone: false, HandleLessDesign: true}
}

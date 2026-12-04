// Package voices is the consolidated voice registry: the router's source of
// truth for cloned, designed, and imported voices across TTS vendors (Inworld,
// ElevenLabs, Fish Audio). See docs/voice-consolidation.md.
package voices

import (
	"errors"
	"strings"
	"time"
)

// Errors returned by the store.
var (
	ErrNotFound = errors.New("voice not found")
)

// Visibility controls who can see a voice.
//
//	private – one sub_owner (e.g. one caller workspace)
//	account – all sub_owners within the owning account (today's "shared/Example")
//	global  – across accounts (public library)
const (
	VisibilityPrivate = "private"
	VisibilityAccount = "account"
	VisibilityGlobal  = "global"
)

// Origin records how a voice entered the registry.
const (
	OriginClone   = "clone"
	OriginDesign  = "design"
	OriginPublish = "publish"
	OriginImport  = "import"
	OriginSystem  = "system"
)

// Status is the lifecycle state of a voice.
//
//	active   – usable for synthesis
//	training – async clone still processing (ElevenLabs PVC, Fish)
//	failed   – upstream training/clone failed
const (
	StatusActive   = "active"
	StatusTraining = "training"
	StatusFailed   = "failed"
)

// Voice is one registry row: a canonical, vendor-agnostic voice.
type Voice struct {
	ID                  string    `json:"id"`
	OwnerAccountID      string    `json:"owner_account_id"`
	SubOwner            string    `json:"sub_owner,omitempty"`
	Visibility          string    `json:"visibility"`
	Origin              string    `json:"origin"`
	Status              string    `json:"status"`
	Vendor              string    `json:"vendor"`
	ProviderWorkspaceID string    `json:"provider_workspace_id"`
	VendorVoiceID       string    `json:"vendor_voice_id"`
	DisplayName         string    `json:"display_name"`
	Description         string    `json:"description,omitempty"`
	Tags                []string  `json:"tags,omitempty"`
	Gender              string    `json:"gender,omitempty"`
	Age                 string    `json:"age,omitempty"`
	Accent              string    `json:"accent,omitempty"`
	Languages           []string  `json:"languages,omitempty"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// CreateParams is the input to Create.
type CreateParams struct {
	ID                  string
	OwnerAccountID      string
	SubOwner            string
	Visibility          string
	Origin              string
	Status              string
	Vendor              string
	ProviderWorkspaceID string
	VendorVoiceID       string
	DisplayName         string
	Description         string
	Tags                []string
	Gender              string
	Age                 string
	Accent              string
	Languages           []string
}

// UpdateParams patches mutable metadata. Nil fields are left unchanged.
type UpdateParams struct {
	DisplayName *string
	Description *string
	Tags        *[]string
	Gender      *string
	Age         *string
	Accent      *string
	Languages   *[]string
	Status      *string
}

// ListFilter scopes a list query to a caller.
type ListFilter struct {
	// AccountID is the calling account. Required for anything but global voices.
	AccountID string
	// SubOwner, when set, limits private voices to this sub_owner.
	// When empty, private voices for the whole account are included (portal case).
	SubOwner string
	// Vendor optionally filters by vendor.
	Vendor string
	// IncludeGlobal includes global voices from other accounts.
	IncludeGlobal bool
}

// NormalizeVisibility returns a valid visibility, defaulting to private.
func NormalizeVisibility(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case VisibilityAccount:
		return VisibilityAccount
	case VisibilityGlobal:
		return VisibilityGlobal
	default:
		return VisibilityPrivate
	}
}

// ValidVisibility reports whether v is a known visibility level.
func ValidVisibility(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case VisibilityPrivate, VisibilityAccount, VisibilityGlobal:
		return true
	default:
		return false
	}
}

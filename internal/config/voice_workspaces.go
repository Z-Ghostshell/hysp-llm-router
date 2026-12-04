package config

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
)

// Voice workspace roles.
const (
	VoiceWorkspaceRoleCloneTarget = "clone_target"
	VoiceWorkspaceRoleSharedPool  = "shared_pool"
	VoiceWorkspaceRolePublic      = "public"
)

// Supported voice vendors for the consolidated voice registry.
const (
	VoiceVendorInworld    = "inworld"
	VoiceVendorElevenLabs = "elevenlabs"
	VoiceVendorFish       = "fish"
)

// ProviderWorkspace is a vendor-side workspace/account where cloned or designed
// voices physically live. It is the "provider plane" of the voice consolidation:
// which upstream credential and workspace a voice is created in and synthesized from.
//
// This is distinct from the "consumer plane" (llm_accounts / sub_owner), which
// governs who owns a voice and who can see it.
type ProviderWorkspace struct {
	ID             string `yaml:"id"`
	Vendor         string `yaml:"vendor"`           // inworld | elevenlabs | fish
	Role           string `yaml:"role"`             // clone_target | shared_pool | public
	APIKeyEnv      string `yaml:"api_key_env"`      // env var holding the vendor credential
	BaseURL        string `yaml:"base_url"`         // optional; defaults per vendor
	AuthHeader     string `yaml:"auth_header"`      // optional; defaults per vendor
	WorkspaceID    string `yaml:"workspace_id"`     // vendor workspace id, when the vendor scopes voices by workspace (Inworld)
	WorkspaceIDEnv string `yaml:"workspace_id_env"` // optional env var override for workspace_id
}

// ResolvedProviderWorkspace is a ProviderWorkspace with its credential resolved from env.
type ResolvedProviderWorkspace struct {
	ProviderWorkspace
	APIKey string
}

// AsProvider adapts a resolved voice workspace into a ResolvedProvider so the
// existing upstream auth/URL helpers (applyProviderHTTPAuth, MergeProviderQuery)
// can be reused for clone/design calls without a parallel HTTP stack.
func (w ResolvedProviderWorkspace) AsProvider() ResolvedProvider {
	return ResolvedProvider{
		Provider: Provider{
			ID:         w.ID,
			Kind:       w.Vendor,
			BaseURL:    w.BaseURL,
			AuthHeader: w.AuthHeader,
		},
		APIKey: w.APIKey,
	}
}

// ResolvedWorkspaceID returns the effective vendor workspace id (env override wins).
func (w ResolvedProviderWorkspace) ResolvedWorkspaceID() string {
	if env := strings.TrimSpace(w.WorkspaceIDEnv); env != "" {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			return v
		}
	}
	return strings.TrimSpace(w.WorkspaceID)
}

func defaultVoiceVendorBaseURL(vendor string) string {
	switch vendor {
	case VoiceVendorInworld:
		return "https://api.inworld.ai"
	case VoiceVendorElevenLabs:
		return "https://api.elevenlabs.io"
	case VoiceVendorFish:
		return "https://api.fish.audio"
	default:
		return ""
	}
}

func defaultVoiceVendorAuthHeader(vendor string) string {
	switch vendor {
	case VoiceVendorInworld:
		return "basic"
	case VoiceVendorElevenLabs:
		return "xi-api-key"
	case VoiceVendorFish:
		return "bearer"
	default:
		return "bearer"
	}
}

// resolveProviderWorkspaces validates and resolves the provider_workspaces block.
// An empty block is valid, and a workspace whose credential env is unset is
// skipped (voice cloning through that vendor is then unavailable).
func resolveProviderWorkspaces(in []ProviderWorkspace) (map[string]ResolvedProviderWorkspace, error) {
	out := make(map[string]ResolvedProviderWorkspace, len(in))
	for _, w := range in {
		id := strings.TrimSpace(w.ID)
		if id == "" {
			return nil, fmt.Errorf("provider_workspaces: entry missing id")
		}
		if _, dup := out[id]; dup {
			return nil, fmt.Errorf("provider_workspaces: duplicate id %q", id)
		}
		vendor := strings.ToLower(strings.TrimSpace(w.Vendor))
		switch vendor {
		case VoiceVendorInworld, VoiceVendorElevenLabs, VoiceVendorFish:
		default:
			return nil, fmt.Errorf("provider_workspaces[%q]: unknown vendor %q (want inworld, elevenlabs, or fish)", id, w.Vendor)
		}
		role := strings.ToLower(strings.TrimSpace(w.Role))
		if role == "" {
			role = VoiceWorkspaceRoleCloneTarget
		}
		switch role {
		case VoiceWorkspaceRoleCloneTarget, VoiceWorkspaceRoleSharedPool, VoiceWorkspaceRolePublic:
		default:
			return nil, fmt.Errorf("provider_workspaces[%q]: unknown role %q (want clone_target, shared_pool, or public)", id, w.Role)
		}
		env := strings.TrimSpace(w.APIKeyEnv)
		if env == "" {
			return nil, fmt.Errorf("provider_workspaces[%q]: missing api_key_env", id)
		}
		key := strings.TrimSpace(os.Getenv(env))
		if key == "" {
			// Same idea as an unreferenced provider: the workspace is a clone
			// fallback, not a routing account. Local compose often has the name
			// in .env with an empty value; starting without that vendor is
			// better than refusing to load. Cloning through it is simply off.
			slog.Warn("config.provider_workspace_skipped",
				"workspace", id, "vendor", vendor, "env", env)
			continue
		}
		authHeader := strings.ToLower(strings.TrimSpace(w.AuthHeader))
		if authHeader == "" {
			authHeader = defaultVoiceVendorAuthHeader(vendor)
		}
		baseURL := strings.TrimSpace(w.BaseURL)
		if baseURL == "" {
			baseURL = defaultVoiceVendorBaseURL(vendor)
		}
		rw := ResolvedProviderWorkspace{
			ProviderWorkspace: ProviderWorkspace{
				ID:             id,
				Vendor:         vendor,
				Role:           role,
				APIKeyEnv:      env,
				BaseURL:        baseURL,
				AuthHeader:     authHeader,
				WorkspaceID:    strings.TrimSpace(w.WorkspaceID),
				WorkspaceIDEnv: strings.TrimSpace(w.WorkspaceIDEnv),
			},
			APIKey: key,
		}
		out[id] = rw
	}
	return out, nil
}

// CloneTargetForVendor returns the first clone_target workspace for a vendor.
// With 1-2 static workspaces per vendor this is deterministic; a capacity-aware
// allocator can replace it later without changing callers.
func CloneTargetForVendor(idx *Index, vendor string) (ResolvedProviderWorkspace, bool) {
	if idx == nil {
		return ResolvedProviderWorkspace{}, false
	}
	vendor = strings.ToLower(strings.TrimSpace(vendor))
	// Deterministic order: prefer clone_target, fall back to shared_pool.
	for _, id := range idx.ProviderWorkspaceOrder {
		w := idx.ProviderWorkspaces[id]
		if w.Vendor == vendor && w.Role == VoiceWorkspaceRoleCloneTarget {
			return w, true
		}
	}
	for _, id := range idx.ProviderWorkspaceOrder {
		w := idx.ProviderWorkspaces[id]
		if w.Vendor == vendor && w.Role == VoiceWorkspaceRoleSharedPool {
			return w, true
		}
	}
	return ResolvedProviderWorkspace{}, false
}

package router

import (
	"sort"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

const (
	CapabilityChat      = "chat"
	CapabilityRealtime  = "realtime"
	CapabilityImage     = "image"
	CapabilityVideo     = "video"
	CapabilityAudio     = "audio"
	CapabilityOCR       = "ocr"
	CapabilityEmbedding = "embedding"
)

// ModelCapabilities returns sorted unique exposure tags for a logical model id
// (either idx.Models or idx.EmbeddingModels). Unknown ids yield nil.
func ModelCapabilities(idx *config.Index, logical string) []string {
	if m, ok := idx.Models[logical]; ok {
		return sortedCapCopy(m.Capabilities)
	}
	if m, ok := idx.EmbeddingModels[logical]; ok {
		return sortedCapCopy(m.Capabilities)
	}
	return nil
}

func sortedCapCopy(caps []string) []string {
	if len(caps) == 0 {
		return nil
	}
	out := append([]string(nil), caps...)
	sort.Strings(out)
	return out
}

// ModelHasCapability reports whether ModelCapabilities includes cap.
func ModelHasCapability(idx *config.Index, logical, cap string) bool {
	cap = strings.ToLower(strings.TrimSpace(cap))
	for _, c := range ModelCapabilities(idx, logical) {
		if c == cap {
			return true
		}
	}
	return false
}

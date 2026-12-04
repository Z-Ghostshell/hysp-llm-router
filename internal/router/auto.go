package router

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

const modelAuto = "auto"

// ResolveAuto picks a logical model from the catalog using sort keys.
func ResolveAuto(cat config.Catalog, sortKeys []string) (string, error) {
	if len(cat.Auto) == 0 {
		return "", fmt.Errorf("catalog.auto is empty: cannot resolve model %q", modelAuto)
	}
	entries := append([]config.CatalogEntry(nil), cat.Auto...)
	if len(sortKeys) == 0 {
		sortKeys = []string{"price", "latency"}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		for _, k := range sortKeys {
			switch strings.ToLower(strings.TrimSpace(k)) {
			case "price":
				if entries[i].Price != entries[j].Price {
					return entries[i].Price < entries[j].Price
				}
			case "latency":
				if entries[i].Latency != entries[j].Latency {
					return entries[i].Latency < entries[j].Latency
				}
			case "context_window":
				if entries[i].ContextWindow != entries[j].ContextWindow {
					// Larger context window first (more capable).
					return entries[i].ContextWindow > entries[j].ContextWindow
				}
			}
		}
		return entries[i].Model < entries[j].Model
	})
	return entries[0].Model, nil
}

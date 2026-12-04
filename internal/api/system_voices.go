package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/upstream"
)

// listSystemVoices returns vendor system/public catalogs for portal inspection.
// Query: optional vendor=inworld|elevenlabs|fish. When omitted, all vendors with
// a configured clone-target workspace are fetched; per-vendor errors are returned
// in `errors` so one failing upstream does not blank the page.
func (s *Server) listSystemVoices(w http.ResponseWriter, r *http.Request) {
	vendorFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("vendor")))
	vendors := systemVoiceVendors(vendorFilter)
	if vendorFilter != "" && len(vendors) == 0 {
		s.jsonError(w, http.StatusBadRequest, "vendor must be inworld, elevenlabs, or fish")
		return
	}

	type row struct {
		Vendor        string   `json:"vendor"`
		VendorVoiceID string   `json:"vendor_voice_id"`
		DisplayName   string   `json:"display_name"`
		Description   string   `json:"description,omitempty"`
		Category      string   `json:"category,omitempty"`
		Languages     []string `json:"languages,omitempty"`
		Gender        string   `json:"gender,omitempty"`
		PreviewURL    string   `json:"preview_url,omitempty"`
	}

	data := make([]row, 0)
	errs := map[string]string{}

	for _, vendor := range vendors {
		ws, ok := config.CloneTargetForVendor(s.idx, vendor)
		if !ok {
			errs[vendor] = "no clone-target workspace configured"
			continue
		}
		listed, err := upstream.ListSystemVoicesForVendor(r.Context(), s.httpClient, vendor, ws.AsProvider())
		if err != nil {
			if s.log != nil {
				s.log.Warn("list system voices", "vendor", vendor, "error", err)
			}
			errs[vendor] = err.Error()
			continue
		}
		for _, v := range listed {
			data = append(data, row{
				Vendor:        vendor,
				VendorVoiceID: v.VendorVoiceID,
				DisplayName:   v.DisplayName,
				Description:   v.Description,
				Category:      v.Category,
				Languages:     v.Languages,
				Gender:        v.Gender,
				PreviewURL:    v.PreviewURL,
			})
		}
	}

	out := map[string]any{
		"object": "list",
		"data":   data,
	}
	if len(errs) > 0 {
		out["errors"] = errs
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func systemVoiceVendors(filter string) []string {
	all := []string{
		config.VoiceVendorInworld,
		config.VoiceVendorElevenLabs,
		config.VoiceVendorFish,
	}
	if filter == "" {
		return all
	}
	for _, v := range all {
		if v == filter {
			return []string{v}
		}
	}
	return nil
}

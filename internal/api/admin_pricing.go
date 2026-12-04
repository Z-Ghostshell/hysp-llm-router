package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/pricing"
	"github.com/Z-Ghostshell/hysp-llm-router/internal/usage"
)

func (s *Server) pricingDisabled(w http.ResponseWriter) {
	s.jsonError(w, http.StatusServiceUnavailable, "pricing store disabled")
}

func (s *Server) pricingError(w http.ResponseWriter, err error) {
	if errors.Is(err, pricing.ErrPricingDisabled) {
		s.pricingDisabled(w)
		return
	}
	if errors.Is(err, pricing.ErrNotFound) {
		s.jsonError(w, http.StatusNotFound, err.Error())
		return
	}
	s.jsonError(w, http.StatusBadRequest, err.Error())
}

func (s *Server) handlePricingCollections(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.pricing == nil {
		s.pricingDisabled(w)
		return
	}
	switch r.Method {
	case http.MethodGet:
		list, err := s.pricing.ListCollections(r.Context())
		if err != nil {
			s.pricingError(w, err)
			return
		}
		if list == nil {
			list = []pricing.Collection{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"collections": list})
	case http.MethodPut:
		var body struct {
			ID          string  `json:"id"`
			DisplayName string  `json:"display_name"`
			Notes       *string `json:"notes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			s.jsonError(w, http.StatusBadRequest, "invalid json")
			return
		}
		c, err := s.pricing.UpsertCollection(r.Context(), body.ID, body.DisplayName, body.Notes)
		if err != nil {
			s.pricingError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(c)
	case http.MethodDelete:
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" {
			id = strings.TrimSpace(r.URL.Query().Get("collection_id"))
		}
		res, err := s.pricing.DeleteCollection(r.Context(), id)
		if err != nil {
			s.pricingError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":               true,
			"id":               id,
			"rates_deleted":    res.RatesDeleted,
			"bindings_deleted": res.BindingsDeleted,
		})
	default:
		s.jsonError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handlePricingRates(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.pricing == nil {
		s.pricingDisabled(w)
		return
	}
	q := r.URL.Query()
	switch r.Method {
	case http.MethodGet:
		collectionID := strings.TrimSpace(q.Get("collection_id"))
		upstreamModel := strings.TrimSpace(q.Get("upstream_model"))
		history, _ := strconv.ParseBool(strings.TrimSpace(q.Get("history")))
		fromStr := strings.TrimSpace(q.Get("from"))
		toStr := strings.TrimSpace(q.Get("to"))

		if fromStr != "" || toStr != "" {
			from, to, err := usage.ParseTimeRange(fromStr, toStr, time.Now().UTC())
			if err != nil {
				s.jsonError(w, http.StatusBadRequest, err.Error())
				return
			}
			list, err := s.pricing.ListRatesOverlapping(r.Context(), from, to)
			if err != nil {
				s.pricingError(w, err)
				return
			}
			if list == nil {
				list = []pricing.Rate{}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"range": map[string]string{"from": from.Format(time.RFC3339Nano), "to": to.Format(time.RFC3339Nano)},
				"rates": list,
			})
			return
		}

		if history {
			list, err := s.pricing.ListRateHistory(r.Context(), collectionID, upstreamModel)
			if err != nil {
				s.pricingError(w, err)
				return
			}
			if list == nil {
				list = []pricing.Rate{}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"rates": list})
			return
		}

		list, err := s.pricing.ListLatestRates(r.Context(), collectionID)
		if err != nil {
			s.pricingError(w, err)
			return
		}
		if list == nil {
			list = []pricing.Rate{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"rates": list})

	case http.MethodPut:
		var body struct {
			CollectionID       string   `json:"collection_id"`
			UpstreamModel      string   `json:"upstream_model"`
			InputUncached      *float64 `json:"input_uncached_per_mtok"`
			InputCached        *float64 `json:"input_cached_per_mtok"`
			OutputUncached     *float64 `json:"output_uncached_per_mtok"`
			OutputCached       *float64 `json:"output_cached_per_mtok"`
			ImageInputUncached *float64 `json:"image_input_uncached_per_mtok"`
			ImageInputCached   *float64 `json:"image_input_cached_per_mtok"`
			ImageOutput        *float64 `json:"image_output_per_mtok"`
			Currency           string   `json:"currency"`
			Notes              *string  `json:"notes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			s.jsonError(w, http.StatusBadRequest, "invalid json")
			return
		}
		rate, err := s.pricing.UpsertLatestRate(r.Context(), pricing.RateInput{
			CollectionID:       body.CollectionID,
			UpstreamModel:      body.UpstreamModel,
			InputUncached:      body.InputUncached,
			InputCached:        body.InputCached,
			OutputUncached:     body.OutputUncached,
			OutputCached:       body.OutputCached,
			ImageInputUncached: body.ImageInputUncached,
			ImageInputCached:   body.ImageInputCached,
			ImageOutput:        body.ImageOutput,
			Currency:           body.Currency,
			Notes:              body.Notes,
		}, time.Now().UTC())
		if err != nil {
			s.pricingError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rate)

	case http.MethodPatch:
		var body struct {
			ID                 int64    `json:"id"`
			EffectiveFrom      string   `json:"effective_from"`
			InputUncached      *float64 `json:"input_uncached_per_mtok"`
			InputCached        *float64 `json:"input_cached_per_mtok"`
			OutputUncached     *float64 `json:"output_uncached_per_mtok"`
			OutputCached       *float64 `json:"output_cached_per_mtok"`
			ImageInputUncached *float64 `json:"image_input_uncached_per_mtok"`
			ImageInputCached   *float64 `json:"image_input_cached_per_mtok"`
			ImageOutput        *float64 `json:"image_output_per_mtok"`
			Currency           string   `json:"currency"`
			Notes              *string  `json:"notes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			s.jsonError(w, http.StatusBadRequest, "invalid json")
			return
		}
		from, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(body.EffectiveFrom))
		if err != nil {
			from, err = time.Parse(time.RFC3339, strings.TrimSpace(body.EffectiveFrom))
		}
		if err != nil {
			s.jsonError(w, http.StatusBadRequest, "effective_from must be RFC3339")
			return
		}
		rate, err := s.pricing.UpdateRate(r.Context(), pricing.RateUpdate{
			ID:                 body.ID,
			EffectiveFrom:      from,
			InputUncached:      body.InputUncached,
			InputCached:        body.InputCached,
			OutputUncached:     body.OutputUncached,
			OutputCached:       body.OutputCached,
			ImageInputUncached: body.ImageInputUncached,
			ImageInputCached:   body.ImageInputCached,
			ImageOutput:        body.ImageOutput,
			Currency:           body.Currency,
			Notes:              body.Notes,
		})
		if err != nil {
			s.pricingError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rate)

	case http.MethodDelete:
		collectionID := strings.TrimSpace(q.Get("collection_id"))
		upstreamModel := strings.TrimSpace(q.Get("upstream_model"))
		res, err := s.pricing.DeleteRateSeries(r.Context(), collectionID, upstreamModel)
		if err != nil {
			s.pricingError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":            true,
			"rates_deleted": res.RatesDeleted,
		})

	default:
		s.jsonError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handlePricingExport(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.pricing == nil {
		s.pricingDisabled(w)
		return
	}
	if r.Method != http.MethodGet {
		s.jsonError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	snap, err := s.pricing.ExportSnapshot(r.Context())
	if err != nil {
		s.pricingError(w, err)
		return
	}
	filename := fmt.Sprintf("llm-router-pricing-%s.json", time.Now().UTC().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(snap)
}

func (s *Server) handlePricingImport(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.pricing == nil {
		s.pricingDisabled(w)
		return
	}
	if r.Method != http.MethodPost {
		s.jsonError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var snap pricing.Snapshot
	if err := json.NewDecoder(r.Body).Decode(&snap); err != nil {
		s.jsonError(w, http.StatusBadRequest, "invalid json")
		return
	}
	prune, _ := strconv.ParseBool(strings.TrimSpace(r.URL.Query().Get("prune_missing_rates")))
	res, err := s.pricing.ImportSnapshot(r.Context(), snap, time.Now().UTC(), pricing.ImportOptions{
		PruneMissingRates: prune,
	})
	if err != nil {
		s.pricingError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}

func (s *Server) handlePricingBindings(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.pricing == nil {
		s.pricingDisabled(w)
		return
	}
	switch r.Method {
	case http.MethodGet:
		list, err := s.pricing.ListBindings(r.Context())
		if err != nil {
			s.pricingError(w, err)
			return
		}
		if list == nil {
			list = []pricing.Binding{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"bindings": list})

	case http.MethodPut:
		var body struct {
			ProviderID   string `json:"provider_id"`
			CollectionID string `json:"collection_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			s.jsonError(w, http.StatusBadRequest, "invalid json")
			return
		}
		b, err := s.pricing.UpsertBinding(r.Context(), body.ProviderID, body.CollectionID)
		if err != nil {
			s.pricingError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(b)

	case http.MethodDelete:
		providerID := strings.TrimSpace(r.URL.Query().Get("provider_id"))
		if err := s.pricing.DeleteBinding(r.Context(), providerID); err != nil {
			s.pricingError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

	default:
		s.jsonError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handlePricingSeed(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdminUsage(w, r) {
		return
	}
	if s.pricing == nil {
		s.pricingDisabled(w)
		return
	}
	if r.Method != http.MethodPost {
		s.jsonError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	res, err := s.pricing.SeedDefaults(r.Context(), time.Now().UTC())
	if err != nil {
		s.pricingError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}

package pricing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	// SnapshotKind identifies an exported usage-pricing catalog.
	SnapshotKind = "hysp-llm-router-pricing"
	// SnapshotVersion is the current JSON catalog schema.
	SnapshotVersion = 1
	snapshotUnit    = "per_1m_tokens"
)

// Snapshot is a portable catalog of collections, latest rates, and bindings.
type Snapshot struct {
	Kind        string               `json:"kind"`
	Version     int                  `json:"version"`
	Currency    string               `json:"currency,omitempty"`
	Unit        string               `json:"unit,omitempty"`
	ExportedAt  *time.Time           `json:"exported_at,omitempty"`
	Collections []SnapshotCollection `json:"collections"`
	Bindings    []SnapshotBinding    `json:"bindings,omitempty"`
}

// SnapshotCollection is one catalog plus its current (open) rates.
type SnapshotCollection struct {
	ID          string         `json:"id"`
	DisplayName string         `json:"display_name"`
	Notes       *string        `json:"notes,omitempty"`
	Rates       []SnapshotRate `json:"rates"`
}

// SnapshotRate is the current price row for a model (history is not exported).
type SnapshotRate struct {
	UpstreamModel      string   `json:"upstream_model"`
	InputUncached      *float64 `json:"input_uncached_per_mtok"`
	InputCached        *float64 `json:"input_cached_per_mtok"`
	OutputUncached     *float64 `json:"output_uncached_per_mtok"`
	OutputCached       *float64 `json:"output_cached_per_mtok"`
	ImageInputUncached *float64 `json:"image_input_uncached_per_mtok"`
	ImageInputCached   *float64 `json:"image_input_cached_per_mtok"`
	ImageOutput        *float64 `json:"image_output_per_mtok"`
	Currency           string   `json:"currency,omitempty"`
	Notes              *string  `json:"notes,omitempty"`
}

// UnmarshalJSON accepts both API field names and the shorter YAML seed aliases.
func (r *SnapshotRate) UnmarshalJSON(data []byte) error {
	type alias SnapshotRate
	var raw struct {
		alias
		InputUncachedShort      *float64 `json:"input_uncached"`
		InputCachedShort        *float64 `json:"input_cached"`
		OutputUncachedShort     *float64 `json:"output_uncached"`
		OutputCachedShort       *float64 `json:"output_cached"`
		ImageInputUncachedShort *float64 `json:"image_input_uncached"`
		ImageInputCachedShort   *float64 `json:"image_input_cached"`
		ImageOutputShort        *float64 `json:"image_output"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*r = SnapshotRate(raw.alias)
	if r.InputUncached == nil {
		r.InputUncached = raw.InputUncachedShort
	}
	if r.InputCached == nil {
		r.InputCached = raw.InputCachedShort
	}
	if r.OutputUncached == nil {
		r.OutputUncached = raw.OutputUncachedShort
	}
	if r.OutputCached == nil {
		r.OutputCached = raw.OutputCachedShort
	}
	if r.ImageInputUncached == nil {
		r.ImageInputUncached = raw.ImageInputUncachedShort
	}
	if r.ImageInputCached == nil {
		r.ImageInputCached = raw.ImageInputCachedShort
	}
	if r.ImageOutput == nil {
		r.ImageOutput = raw.ImageOutputShort
	}
	return nil
}

// SnapshotBinding maps a provider account to a collection.
type SnapshotBinding struct {
	ProviderID   string `json:"provider_id"`
	CollectionID string `json:"collection_id"`
}

// ImportOptions controls how ImportSnapshot applies a catalog.
type ImportOptions struct {
	// PruneMissingRates deletes models in imported collections that are absent from the file.
	PruneMissingRates bool
}

// ImportResult summarizes an import.
type ImportResult struct {
	CollectionsUpserted int `json:"collections_upserted"`
	RatesCreated        int `json:"rates_created"`
	RatesUpdated        int `json:"rates_updated"`
	RatesUnchanged      int `json:"rates_unchanged"`
	RatesPruned         int `json:"rates_pruned"`
	BindingsUpserted    int `json:"bindings_upserted"`
}

// ExportSnapshot dumps collections, latest (open) rates, and bindings.
func (s *Store) ExportSnapshot(ctx context.Context) (Snapshot, error) {
	if err := s.require(); err != nil {
		return Snapshot{}, err
	}
	cols, err := s.ListCollections(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	rates, err := s.ListLatestRates(ctx, "")
	if err != nil {
		return Snapshot{}, err
	}
	binds, err := s.ListBindings(ctx)
	if err != nil {
		return Snapshot{}, err
	}

	byCol := map[string][]SnapshotRate{}
	currency := "USD"
	for _, r := range rates {
		if strings.TrimSpace(r.Currency) != "" {
			currency = r.Currency
		}
		byCol[r.CollectionID] = append(byCol[r.CollectionID], SnapshotRate{
			UpstreamModel:      r.UpstreamModel,
			InputUncached:      r.InputUncached,
			InputCached:        r.InputCached,
			OutputUncached:     r.OutputUncached,
			OutputCached:       r.OutputCached,
			ImageInputUncached: r.ImageInputUncached,
			ImageInputCached:   r.ImageInputCached,
			ImageOutput:        r.ImageOutput,
			Currency:           r.Currency,
			Notes:              r.Notes,
		})
	}

	outCols := make([]SnapshotCollection, 0, len(cols))
	for _, c := range cols {
		ratesOut := byCol[c.ID]
		if ratesOut == nil {
			ratesOut = []SnapshotRate{}
		}
		outCols = append(outCols, SnapshotCollection{
			ID:          c.ID,
			DisplayName: c.DisplayName,
			Notes:       c.Notes,
			Rates:       ratesOut,
		})
	}
	outBinds := make([]SnapshotBinding, 0, len(binds))
	for _, b := range binds {
		outBinds = append(outBinds, SnapshotBinding{
			ProviderID:   b.ProviderID,
			CollectionID: b.CollectionID,
		})
	}
	now := time.Now().UTC()
	return Snapshot{
		Kind:        SnapshotKind,
		Version:     SnapshotVersion,
		Currency:    currency,
		Unit:        snapshotUnit,
		ExportedAt:  &now,
		Collections: outCols,
		Bindings:    outBinds,
	}, nil
}

// ImportSnapshot upserts the catalog from a JSON snapshot.
// New model series start at SeedEpoch; existing series with different prices get a new version at now.
func (s *Store) ImportSnapshot(ctx context.Context, snap Snapshot, now time.Time, opts ImportOptions) (ImportResult, error) {
	if err := s.require(); err != nil {
		return ImportResult{}, err
	}
	if err := snap.validate(); err != nil {
		return ImportResult{}, err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ImportResult{}, err
	}
	defer tx.Rollback(ctx)

	var res ImportResult
	knownCol := map[string]struct{}{}
	for _, c := range snap.Collections {
		notes := c.Notes
		_, err := tx.Exec(ctx, `
INSERT INTO llm_usage_price_collections (id, display_name, notes)
VALUES ($1, $2, $3)
ON CONFLICT (id) DO UPDATE SET
  display_name = EXCLUDED.display_name,
  notes = EXCLUDED.notes`, strings.TrimSpace(c.ID), strings.TrimSpace(c.DisplayName), notes)
		if err != nil {
			return ImportResult{}, err
		}
		res.CollectionsUpserted++
		knownCol[strings.TrimSpace(c.ID)] = struct{}{}

		keep := map[string]struct{}{}
		for _, rate := range c.Rates {
			model := strings.TrimSpace(rate.UpstreamModel)
			keep[model] = struct{}{}
			currency := strings.TrimSpace(rate.Currency)
			if currency == "" {
				currency = strings.TrimSpace(snap.Currency)
			}
			if currency == "" {
				currency = "USD"
			}
			in := RateInput{
				CollectionID:       strings.TrimSpace(c.ID),
				UpstreamModel:      model,
				InputUncached:      rate.InputUncached,
				InputCached:        rate.InputCached,
				OutputUncached:     rate.OutputUncached,
				OutputCached:       rate.OutputCached,
				ImageInputUncached: rate.ImageInputUncached,
				ImageInputCached:   rate.ImageInputCached,
				ImageOutput:        rate.ImageOutput,
				Currency:           currency,
				Notes:              rate.Notes,
			}

			var open Rate
			err := tx.QueryRow(ctx, `
SELECT id, collection_id, upstream_model,
  input_uncached_per_mtok, input_cached_per_mtok, output_uncached_per_mtok, output_cached_per_mtok,
  image_input_uncached_per_mtok, image_input_cached_per_mtok, image_output_per_mtok,
  currency, notes, effective_from, effective_to, created_at
FROM llm_usage_price_rates
WHERE collection_id = $1 AND upstream_model = $2 AND effective_to IS NULL`, in.CollectionID, in.UpstreamModel).Scan(
				&open.ID, &open.CollectionID, &open.UpstreamModel,
				&open.InputUncached, &open.InputCached, &open.OutputUncached, &open.OutputCached,
				&open.ImageInputUncached, &open.ImageInputCached, &open.ImageOutput,
				&open.Currency, &open.Notes, &open.EffectiveFrom, &open.EffectiveTo, &open.CreatedAt,
			)
			hasOpen := err == nil
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return ImportResult{}, err
			}
			if hasOpen && rateEqual(open, in) {
				res.RatesUnchanged++
				continue
			}

			var hasSeries bool
			if err := tx.QueryRow(ctx, `
SELECT EXISTS(
  SELECT 1 FROM llm_usage_price_rates
  WHERE collection_id = $1 AND upstream_model = $2
)`, in.CollectionID, in.UpstreamModel).Scan(&hasSeries); err != nil {
				return ImportResult{}, err
			}
			at := now
			if !hasSeries {
				at = SeedEpoch
			}
			if _, err := upsertLatestRateTx(ctx, tx, in, at); err != nil {
				return ImportResult{}, err
			}
			if hasSeries {
				res.RatesUpdated++
			} else {
				res.RatesCreated++
			}
		}

		if opts.PruneMissingRates {
			models, err := listDistinctModelsTx(ctx, tx, strings.TrimSpace(c.ID))
			if err != nil {
				return ImportResult{}, err
			}
			for _, m := range models {
				if _, ok := keep[m]; ok {
					continue
				}
				tag, err := tx.Exec(ctx, `
DELETE FROM llm_usage_price_rates
WHERE collection_id = $1 AND upstream_model = $2`, strings.TrimSpace(c.ID), m)
				if err != nil {
					return ImportResult{}, err
				}
				if tag.RowsAffected() > 0 {
					res.RatesPruned++
				}
			}
		}
	}

	for _, b := range snap.Bindings {
		pid := strings.TrimSpace(b.ProviderID)
		cid := strings.TrimSpace(b.CollectionID)
		if _, ok := knownCol[cid]; !ok {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM llm_usage_price_collections WHERE id = $1)`, cid).Scan(&exists); err != nil {
				return ImportResult{}, err
			}
			if !exists {
				return ImportResult{}, fmt.Errorf("binding provider %q: unknown collection %q", pid, cid)
			}
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO llm_usage_provider_price_bindings (provider_id, collection_id, updated_at)
VALUES ($1, $2, now())
ON CONFLICT (provider_id) DO UPDATE SET
  collection_id = EXCLUDED.collection_id,
  updated_at = now()`, pid, cid); err != nil {
			return ImportResult{}, err
		}
		res.BindingsUpserted++
	}

	if err := tx.Commit(ctx); err != nil {
		return ImportResult{}, err
	}
	return res, nil
}

func (s Snapshot) validate() error {
	kind := strings.TrimSpace(s.Kind)
	if kind != "" && kind != SnapshotKind {
		return fmt.Errorf("unsupported snapshot kind %q (want %q)", kind, SnapshotKind)
	}
	if s.Version != 0 && s.Version != SnapshotVersion {
		return fmt.Errorf("unsupported snapshot version %d", s.Version)
	}
	if len(s.Collections) == 0 {
		return fmt.Errorf("collections required")
	}
	seenCol := map[string]struct{}{}
	for i, c := range s.Collections {
		id := strings.TrimSpace(c.ID)
		if id == "" {
			return fmt.Errorf("collections[%d]: empty id", i)
		}
		if strings.TrimSpace(c.DisplayName) == "" {
			return fmt.Errorf("collection %q: empty display_name", id)
		}
		if _, ok := seenCol[id]; ok {
			return fmt.Errorf("duplicate collection id %q", id)
		}
		seenCol[id] = struct{}{}
		seenModel := map[string]struct{}{}
		for j, r := range c.Rates {
			m := strings.TrimSpace(r.UpstreamModel)
			if m == "" {
				return fmt.Errorf("collection %q rates[%d]: empty upstream_model", id, j)
			}
			if _, ok := seenModel[m]; ok {
				return fmt.Errorf("collection %q: duplicate upstream_model %q", id, m)
			}
			seenModel[m] = struct{}{}
		}
	}
	seenProv := map[string]struct{}{}
	for i, b := range s.Bindings {
		pid := strings.TrimSpace(b.ProviderID)
		cid := strings.TrimSpace(b.CollectionID)
		if pid == "" || cid == "" {
			return fmt.Errorf("bindings[%d]: empty provider_id or collection_id", i)
		}
		if _, ok := seenProv[pid]; ok {
			return fmt.Errorf("duplicate binding provider_id %q", pid)
		}
		seenProv[pid] = struct{}{}
	}
	return nil
}

func rateEqual(open Rate, in RateInput) bool {
	if !floatPtrEqual(open.InputUncached, in.InputUncached) {
		return false
	}
	if !floatPtrEqual(open.InputCached, in.InputCached) {
		return false
	}
	if !floatPtrEqual(open.OutputUncached, in.OutputUncached) {
		return false
	}
	if !floatPtrEqual(open.OutputCached, in.OutputCached) {
		return false
	}
	if !floatPtrEqual(open.ImageInputUncached, in.ImageInputUncached) {
		return false
	}
	if !floatPtrEqual(open.ImageInputCached, in.ImageInputCached) {
		return false
	}
	if !floatPtrEqual(open.ImageOutput, in.ImageOutput) {
		return false
	}
	if strings.TrimSpace(open.Currency) != strings.TrimSpace(in.Currency) {
		return false
	}
	return strings.TrimSpace(derefString(open.Notes)) == strings.TrimSpace(derefString(in.Notes))
}

func floatPtrEqual(a, b *float64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func listDistinctModelsTx(ctx context.Context, tx pgx.Tx, collectionID string) ([]string, error) {
	rows, err := tx.Query(ctx, `
SELECT DISTINCT upstream_model
FROM llm_usage_price_rates
WHERE collection_id = $1`, collectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

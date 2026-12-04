package pricing

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound        = errors.New("not found")
	ErrPricingDisabled = errors.New("pricing store disabled")
)

// SeedEpoch is effective_from for bootstrap rates so the first version covers all history.
var SeedEpoch = time.Unix(0, 0).UTC()

const createTablesSQL = `
CREATE TABLE IF NOT EXISTS llm_usage_price_collections (
  id TEXT PRIMARY KEY,
  display_name TEXT NOT NULL,
  notes TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS llm_usage_price_rates (
  id BIGSERIAL PRIMARY KEY,
  collection_id TEXT NOT NULL REFERENCES llm_usage_price_collections(id),
  upstream_model TEXT NOT NULL,
  input_uncached_per_mtok NUMERIC(18,6),
  input_cached_per_mtok NUMERIC(18,6),
  output_uncached_per_mtok NUMERIC(18,6),
  output_cached_per_mtok NUMERIC(18,6),
  currency TEXT NOT NULL DEFAULT 'USD',
  notes TEXT,
  effective_from TIMESTAMPTZ NOT NULL,
  effective_to TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_llm_price_rate_lookup
  ON llm_usage_price_rates (collection_id, upstream_model, effective_from);
CREATE UNIQUE INDEX IF NOT EXISTS idx_llm_price_rate_latest
  ON llm_usage_price_rates (collection_id, upstream_model)
  WHERE effective_to IS NULL;

CREATE TABLE IF NOT EXISTS llm_usage_provider_price_bindings (
  provider_id TEXT PRIMARY KEY,
  collection_id TEXT NOT NULL REFERENCES llm_usage_price_collections(id),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
`

// migrateTablesSQL adds columns introduced after the original price table.
const migrateTablesSQL = `
ALTER TABLE llm_usage_price_rates ADD COLUMN IF NOT EXISTS image_input_uncached_per_mtok NUMERIC(18,6);
ALTER TABLE llm_usage_price_rates ADD COLUMN IF NOT EXISTS image_input_cached_per_mtok NUMERIC(18,6);
ALTER TABLE llm_usage_price_rates ADD COLUMN IF NOT EXISTS image_output_per_mtok NUMERIC(18,6);
`

// Collection is a named price catalog.
type Collection struct {
	ID          string    `json:"id"`
	DisplayName string    `json:"display_name"`
	Notes       *string   `json:"notes,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// Rate is one versioned price row for a model in a collection.
type Rate struct {
	ID                 int64      `json:"id"`
	CollectionID       string     `json:"collection_id"`
	UpstreamModel      string     `json:"upstream_model"`
	InputUncached      *float64   `json:"input_uncached_per_mtok"`
	InputCached        *float64   `json:"input_cached_per_mtok"`
	OutputUncached     *float64   `json:"output_uncached_per_mtok"`
	OutputCached       *float64   `json:"output_cached_per_mtok"`
	ImageInputUncached *float64   `json:"image_input_uncached_per_mtok"`
	ImageInputCached   *float64   `json:"image_input_cached_per_mtok"`
	ImageOutput        *float64   `json:"image_output_per_mtok"`
	Currency           string     `json:"currency"`
	Notes              *string    `json:"notes,omitempty"`
	EffectiveFrom      time.Time  `json:"effective_from"`
	EffectiveTo        *time.Time `json:"effective_to,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
}

// Binding maps a provider account to a collection.
type Binding struct {
	ProviderID   string    `json:"provider_id"`
	CollectionID string    `json:"collection_id"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// RateInput is the mutable price fields for upsert.
type RateInput struct {
	CollectionID       string
	UpstreamModel      string
	InputUncached      *float64
	InputCached        *float64
	OutputUncached     *float64
	OutputCached       *float64
	ImageInputUncached *float64
	ImageInputCached   *float64
	ImageOutput        *float64
	Currency           string
	Notes              *string
}

// SeedResult summarizes seedDefaults.
type SeedResult struct {
	CollectionsCreated int `json:"collections_created"`
	RatesCreated       int `json:"rates_created"`
	BindingsCreated    int `json:"bindings_created"`
}

// Store persists pricing catalogs on Postgres.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore creates tables and returns a Store.
func NewStore(ctx context.Context, pool *pgxpool.Pool) (*Store, error) {
	if pool == nil {
		return nil, fmt.Errorf("pricing store: nil pool")
	}
	if _, err := pool.Exec(ctx, createTablesSQL); err != nil {
		return nil, fmt.Errorf("pricing ddl: %w", err)
	}
	if _, err := pool.Exec(ctx, migrateTablesSQL); err != nil {
		return nil, fmt.Errorf("pricing migrate: %w", err)
	}
	return &Store{pool: pool}, nil
}

func (s *Store) require() error {
	if s == nil || s.pool == nil {
		return ErrPricingDisabled
	}
	return nil
}

// ListCollections returns all collections ordered by id.
func (s *Store) ListCollections(ctx context.Context) ([]Collection, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
SELECT id, display_name, notes, created_at
FROM llm_usage_price_collections
ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Collection
	for rows.Next() {
		var c Collection
		if err := rows.Scan(&c.ID, &c.DisplayName, &c.Notes, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpsertCollection creates or updates collection metadata.
func (s *Store) UpsertCollection(ctx context.Context, id, displayName string, notes *string) (Collection, error) {
	if err := s.require(); err != nil {
		return Collection{}, err
	}
	id = strings.TrimSpace(id)
	displayName = strings.TrimSpace(displayName)
	if id == "" || displayName == "" {
		return Collection{}, fmt.Errorf("id and display_name required")
	}
	var c Collection
	err := s.pool.QueryRow(ctx, `
INSERT INTO llm_usage_price_collections (id, display_name, notes)
VALUES ($1, $2, $3)
ON CONFLICT (id) DO UPDATE SET
  display_name = EXCLUDED.display_name,
  notes = EXCLUDED.notes
RETURNING id, display_name, notes, created_at`, id, displayName, notes).
		Scan(&c.ID, &c.DisplayName, &c.Notes, &c.CreatedAt)
	return c, err
}

// DeleteCollectionResult summarizes cascading deletes.
type DeleteCollectionResult struct {
	RatesDeleted    int64 `json:"rates_deleted"`
	BindingsDeleted int64 `json:"bindings_deleted"`
}

// DeleteCollection removes a collection and cascades its rates and provider bindings.
func (s *Store) DeleteCollection(ctx context.Context, id string) (DeleteCollectionResult, error) {
	if err := s.require(); err != nil {
		return DeleteCollectionResult{}, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return DeleteCollectionResult{}, fmt.Errorf("id required")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return DeleteCollectionResult{}, err
	}
	defer tx.Rollback(ctx)

	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM llm_usage_price_collections WHERE id = $1)`, id).Scan(&exists); err != nil {
		return DeleteCollectionResult{}, err
	}
	if !exists {
		return DeleteCollectionResult{}, ErrNotFound
	}

	var res DeleteCollectionResult
	tag, err := tx.Exec(ctx, `DELETE FROM llm_usage_price_rates WHERE collection_id = $1`, id)
	if err != nil {
		return DeleteCollectionResult{}, err
	}
	res.RatesDeleted = tag.RowsAffected()

	tag, err = tx.Exec(ctx, `DELETE FROM llm_usage_provider_price_bindings WHERE collection_id = $1`, id)
	if err != nil {
		return DeleteCollectionResult{}, err
	}
	res.BindingsDeleted = tag.RowsAffected()

	tag, err = tx.Exec(ctx, `DELETE FROM llm_usage_price_collections WHERE id = $1`, id)
	if err != nil {
		return DeleteCollectionResult{}, err
	}
	if tag.RowsAffected() == 0 {
		return DeleteCollectionResult{}, ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return DeleteCollectionResult{}, err
	}
	return res, nil
}

// ListLatestRates returns open-ended rates, optionally filtered by collection.
func (s *Store) ListLatestRates(ctx context.Context, collectionID string) ([]Rate, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	collectionID = strings.TrimSpace(collectionID)
	var (
		rows pgx.Rows
		err  error
	)
	if collectionID == "" {
		rows, err = s.pool.Query(ctx, `
SELECT id, collection_id, upstream_model,
  input_uncached_per_mtok, input_cached_per_mtok, output_uncached_per_mtok, output_cached_per_mtok,
  image_input_uncached_per_mtok, image_input_cached_per_mtok, image_output_per_mtok,
  currency, notes, effective_from, effective_to, created_at
FROM llm_usage_price_rates
WHERE effective_to IS NULL
ORDER BY collection_id, upstream_model`)
	} else {
		rows, err = s.pool.Query(ctx, `
SELECT id, collection_id, upstream_model,
  input_uncached_per_mtok, input_cached_per_mtok, output_uncached_per_mtok, output_cached_per_mtok,
  image_input_uncached_per_mtok, image_input_cached_per_mtok, image_output_per_mtok,
  currency, notes, effective_from, effective_to, created_at
FROM llm_usage_price_rates
WHERE effective_to IS NULL AND collection_id = $1
ORDER BY upstream_model`, collectionID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRates(rows)
}

// ListRateHistory returns all versions for a model series, newest first.
func (s *Store) ListRateHistory(ctx context.Context, collectionID, upstreamModel string) ([]Rate, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	collectionID = strings.TrimSpace(collectionID)
	upstreamModel = strings.TrimSpace(upstreamModel)
	if collectionID == "" || upstreamModel == "" {
		return nil, fmt.Errorf("collection_id and upstream_model required")
	}
	rows, err := s.pool.Query(ctx, `
SELECT id, collection_id, upstream_model,
  input_uncached_per_mtok, input_cached_per_mtok, output_uncached_per_mtok, output_cached_per_mtok,
  image_input_uncached_per_mtok, image_input_cached_per_mtok, image_output_per_mtok,
  currency, notes, effective_from, effective_to, created_at
FROM llm_usage_price_rates
WHERE collection_id = $1 AND upstream_model = $2
ORDER BY effective_from DESC`, collectionID, upstreamModel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRates(rows)
}

// ListRatesOverlapping returns rate versions that overlap [from, to).
func (s *Store) ListRatesOverlapping(ctx context.Context, from, to time.Time) ([]Rate, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	if !from.Before(to) {
		return nil, fmt.Errorf("from must be before to")
	}
	rows, err := s.pool.Query(ctx, `
SELECT id, collection_id, upstream_model,
  input_uncached_per_mtok, input_cached_per_mtok, output_uncached_per_mtok, output_cached_per_mtok,
  image_input_uncached_per_mtok, image_input_cached_per_mtok, image_output_per_mtok,
  currency, notes, effective_from, effective_to, created_at
FROM llm_usage_price_rates
WHERE effective_from < $2
  AND (effective_to IS NULL OR effective_to > $1)
ORDER BY collection_id, upstream_model, effective_from`, from.UTC(), to.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRates(rows)
}

// UpsertLatestRate closes the current open rate (if any) and inserts a new latest.
func (s *Store) UpsertLatestRate(ctx context.Context, in RateInput, now time.Time) (Rate, error) {
	if err := s.require(); err != nil {
		return Rate{}, err
	}
	in, now, err := normalizeRateInput(in, now)
	if err != nil {
		return Rate{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Rate{}, err
	}
	defer tx.Rollback(ctx)

	r, err := upsertLatestRateTx(ctx, tx, in, now)
	if err != nil {
		return Rate{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Rate{}, err
	}
	return r, nil
}

func normalizeRateInput(in RateInput, now time.Time) (RateInput, time.Time, error) {
	in.CollectionID = strings.TrimSpace(in.CollectionID)
	in.UpstreamModel = strings.TrimSpace(in.UpstreamModel)
	if in.CollectionID == "" || in.UpstreamModel == "" {
		return RateInput{}, time.Time{}, fmt.Errorf("collection_id and upstream_model required")
	}
	in.Currency = strings.TrimSpace(in.Currency)
	if in.Currency == "" {
		in.Currency = "USD"
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	return in, now, nil
}

func upsertLatestRateTx(ctx context.Context, tx pgx.Tx, in RateInput, now time.Time) (Rate, error) {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM llm_usage_price_collections WHERE id = $1)`, in.CollectionID).Scan(&exists); err != nil {
		return Rate{}, err
	}
	if !exists {
		return Rate{}, fmt.Errorf("unknown collection %q", in.CollectionID)
	}

	tag, err := tx.Exec(ctx, `
UPDATE llm_usage_price_rates
SET effective_to = $3
WHERE collection_id = $1 AND upstream_model = $2 AND effective_to IS NULL
  AND effective_from < $3`, in.CollectionID, in.UpstreamModel, now)
	if err != nil {
		return Rate{}, err
	}
	// If an open row already starts at/after now (clock skew / rapid writes), close it with a tiny bump.
	if tag.RowsAffected() == 0 {
		_, err = tx.Exec(ctx, `
UPDATE llm_usage_price_rates
SET effective_to = effective_from + interval '1 microsecond'
WHERE collection_id = $1 AND upstream_model = $2 AND effective_to IS NULL`, in.CollectionID, in.UpstreamModel)
		if err != nil {
			return Rate{}, err
		}
	}

	var r Rate
	err = tx.QueryRow(ctx, `
INSERT INTO llm_usage_price_rates (
  collection_id, upstream_model,
  input_uncached_per_mtok, input_cached_per_mtok, output_uncached_per_mtok, output_cached_per_mtok,
  image_input_uncached_per_mtok, image_input_cached_per_mtok, image_output_per_mtok,
  currency, notes, effective_from, effective_to
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,NULL)
RETURNING id, collection_id, upstream_model,
  input_uncached_per_mtok, input_cached_per_mtok, output_uncached_per_mtok, output_cached_per_mtok,
  image_input_uncached_per_mtok, image_input_cached_per_mtok, image_output_per_mtok,
  currency, notes, effective_from, effective_to, created_at`,
		in.CollectionID, in.UpstreamModel,
		in.InputUncached, in.InputCached, in.OutputUncached, in.OutputCached,
		in.ImageInputUncached, in.ImageInputCached, in.ImageOutput,
		in.Currency, in.Notes, now,
	).Scan(
		&r.ID, &r.CollectionID, &r.UpstreamModel,
		&r.InputUncached, &r.InputCached, &r.OutputUncached, &r.OutputCached,
		&r.ImageInputUncached, &r.ImageInputCached, &r.ImageOutput,
		&r.Currency, &r.Notes, &r.EffectiveFrom, &r.EffectiveTo, &r.CreatedAt,
	)
	return r, err
}

// RateUpdate patches an existing rate version (prices and/or effective_from).
type RateUpdate struct {
	ID                 int64
	EffectiveFrom      time.Time
	InputUncached      *float64
	InputCached        *float64
	OutputUncached     *float64
	OutputCached       *float64
	ImageInputUncached *float64
	ImageInputCached   *float64
	ImageOutput        *float64
	Currency           string
	Notes              *string
}

// UpdateRate updates an existing rate row by id (prices + effective_from).
// To keep the version chain contiguous, the immediately previous rate's
// effective_to is set to the same timestamp (half-open [from, to)).
func (s *Store) UpdateRate(ctx context.Context, in RateUpdate) (Rate, error) {
	if err := s.require(); err != nil {
		return Rate{}, err
	}
	if in.ID <= 0 {
		return Rate{}, fmt.Errorf("id required")
	}
	if in.EffectiveFrom.IsZero() {
		return Rate{}, fmt.Errorf("effective_from required")
	}
	from := in.EffectiveFrom.UTC()
	currency := strings.TrimSpace(in.Currency)
	if currency == "" {
		currency = "USD"
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Rate{}, err
	}
	defer tx.Rollback(ctx)

	var cur Rate
	err = tx.QueryRow(ctx, `
SELECT id, collection_id, upstream_model,
  input_uncached_per_mtok, input_cached_per_mtok, output_uncached_per_mtok, output_cached_per_mtok,
  image_input_uncached_per_mtok, image_input_cached_per_mtok, image_output_per_mtok,
  currency, notes, effective_from, effective_to, created_at
FROM llm_usage_price_rates
WHERE id = $1
FOR UPDATE`, in.ID).Scan(
		&cur.ID, &cur.CollectionID, &cur.UpstreamModel,
		&cur.InputUncached, &cur.InputCached, &cur.OutputUncached, &cur.OutputCached,
		&cur.ImageInputUncached, &cur.ImageInputCached, &cur.ImageOutput,
		&cur.Currency, &cur.Notes, &cur.EffectiveFrom, &cur.EffectiveTo, &cur.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Rate{}, ErrNotFound
	}
	if err != nil {
		return Rate{}, err
	}
	if cur.EffectiveTo != nil && !from.Before(*cur.EffectiveTo) {
		return Rate{}, fmt.Errorf("effective_from must be before effective_to")
	}

	var prevID int64
	var prevFrom time.Time
	err = tx.QueryRow(ctx, `
SELECT id, effective_from
FROM llm_usage_price_rates
WHERE collection_id = $1 AND upstream_model = $2
  AND effective_from < $3
ORDER BY effective_from DESC
LIMIT 1
FOR UPDATE`, cur.CollectionID, cur.UpstreamModel, cur.EffectiveFrom).Scan(&prevID, &prevFrom)
	hasPrev := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Rate{}, err
	}
	if hasPrev {
		if !from.After(prevFrom) {
			return Rate{}, fmt.Errorf("effective_from must be after previous version (%s)", prevFrom.UTC().Format(time.RFC3339Nano))
		}
		if _, err := tx.Exec(ctx, `
UPDATE llm_usage_price_rates
SET effective_to = $2
WHERE id = $1`, prevID, from); err != nil {
			return Rate{}, err
		}
	}

	var r Rate
	err = tx.QueryRow(ctx, `
UPDATE llm_usage_price_rates
SET effective_from = $2,
    input_uncached_per_mtok = $3,
    input_cached_per_mtok = $4,
    output_uncached_per_mtok = $5,
    output_cached_per_mtok = $6,
    image_input_uncached_per_mtok = $7,
    image_input_cached_per_mtok = $8,
    image_output_per_mtok = $9,
    currency = $10,
    notes = $11
WHERE id = $1
RETURNING id, collection_id, upstream_model,
  input_uncached_per_mtok, input_cached_per_mtok, output_uncached_per_mtok, output_cached_per_mtok,
  image_input_uncached_per_mtok, image_input_cached_per_mtok, image_output_per_mtok,
  currency, notes, effective_from, effective_to, created_at`,
		in.ID, from,
		in.InputUncached, in.InputCached, in.OutputUncached, in.OutputCached,
		in.ImageInputUncached, in.ImageInputCached, in.ImageOutput,
		currency, in.Notes,
	).Scan(
		&r.ID, &r.CollectionID, &r.UpstreamModel,
		&r.InputUncached, &r.InputCached, &r.OutputUncached, &r.OutputCached,
		&r.ImageInputUncached, &r.ImageInputCached, &r.ImageOutput,
		&r.Currency, &r.Notes, &r.EffectiveFrom, &r.EffectiveTo, &r.CreatedAt,
	)
	if err != nil {
		return Rate{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Rate{}, err
	}
	return r, nil
}

// DeleteRateSeriesResult summarizes a hard-delete of one model series.
type DeleteRateSeriesResult struct {
	RatesDeleted int64 `json:"rates_deleted"`
}

// DeleteRateSeries removes every rate version for a model in a collection.
func (s *Store) DeleteRateSeries(ctx context.Context, collectionID, upstreamModel string) (DeleteRateSeriesResult, error) {
	if err := s.require(); err != nil {
		return DeleteRateSeriesResult{}, err
	}
	collectionID = strings.TrimSpace(collectionID)
	upstreamModel = strings.TrimSpace(upstreamModel)
	if collectionID == "" || upstreamModel == "" {
		return DeleteRateSeriesResult{}, fmt.Errorf("collection_id and upstream_model required")
	}
	tag, err := s.pool.Exec(ctx, `
DELETE FROM llm_usage_price_rates
WHERE collection_id = $1 AND upstream_model = $2`, collectionID, upstreamModel)
	if err != nil {
		return DeleteRateSeriesResult{}, err
	}
	n := tag.RowsAffected()
	if n == 0 {
		return DeleteRateSeriesResult{}, ErrNotFound
	}
	return DeleteRateSeriesResult{RatesDeleted: n}, nil
}

// CloseLatestRate soft-closes the open rate interval.
func (s *Store) CloseLatestRate(ctx context.Context, collectionID, upstreamModel string, now time.Time) error {
	if err := s.require(); err != nil {
		return err
	}
	collectionID = strings.TrimSpace(collectionID)
	upstreamModel = strings.TrimSpace(upstreamModel)
	if collectionID == "" || upstreamModel == "" {
		return fmt.Errorf("collection_id and upstream_model required")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	tag, err := s.pool.Exec(ctx, `
UPDATE llm_usage_price_rates
SET effective_to = $3
WHERE collection_id = $1 AND upstream_model = $2 AND effective_to IS NULL
  AND effective_from < $3`, collectionID, upstreamModel, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListBindings returns all provider → collection bindings.
func (s *Store) ListBindings(ctx context.Context) ([]Binding, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
SELECT provider_id, collection_id, updated_at
FROM llm_usage_provider_price_bindings
ORDER BY provider_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Binding
	for rows.Next() {
		var b Binding
		if err := rows.Scan(&b.ProviderID, &b.CollectionID, &b.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// UpsertBinding sets provider_id → collection_id.
func (s *Store) UpsertBinding(ctx context.Context, providerID, collectionID string) (Binding, error) {
	if err := s.require(); err != nil {
		return Binding{}, err
	}
	providerID = strings.TrimSpace(providerID)
	collectionID = strings.TrimSpace(collectionID)
	if providerID == "" || collectionID == "" {
		return Binding{}, fmt.Errorf("provider_id and collection_id required")
	}
	var b Binding
	err := s.pool.QueryRow(ctx, `
INSERT INTO llm_usage_provider_price_bindings (provider_id, collection_id, updated_at)
VALUES ($1, $2, now())
ON CONFLICT (provider_id) DO UPDATE SET
  collection_id = EXCLUDED.collection_id,
  updated_at = now()
RETURNING provider_id, collection_id, updated_at`, providerID, collectionID).
		Scan(&b.ProviderID, &b.CollectionID, &b.UpdatedAt)
	return b, err
}

// DeleteBinding removes a provider binding.
func (s *Store) DeleteBinding(ctx context.Context, providerID string) error {
	if err := s.require(); err != nil {
		return err
	}
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		return fmt.Errorf("provider_id required")
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM llm_usage_provider_price_bindings WHERE provider_id = $1`, providerID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Resolve returns the rate for provider+model at time at.
func (s *Store) Resolve(ctx context.Context, providerID, upstreamModel string, at time.Time) (*Rate, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	providerID = strings.TrimSpace(providerID)
	upstreamModel = strings.TrimSpace(upstreamModel)
	if providerID == "" || upstreamModel == "" {
		return nil, fmt.Errorf("provider_id and upstream_model required")
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	var r Rate
	err := s.pool.QueryRow(ctx, `
SELECT r.id, r.collection_id, r.upstream_model,
  r.input_uncached_per_mtok, r.input_cached_per_mtok, r.output_uncached_per_mtok, r.output_cached_per_mtok,
  r.image_input_uncached_per_mtok, r.image_input_cached_per_mtok, r.image_output_per_mtok,
  r.currency, r.notes, r.effective_from, r.effective_to, r.created_at
FROM llm_usage_provider_price_bindings b
JOIN llm_usage_price_rates r
  ON r.collection_id = b.collection_id
 AND r.upstream_model = $2
WHERE b.provider_id = $1
  AND r.effective_from <= $3
  AND (r.effective_to IS NULL OR $3 < r.effective_to)
ORDER BY r.effective_from DESC
LIMIT 1`, providerID, upstreamModel, at).Scan(
		&r.ID, &r.CollectionID, &r.UpstreamModel,
		&r.InputUncached, &r.InputCached, &r.OutputUncached, &r.OutputCached,
		&r.ImageInputUncached, &r.ImageInputCached, &r.ImageOutput,
		&r.Currency, &r.Notes, &r.EffectiveFrom, &r.EffectiveTo, &r.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// SeedDefaults inserts missing collections/rates/bindings from embedded YAML.
// New rates use SeedEpoch as effective_from so the first version covers all history.
func (s *Store) SeedDefaults(ctx context.Context, now time.Time) (SeedResult, error) {
	if err := s.require(); err != nil {
		return SeedResult{}, err
	}
	defs, err := LoadEmbeddedDefaults()
	if err != nil {
		return SeedResult{}, err
	}
	_ = now // kept for API compatibility; bootstrap rates always start at SeedEpoch
	var res SeedResult
	for _, c := range defs.Collections {
		var exists bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM llm_usage_price_collections WHERE id = $1)`, c.ID).Scan(&exists); err != nil {
			return res, err
		}
		if !exists {
			notes := optionalString(c.Notes)
			if _, err := s.UpsertCollection(ctx, c.ID, c.DisplayName, notes); err != nil {
				return res, err
			}
			res.CollectionsCreated++
		}
		for _, rate := range c.Rates {
			var hasSeries bool
			if err := s.pool.QueryRow(ctx, `
SELECT EXISTS(
  SELECT 1 FROM llm_usage_price_rates
  WHERE collection_id = $1 AND upstream_model = $2
)`, c.ID, rate.UpstreamModel).Scan(&hasSeries); err != nil {
				return res, err
			}
			if hasSeries {
				continue
			}
			currency := defs.Currency
			if strings.TrimSpace(currency) == "" {
				currency = "USD"
			}
			if _, err := s.UpsertLatestRate(ctx, RateInput{
				CollectionID:       c.ID,
				UpstreamModel:      rate.UpstreamModel,
				InputUncached:      rate.InputUncached,
				InputCached:        rate.InputCached,
				OutputUncached:     rate.OutputUncached,
				OutputCached:       rate.OutputCached,
				ImageInputUncached: rate.ImageInputUncached,
				ImageInputCached:   rate.ImageInputCached,
				ImageOutput:        rate.ImageOutput,
				Currency:           currency,
			}, SeedEpoch); err != nil {
				return res, err
			}
			res.RatesCreated++
		}
	}
	for _, b := range defs.Bindings {
		var exists bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM llm_usage_provider_price_bindings WHERE provider_id = $1)`, b.ProviderID).Scan(&exists); err != nil {
			return res, err
		}
		if exists {
			continue
		}
		if _, err := s.UpsertBinding(ctx, b.ProviderID, b.CollectionID); err != nil {
			return res, err
		}
		res.BindingsCreated++
	}
	return res, nil
}

func scanRates(rows pgx.Rows) ([]Rate, error) {
	var out []Rate
	for rows.Next() {
		var r Rate
		if err := rows.Scan(
			&r.ID, &r.CollectionID, &r.UpstreamModel,
			&r.InputUncached, &r.InputCached, &r.OutputUncached, &r.OutputCached,
			&r.ImageInputUncached, &r.ImageInputCached, &r.ImageOutput,
			&r.Currency, &r.Notes, &r.EffectiveFrom, &r.EffectiveTo, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func optionalString(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

package pricing

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Integration tests require a dedicated DSN so they never touch the local app DB
// (HYSP_LLM_ROUTER_DB_DSN / docker-compose). Set e.g.:
//
//	HYSP_LLM_ROUTER_PRICING_TEST_DSN=postgres://…/llm_router_pricing_test?sslmode=disable
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("HYSP_LLM_ROUTER_PRICING_TEST_DSN")
	if dsn == "" {
		t.Skip("HYSP_LLM_ROUTER_PRICING_TEST_DSN not set (refusing HYSP_LLM_ROUTER_DB_DSN to avoid polluting local data)")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("pgxpool: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Skipf("postgres unreachable: %v", err)
	}
	return pool
}

func testStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	pool := testPool(t)
	s, err := NewStore(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func uniqueID(prefix string) string {
	return prefix + "-" + time.Now().UTC().Format("150405.000000")
}

// trackCollection schedules cascade-delete of a collection (rates + bindings) after the test.
func trackCollection(t *testing.T, s *Store, id string) {
	t.Helper()
	t.Cleanup(func() {
		_, _ = s.DeleteCollection(context.Background(), id)
	})
}

// trackBinding deletes a provider binding after the test (if still present).
func trackBinding(t *testing.T, s *Store, providerID string) {
	t.Helper()
	t.Cleanup(func() {
		_ = s.DeleteBinding(context.Background(), providerID)
	})
}

func TestStore_sharedCollectionAcrossProviders(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	colID := uniqueID("col-share")
	model := "gpt-test-shared"
	p1, p2 := uniqueID("prov-a"), uniqueID("prov-b")
	trackCollection(t, s, colID)
	trackBinding(t, s, p1)
	trackBinding(t, s, p2)

	if _, err := s.UpsertCollection(ctx, colID, "Shared", nil); err != nil {
		t.Fatal(err)
	}
	in := 1.0
	out := 2.0
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	if _, err := s.UpsertLatestRate(ctx, RateInput{
		CollectionID: colID, UpstreamModel: model,
		InputUncached: &in, OutputUncached: &out,
	}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertBinding(ctx, p1, colID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertBinding(ctx, p2, colID); err != nil {
		t.Fatal(err)
	}

	at := now.Add(time.Minute)
	r1, err := s.Resolve(ctx, p1, model, at)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := s.Resolve(ctx, p2, model, at)
	if err != nil {
		t.Fatal(err)
	}
	if r1.ID != r2.ID {
		t.Fatalf("expected same rate id, got %d vs %d", r1.ID, r2.ID)
	}
	if r1.InputUncached == nil || *r1.InputUncached != 1.0 {
		t.Fatalf("input: %#v", r1.InputUncached)
	}
}

func TestStore_versionBumpResolveByTime(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	colID := uniqueID("col-ver")
	model := "gpt-test-ver"
	prov := uniqueID("prov-ver")
	trackCollection(t, s, colID)
	trackBinding(t, s, prov)

	if _, err := s.UpsertCollection(ctx, colID, "Ver", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertBinding(ctx, prov, colID); err != nil {
		t.Fatal(err)
	}

	v1 := 1.0
	t1 := time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC)
	if _, err := s.UpsertLatestRate(ctx, RateInput{
		CollectionID: colID, UpstreamModel: model, InputUncached: &v1,
	}, t1); err != nil {
		t.Fatal(err)
	}

	v2 := 9.0
	t2 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	if _, err := s.UpsertLatestRate(ctx, RateInput{
		CollectionID: colID, UpstreamModel: model, InputUncached: &v2,
	}, t2); err != nil {
		t.Fatal(err)
	}

	hist, err := s.ListRateHistory(ctx, colID, model)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 2 {
		t.Fatalf("history len=%d", len(hist))
	}
	if hist[0].EffectiveTo != nil {
		t.Fatal("latest should have null effective_to")
	}
	if hist[1].EffectiveTo == nil || !hist[1].EffectiveTo.Equal(t2) {
		t.Fatalf("old effective_to: %#v want %v", hist[1].EffectiveTo, t2)
	}

	old, err := s.Resolve(ctx, prov, model, t1.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if old.InputUncached == nil || *old.InputUncached != 1.0 {
		t.Fatalf("old rate: %#v", old.InputUncached)
	}
	neu, err := s.Resolve(ctx, prov, model, t2.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if neu.InputUncached == nil || *neu.InputUncached != 9.0 {
		t.Fatalf("new rate: %#v", neu.InputUncached)
	}

	atBoundary, err := s.Resolve(ctx, prov, model, t2)
	if err != nil {
		t.Fatal(err)
	}
	if atBoundary.InputUncached == nil || *atBoundary.InputUncached != 9.0 {
		t.Fatalf("boundary rate: %#v", atBoundary.InputUncached)
	}
}

func TestStore_seedIdempotent(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

	defs, err := LoadEmbeddedDefaults()
	if err != nil || len(defs.Bindings) == 0 {
		t.Fatal(err)
	}

	// Snapshot what already exists so cleanup only removes rows this test created.
	existingCol := map[string]bool{}
	existingBind := map[string]bool{}
	for _, c := range defs.Collections {
		var ok bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM llm_usage_price_collections WHERE id = $1)`, c.ID).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		existingCol[c.ID] = ok
	}
	for _, b := range defs.Bindings {
		var ok bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM llm_usage_provider_price_bindings WHERE provider_id = $1)`, b.ProviderID).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		existingBind[b.ProviderID] = ok
	}
	t.Cleanup(func() {
		cctx := context.Background()
		for _, b := range defs.Bindings {
			if !existingBind[b.ProviderID] {
				_ = s.DeleteBinding(cctx, b.ProviderID)
			}
		}
		for _, c := range defs.Collections {
			if !existingCol[c.ID] {
				_, _ = s.DeleteCollection(cctx, c.ID)
			}
		}
	})

	r1, err := s.SeedDefaults(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := s.SeedDefaults(ctx, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if r2.CollectionsCreated != 0 || r2.RatesCreated != 0 || r2.BindingsCreated != 0 {
		t.Fatalf("second seed should be no-op, got %+v (first %+v)", r2, r1)
	}

	b := defs.Bindings[0]
	altCol := uniqueID("alt-col")
	trackCollection(t, s, altCol)
	if _, err := s.UpsertCollection(ctx, altCol, "Alt", nil); err != nil {
		t.Fatal(err)
	}
	origCollectionID := b.CollectionID
	if _, err := s.UpsertBinding(ctx, b.ProviderID, altCol); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if existingBind[b.ProviderID] {
			_, _ = s.UpsertBinding(context.Background(), b.ProviderID, origCollectionID)
		} else {
			_ = s.DeleteBinding(context.Background(), b.ProviderID)
		}
	})

	if _, err := s.SeedDefaults(ctx, now); err != nil {
		t.Fatal(err)
	}
	bindings, err := s.ListBindings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found *Binding
	for i := range bindings {
		if bindings[i].ProviderID == b.ProviderID {
			found = &bindings[i]
			break
		}
	}
	if found == nil || found.CollectionID != altCol {
		t.Fatalf("seed overwrote binding: %#v", found)
	}

	// Fresh seed rates (if any were created in this run) start at SeedEpoch.
	if r1.RatesCreated > 0 {
		rates, err := s.ListLatestRates(ctx, defs.Collections[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(rates) == 0 {
			t.Fatal("expected seeded rates")
		}
		if !rates[0].EffectiveFrom.Equal(SeedEpoch) {
			t.Fatalf("seed effective_from want %v got %v", SeedEpoch, rates[0].EffectiveFrom)
		}
	}
}

func TestStore_updateEffectiveFrom(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	colID := uniqueID("col-ef")
	model := "gpt-ef"
	trackCollection(t, s, colID)
	if _, err := s.UpsertCollection(ctx, colID, "EF", nil); err != nil {
		t.Fatal(err)
	}
	v := 1.0
	t1 := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	r, err := s.UpsertLatestRate(ctx, RateInput{
		CollectionID: colID, UpstreamModel: model, InputUncached: &v,
	}, t1)
	if err != nil {
		t.Fatal(err)
	}
	back := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	newPrice := 2.5
	updated, err := s.UpdateRate(ctx, RateUpdate{
		ID: r.ID, EffectiveFrom: back, InputUncached: &newPrice,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.EffectiveFrom.Equal(back) {
		t.Fatalf("effective_from: got %v want %v", updated.EffectiveFrom, back)
	}
	if updated.InputUncached == nil || *updated.InputUncached != newPrice {
		t.Fatalf("input price: %#v", updated.InputUncached)
	}

	t2 := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	r2, err := s.UpsertLatestRate(ctx, RateInput{
		CollectionID: colID, UpstreamModel: model, InputUncached: &v,
	}, t2)
	if err != nil {
		t.Fatal(err)
	}
	// Closed first version: cannot move from past its effective_to.
	if _, err := s.UpdateRate(ctx, RateUpdate{
		ID: r.ID, EffectiveFrom: t2.Add(time.Hour), InputUncached: &v,
	}); err == nil {
		t.Fatal("expected error when effective_from >= effective_to")
	}
	// Moving latest from earlier also closes previous at the same boundary.
	earlier := time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC)
	u2, err := s.UpdateRate(ctx, RateUpdate{
		ID: r2.ID, EffectiveFrom: earlier, InputUncached: &v,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !u2.EffectiveFrom.Equal(earlier) {
		t.Fatalf("latest effective_from: got %v want %v", u2.EffectiveFrom, earlier)
	}
	hist, err := s.ListRateHistory(ctx, colID, model)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 2 {
		t.Fatalf("want 2 versions, got %d", len(hist))
	}
	// History is DESC by effective_from: [latest, previous]
	if hist[0].ID != r2.ID || !hist[0].EffectiveFrom.Equal(earlier) {
		t.Fatalf("latest row: %#v", hist[0])
	}
	if hist[1].ID != r.ID || hist[1].EffectiveTo == nil || !hist[1].EffectiveTo.Equal(earlier) {
		t.Fatalf("previous effective_to should match new from: %#v", hist[1])
	}
	// Cannot move latest to at/before previous.from
	if _, err := s.UpdateRate(ctx, RateUpdate{
		ID: r2.ID, EffectiveFrom: back, InputUncached: &v,
	}); err == nil {
		t.Fatal("expected error when effective_from <= previous.from")
	}
}

func TestStore_uniqueLatestIndex(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	colID := uniqueID("col-uniq")
	model := "gpt-uniq"
	trackCollection(t, s, colID)
	if _, err := s.UpsertCollection(ctx, colID, "Uniq", nil); err != nil {
		t.Fatal(err)
	}
	v := 1.0
	now := time.Now().UTC().Truncate(time.Millisecond)
	if _, err := s.UpsertLatestRate(ctx, RateInput{
		CollectionID: colID, UpstreamModel: model, InputUncached: &v,
	}, now); err != nil {
		t.Fatal(err)
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO llm_usage_price_rates (
  collection_id, upstream_model, input_uncached_per_mtok, currency, effective_from, effective_to
) VALUES ($1, $2, 2, 'USD', $3, NULL)`, colID, model, now.Add(time.Second))
	if err == nil {
		t.Fatal("expected unique violation")
	}
}

func TestStore_closeLatest(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	colID := uniqueID("col-close")
	model := "gpt-close"
	trackCollection(t, s, colID)
	if _, err := s.UpsertCollection(ctx, colID, "Close", nil); err != nil {
		t.Fatal(err)
	}
	v := 3.0
	t0 := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	if _, err := s.UpsertLatestRate(ctx, RateInput{
		CollectionID: colID, UpstreamModel: model, InputUncached: &v,
	}, t0); err != nil {
		t.Fatal(err)
	}
	t1 := t0.Add(2 * time.Hour)
	if err := s.CloseLatestRate(ctx, colID, model, t1); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseLatestRate(ctx, colID, model, t1.Add(time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second close: %v", err)
	}
	latest, err := s.ListLatestRates(ctx, colID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range latest {
		if r.UpstreamModel == model {
			t.Fatal("closed rate should not appear in latest")
		}
	}
}

func TestStore_listRatesOverlapping(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	colID := uniqueID("col-ov")
	model := "gpt-ov"
	trackCollection(t, s, colID)
	if _, err := s.UpsertCollection(ctx, colID, "Ov", nil); err != nil {
		t.Fatal(err)
	}
	v1, v2 := 1.0, 2.0
	t1 := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 5, 10, 0, 0, 0, 0, time.UTC)
	if _, err := s.UpsertLatestRate(ctx, RateInput{
		CollectionID: colID, UpstreamModel: model, InputUncached: &v1,
	}, t1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertLatestRate(ctx, RateInput{
		CollectionID: colID, UpstreamModel: model, InputUncached: &v2,
	}, t2); err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 5, 5, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 5, 15, 0, 0, 0, 0, time.UTC)
	rows, err := s.ListRatesOverlapping(ctx, from, to)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	for _, r := range rows {
		if r.CollectionID == colID && r.UpstreamModel == model {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("expected 2 overlapping versions, got %d", n)
	}
}

func TestStore_deleteCollectionCascades(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	colID := uniqueID("col-del")
	prov := uniqueID("prov-del")
	model := "gpt-del"
	// No trackCollection: this test deletes the collection itself.
	trackBinding(t, s, prov)
	if _, err := s.UpsertCollection(ctx, colID, "Del", nil); err != nil {
		t.Fatal(err)
	}
	v := 1.0
	if _, err := s.UpsertLatestRate(ctx, RateInput{
		CollectionID: colID, UpstreamModel: model, InputUncached: &v,
	}, time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertBinding(ctx, prov, colID); err != nil {
		t.Fatal(err)
	}

	res, err := s.DeleteCollection(ctx, colID)
	if err != nil {
		t.Fatal(err)
	}
	if res.RatesDeleted < 1 || res.BindingsDeleted != 1 {
		t.Fatalf("cascade counts: %+v", res)
	}
	if _, err := s.DeleteCollection(ctx, colID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	cols, err := s.ListCollections(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cols {
		if c.ID == colID {
			t.Fatal("collection still listed")
		}
	}
}

func TestStore_deleteRateSeries(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	colID := uniqueID("col-rm")
	model := "gpt-rm"
	trackCollection(t, s, colID)
	if _, err := s.UpsertCollection(ctx, colID, "Rm", nil); err != nil {
		t.Fatal(err)
	}
	v1, v2 := 1.0, 2.0
	t1 := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 6, 2, 0, 0, 0, 0, time.UTC)
	if _, err := s.UpsertLatestRate(ctx, RateInput{
		CollectionID: colID, UpstreamModel: model, InputUncached: &v1,
	}, t1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertLatestRate(ctx, RateInput{
		CollectionID: colID, UpstreamModel: model, InputUncached: &v2,
	}, t2); err != nil {
		t.Fatal(err)
	}
	keep := 3.0
	if _, err := s.UpsertLatestRate(ctx, RateInput{
		CollectionID: colID, UpstreamModel: "gpt-keep", InputUncached: &keep,
	}, t1); err != nil {
		t.Fatal(err)
	}

	res, err := s.DeleteRateSeries(ctx, colID, model)
	if err != nil {
		t.Fatal(err)
	}
	if res.RatesDeleted != 2 {
		t.Fatalf("deleted %d, want 2", res.RatesDeleted)
	}
	if _, err := s.DeleteRateSeries(ctx, colID, model); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second series delete: %v", err)
	}
	hist, err := s.ListRateHistory(ctx, colID, model)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 0 {
		t.Fatalf("history leftover: %d", len(hist))
	}
	latest, err := s.ListLatestRates(ctx, colID)
	if err != nil {
		t.Fatal(err)
	}
	if len(latest) != 1 || latest[0].UpstreamModel != "gpt-keep" {
		t.Fatalf("expected other model kept, got %+v", latest)
	}
}

func TestStore_exportImport(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	colID := uniqueID("col-snap")
	prov := uniqueID("prov-snap")
	trackCollection(t, s, colID)
	trackBinding(t, s, prov)
	if _, err := s.UpsertCollection(ctx, colID, "Snap", nil); err != nil {
		t.Fatal(err)
	}
	inU, outU := 1.25, 10.0
	if _, err := s.UpsertLatestRate(ctx, RateInput{
		CollectionID: colID, UpstreamModel: "gpt-a", InputUncached: &inU, OutputUncached: &outU,
	}, time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertBinding(ctx, prov, colID); err != nil {
		t.Fatal(err)
	}

	snap, err := s.ExportSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Kind != SnapshotKind || snap.Version != SnapshotVersion {
		t.Fatalf("header: %+v", snap)
	}
	var found *SnapshotCollection
	for i := range snap.Collections {
		if snap.Collections[i].ID == colID {
			found = &snap.Collections[i]
			break
		}
	}
	if found == nil || len(found.Rates) != 1 || found.Rates[0].UpstreamModel != "gpt-a" {
		t.Fatalf("export collection: %+v", found)
	}

	// Re-import same snapshot: rates unchanged.
	r1, err := s.ImportSnapshot(ctx, Snapshot{
		Kind:    SnapshotKind,
		Version: SnapshotVersion,
		Collections: []SnapshotCollection{{
			ID: colID, DisplayName: "Snap",
			Rates: found.Rates,
		}},
	}, time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC), ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if r1.RatesUnchanged != 1 || r1.RatesCreated != 0 || r1.RatesUpdated != 0 {
		t.Fatalf("noop import: %+v", r1)
	}

	newIn := 9.0
	r2, err := s.ImportSnapshot(ctx, Snapshot{
		Kind:    SnapshotKind,
		Version: SnapshotVersion,
		Collections: []SnapshotCollection{{
			ID: colID, DisplayName: "Snap renamed",
			Rates: []SnapshotRate{{
				UpstreamModel:  "gpt-a",
				InputUncached:  &newIn,
				OutputUncached: &outU,
			}},
		}},
	}, time.Date(2026, 7, 3, 0, 0, 0, 0, time.UTC), ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if r2.RatesUpdated != 1 {
		t.Fatalf("price bump: %+v", r2)
	}
	cols, err := s.ListCollections(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cols {
		if c.ID == colID && c.DisplayName != "Snap renamed" {
			t.Fatalf("display_name not synced: %q", c.DisplayName)
		}
	}

	extra := 0.5
	if _, err := s.UpsertLatestRate(ctx, RateInput{
		CollectionID: colID, UpstreamModel: "gpt-extra", InputUncached: &extra,
	}, time.Date(2026, 7, 4, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	r3, err := s.ImportSnapshot(ctx, Snapshot{
		Kind:    SnapshotKind,
		Version: SnapshotVersion,
		Collections: []SnapshotCollection{{
			ID: colID, DisplayName: "Snap renamed",
			Rates: []SnapshotRate{{
				UpstreamModel:  "gpt-a",
				InputUncached:  &newIn,
				OutputUncached: &outU,
			}},
		}},
	}, time.Date(2026, 7, 5, 0, 0, 0, 0, time.UTC), ImportOptions{PruneMissingRates: true})
	if err != nil {
		t.Fatal(err)
	}
	if r3.RatesPruned != 1 {
		t.Fatalf("prune: %+v", r3)
	}
	latest, err := s.ListLatestRates(ctx, colID)
	if err != nil {
		t.Fatal(err)
	}
	if len(latest) != 1 || latest[0].UpstreamModel != "gpt-a" {
		t.Fatalf("after prune: %+v", latest)
	}
}

package usage

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/pricing"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRecorder_QueryCostEstimateDisabled(t *testing.T) {
	var r *Recorder
	_, err := r.QueryCostEstimate(t.Context(), QueryFilters{})
	if err != ErrUsageDisabled {
		t.Fatalf("got %v", err)
	}
	_, err = r.QueryCostTimeseries(t.Context(), QueryFilters{}, "hour")
	if err != ErrUsageDisabled {
		t.Fatalf("timeseries: got %v", err)
	}
	_, err = r.QueryCostBreakdown(t.Context(), QueryFilters{}, GroupByProviderID)
	if err != ErrUsageDisabled {
		t.Fatalf("breakdown: got %v", err)
	}
}

// Integration: same dedicated DSN as pricing tests (never touch app DB).
func TestRecorder_QueryCostEstimate(t *testing.T) {
	dsn := os.Getenv("HYSP_LLM_ROUTER_PRICING_TEST_DSN")
	if dsn == "" {
		t.Skip("HYSP_LLM_ROUTER_PRICING_TEST_DSN not set")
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

	rec, err := NewWithPool(ctx, pool, RawBodyNever, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rec.Close() })

	ps, err := pricing.NewStore(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}

	colID := "cost-est-col-" + time.Now().UTC().Format("150405.000000")
	prov := "cost-est-prov-" + time.Now().UTC().Format("150405.000000")
	model := "gpt-cost-est"
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = pool.Exec(cctx, `DELETE FROM llm_usage_records WHERE provider_id = $1`, prov)
		_ = ps.DeleteBinding(cctx, prov)
		_, _ = ps.DeleteCollection(cctx, colID)
	})

	if _, err := ps.UpsertCollection(ctx, colID, "Cost Est", nil); err != nil {
		t.Fatal(err)
	}
	inU, inC, outU := 1.0, 0.1, 2.0
	t0 := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := ps.UpsertLatestRate(ctx, pricing.RateInput{
		CollectionID:   colID,
		UpstreamModel:  model,
		InputUncached:  &inU,
		InputCached:    &inC,
		OutputUncached: &outU,
	}, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := ps.UpsertBinding(ctx, prov, colID); err != nil {
		t.Fatal(err)
	}

	// 1M uncached + 0.5M cached input, 0.25M output → $1 + $0.05 + $0.50 = $1.55
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	_, err = pool.Exec(ctx, `
INSERT INTO llm_usage_records (
  request_id, created_at, endpoint, modality, provider_id, upstream_model,
  stream, status_code, success, queue_wait_ms, upstream_headers_ms, ttfb_ms, decode_ms, total_ms,
  input_tokens, output_tokens, cache_read_tokens, parser_version
) VALUES (
  'cost-est-1', $1, '/v1/chat/completions', 'lm', $2, $3,
  false, 200, true, 0, 0, 0, 0, 10,
  1500000, 250000, 500000, 1
)`, at, prov, model)
	if err != nil {
		t.Fatal(err)
	}
	// Unpriced provider (no binding) contributes $0 but counts as a row.
	_, err = pool.Exec(ctx, `
INSERT INTO llm_usage_records (
  request_id, created_at, endpoint, modality, provider_id, upstream_model,
  stream, status_code, success, queue_wait_ms, upstream_headers_ms, ttfb_ms, decode_ms, total_ms,
  input_tokens, output_tokens, cache_read_tokens, parser_version
) VALUES (
  'cost-est-2', $1, '/v1/chat/completions', 'lm', 'unbound-prov', $2,
  false, 200, true, 0, 0, 0, 0, 10,
  1000000, 100000, 0, 1
)`, at, model)
	if err != nil {
		t.Fatal(err)
	}

	from := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 6, 2, 0, 0, 0, 0, time.UTC)
	tot, err := rec.QueryCostEstimate(ctx, QueryFilters{
		From: from, To: to, Modality: ModalityLM, ProviderID: "",
	})
	if err != nil {
		t.Fatal(err)
	}
	if tot.Rows < 2 {
		t.Fatalf("rows=%d", tot.Rows)
	}
	if tot.PricedRows < 1 {
		t.Fatalf("priced_rows=%d", tot.PricedRows)
	}
	// Filter to our provider only for exact amounts.
	tot, err = rec.QueryCostEstimate(ctx, QueryFilters{
		From: from, To: to, Modality: ModalityLM, ProviderID: prov,
	})
	if err != nil {
		t.Fatal(err)
	}
	if tot.Rows != 1 || tot.PricedRows != 1 {
		t.Fatalf("got rows=%d priced=%d", tot.Rows, tot.PricedRows)
	}
	const eps = 1e-9
	if abs(tot.InputUncached-1.0) > eps || abs(tot.InputCached-0.05) > eps || abs(tot.Output-0.5) > eps {
		t.Fatalf("costs: %#v", tot)
	}
	if abs(tot.Input-1.05) > eps || abs(tot.Total-1.55) > eps {
		t.Fatalf("totals: %#v", tot)
	}
	if abs(tot.ImageInput) > eps || abs(tot.ImageOutput) > eps {
		t.Fatalf("lm image cost should be 0: %#v", tot)
	}
}

func TestRecorder_QueryCostEstimateImageTokens(t *testing.T) {
	dsn := os.Getenv("HYSP_LLM_ROUTER_PRICING_TEST_DSN")
	if dsn == "" {
		t.Skip("HYSP_LLM_ROUTER_PRICING_TEST_DSN not set")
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

	rec, err := NewWithPool(ctx, pool, RawBodyNever, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rec.Close() })

	ps, err := pricing.NewStore(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}

	colID := "cost-img-col-" + time.Now().UTC().Format("150405.000000")
	prov := "cost-img-prov-" + time.Now().UTC().Format("150405.000000")
	model := "gpt-image-2"
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = pool.Exec(cctx, `DELETE FROM llm_usage_records WHERE provider_id = $1`, prov)
		_ = ps.DeleteBinding(cctx, prov)
		_, _ = ps.DeleteCollection(cctx, colID)
	})

	if _, err := ps.UpsertCollection(ctx, colID, "Image Cost", nil); err != nil {
		t.Fatal(err)
	}
	textIn, textCached, imageIn, imageCached, imageOut := 5.0, 1.25, 8.0, 2.0, 30.0
	t0 := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := ps.UpsertLatestRate(ctx, pricing.RateInput{
		CollectionID:       colID,
		UpstreamModel:      model,
		InputUncached:      &textIn,
		InputCached:        &textCached,
		ImageInputUncached: &imageIn,
		ImageInputCached:   &imageCached,
		ImageOutput:        &imageOut,
	}, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := ps.UpsertBinding(ctx, prov, colID); err != nil {
		t.Fatal(err)
	}

	// text uncached 100, text cached 6, image uncached 996, image cached 4, image output 4160
	// = 100*5 + 6*1.25 + 996*8 + 4*2 + 4160*30 all / 1e6
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	_, err = pool.Exec(ctx, `
INSERT INTO llm_usage_records (
  request_id, created_at, endpoint, modality, provider_id, upstream_model,
  stream, status_code, success, queue_wait_ms, upstream_headers_ms, ttfb_ms, decode_ms, total_ms,
  input_tokens, output_tokens, cache_read_tokens,
  image_input_tokens, image_cached_tokens, image_output_tokens,
  parser_version
) VALUES (
  'cost-img-1', $1, 'images', 'image', $2, $3,
  false, 200, true, 0, 0, 0, 0, 10,
  1106, 4160, 10,
  1000, 4, 4160,
  2
)`, at, prov, model)
	if err != nil {
		t.Fatal(err)
	}

	from := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC)
	tot, err := rec.QueryCostEstimate(ctx, QueryFilters{
		From: from, To: to, Modality: ModalityImage, ProviderID: prov,
	})
	if err != nil {
		t.Fatal(err)
	}
	if tot.Rows != 1 || tot.PricedRows != 1 {
		t.Fatalf("rows=%d priced=%d", tot.Rows, tot.PricedRows)
	}
	const eps = 1e-9
	wantTextIn := 100 * 5.0 / 1e6
	wantTextCached := 6 * 1.25 / 1e6
	wantImageIn := (996*8.0 + 4*2.0) / 1e6
	wantImageOut := 4160 * 30.0 / 1e6
	if abs(tot.InputUncached-(wantTextIn+996*8.0/1e6)) > eps {
		t.Fatalf("input uncached: got %v", tot.InputUncached)
	}
	if abs(tot.InputCached-(wantTextCached+4*2.0/1e6)) > eps {
		t.Fatalf("input cached: got %v", tot.InputCached)
	}
	if abs(tot.ImageInput-wantImageIn) > eps || abs(tot.ImageOutput-wantImageOut) > eps {
		t.Fatalf("image parts: %#v", tot)
	}
	if abs(tot.Output-wantImageOut) > eps || abs(tot.Total-(wantTextIn+wantTextCached+wantImageIn+wantImageOut)) > eps {
		t.Fatalf("totals: %#v", tot)
	}
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

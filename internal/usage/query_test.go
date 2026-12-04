package usage

import (
	"strings"
	"testing"
	"time"
)

func TestParseTimeRange_defaults(t *testing.T) {
	now := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	from, to, err := ParseTimeRange("", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if !to.Equal(now) {
		t.Fatalf("to: got %v want %v", to, now)
	}
	wantFrom := now.Add(-24 * time.Hour)
	if !from.Equal(wantFrom) {
		t.Fatalf("from: got %v want %v", from, wantFrom)
	}
}

func TestParseTimeRange_relative(t *testing.T) {
	now := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	from, to, err := ParseTimeRange("now-7d", "now", now)
	if err != nil {
		t.Fatal(err)
	}
	if !to.Equal(now) {
		t.Fatalf("to: %v", to)
	}
	if !from.Equal(now.Add(-7 * 24 * time.Hour)) {
		t.Fatalf("from: %v", from)
	}
}

func TestParseTimeRange_rfc3339(t *testing.T) {
	now := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	from, to, err := ParseTimeRange("2026-07-01T00:00:00Z", "2026-07-09T00:00:00Z", now)
	if err != nil {
		t.Fatal(err)
	}
	if from.Format(time.RFC3339) != "2026-07-01T00:00:00Z" {
		t.Fatalf("from: %v", from)
	}
	if to.Format(time.RFC3339) != "2026-07-09T00:00:00Z" {
		t.Fatalf("to: %v", to)
	}
}

func TestParseTimeRange_exceedsMax(t *testing.T) {
	now := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	_, _, err := ParseTimeRange("now-91d", "now", now)
	if err == nil {
		t.Fatal("expected error for >90d range")
	}
}

func TestParseTimeRange_fromAfterTo(t *testing.T) {
	now := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	_, _, err := ParseTimeRange("now", "now-1h", now)
	if err == nil {
		t.Fatal("expected error when from >= to")
	}
}

func TestParseGroupBy(t *testing.T) {
	g, err := ParseGroupBy("")
	if err != nil || g != GroupByProviderID {
		t.Fatalf("default: %v %v", g, err)
	}
	_, err = ParseGroupBy("bogus")
	if err == nil {
		t.Fatal("expected error")
	}
	g, err = ParseGroupBy("logical_model")
	if err != nil || g != GroupByLogicalModel {
		t.Fatalf("logical_model: %v %v", g, err)
	}
}

func TestParseBucket_auto(t *testing.T) {
	from := time.Date(2026, 7, 8, 0, 0, 0, 0, time.UTC)
	to := from.Add(24 * time.Hour)
	b, err := ParseBucket("", from, to)
	if err != nil || b != "hour" {
		t.Fatalf("short range: %q %v", b, err)
	}
	to = from.Add(72 * time.Hour)
	b, err = ParseBucket("", from, to)
	if err != nil || b != "day" {
		t.Fatalf("long range: %q %v", b, err)
	}
}

func TestParseBucket_explicit(t *testing.T) {
	from := time.Now().Add(-time.Hour)
	to := time.Now()
	b, err := ParseBucket("1d", from, to)
	if err != nil || b != "day" {
		t.Fatalf("1d: %q %v", b, err)
	}
	_, err = ParseBucket("1w", from, to)
	if err == nil {
		t.Fatal("expected error for invalid bucket")
	}
}

func TestParseEndpointFilter(t *testing.T) {
	ep, err := ParseEndpointFilter("", ModalityLM)
	if err != nil || ep != "" {
		t.Fatalf("empty: %q %v", ep, err)
	}
	ep, err = ParseEndpointFilter("chat", ModalityLM)
	if err != nil || ep != "chat" {
		t.Fatalf("chat: %q %v", ep, err)
	}
	_, err = ParseEndpointFilter("audio_speech", ModalityLM)
	if err == nil {
		t.Fatal("expected error for lm modality")
	}
	ep, err = ParseEndpointFilter("audio_speech", ModalityTTS)
	if err != nil || ep != "audio_speech" {
		t.Fatalf("tts endpoint: %q %v", ep, err)
	}
}

func TestTotals_SuccessRate(t *testing.T) {
	empty := Totals{}
	if empty.SuccessRate() != 0 {
		t.Fatal("empty should be 0")
	}
	tot := Totals{Requests: 10, SuccessCount: 8}
	r := tot.SuccessRate()
	if r != 0.8 {
		t.Fatalf("rate: %v", r)
	}
}

func TestBreakdownRow_SuccessRate(t *testing.T) {
	row := BreakdownRow{Requests: 4, SuccessCount: 3}
	if row.Requests > 0 {
		row.SuccessRate = float64(row.SuccessCount) / float64(row.Requests)
	}
	if row.SuccessRate != 0.75 {
		t.Fatalf("rate: %v", row.SuccessRate)
	}
	empty := BreakdownRow{}
	if empty.SuccessRate != 0 {
		t.Fatal("empty row should have 0 success rate")
	}
}

func TestRecorder_QueryDisabled(t *testing.T) {
	var r *Recorder
	_, err := r.QuerySummary(t.Context(), QueryFilters{}, GroupByProviderID)
	if err != ErrUsageDisabled {
		t.Fatalf("got %v", err)
	}
	meta, err := r.QueryMeta(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if meta.Enabled {
		t.Fatal("nil recorder should report disabled")
	}
	_, err = r.DeleteRecords(t.Context(), QueryFilters{})
	if err != ErrUsageDisabled {
		t.Fatalf("DeleteRecords: %v", err)
	}
	err = r.StreamRecords(t.Context(), QueryFilters{}, func(RecordRow) error { return nil })
	if err != ErrUsageDisabled {
		t.Fatalf("StreamRecords: %v", err)
	}
	_, err = r.DistinctProviders(t.Context())
	if err != ErrUsageDisabled {
		t.Fatalf("DistinctProviders: %v", err)
	}
}

func TestBuildWhere_unbounded(t *testing.T) {
	where, args := buildWhere(QueryFilters{Unbounded: true})
	if !strings.Contains(where, "modality") {
		t.Fatalf("unbounded should still filter modality: where=%q", where)
	}
	if len(args) != 1 || args[0] != string(ModalityLM) {
		t.Fatalf("args=%v", args)
	}

	where, args = buildWhere(QueryFilters{Unbounded: true, ProviderID: "oa"})
	if !strings.Contains(where, "provider_id") {
		t.Fatalf("where=%q", where)
	}
	if strings.Contains(where, "created_at") {
		t.Fatal("should skip time bounds")
	}
	if len(args) != 2 || args[0] != string(ModalityLM) || args[1] != "oa" {
		t.Fatalf("args=%v", args)
	}
}

func TestBuildWhere_bounded(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(24 * time.Hour)
	where, args := buildWhere(QueryFilters{From: from, To: to, Endpoint: "chat", Modality: ModalityLM})
	if !strings.Contains(where, "created_at") {
		t.Fatal(where)
	}
	if !strings.Contains(where, "modality") {
		t.Fatal(where)
	}
	if len(args) != 4 {
		t.Fatalf("args=%v", args)
	}
}

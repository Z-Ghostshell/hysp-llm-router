package usage

import (
	"testing"
	"time"
)

func TestParseDebugEndpointFilter(t *testing.T) {
	ep, err := ParseDebugEndpointFilter("")
	if err != nil || ep != "" {
		t.Fatalf("empty: %q %v", ep, err)
	}
	ep, err = ParseDebugEndpointFilter("chat")
	if err != nil || ep != "chat" {
		t.Fatalf("chat: %q %v", ep, err)
	}
	_, err = ParseDebugEndpointFilter("bogus")
	if err == nil {
		t.Fatal("expected error for bogus endpoint")
	}
}

func TestBuildDebugWhere_IncludesTimeBounds(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	from, to, err := ParseTimeRange("now-24h", "now", now)
	if err != nil {
		t.Fatal(err)
	}
	where, args := buildDebugWhere(DebugQueryFilters{From: from, To: to})
	if where == "" || len(args) != 2 {
		t.Fatalf("where=%q args=%d", where, len(args))
	}
}

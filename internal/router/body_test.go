package router

import (
	"testing"
)

func TestParseFallbackDuration(t *testing.T) {
	s := "500ms"
	d, ok := ParseFallbackDuration(&s)
	if !ok || d.String() != "500ms" {
		t.Fatalf("got %v %v", d, ok)
	}
	if _, ok := ParseFallbackDuration(nil); ok {
		t.Fatal("expected false")
	}
}

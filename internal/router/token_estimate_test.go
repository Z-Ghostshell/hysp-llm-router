package router

import (
	"testing"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func TestTokenEstimatorMaxTokensPreferred(t *testing.T) {
	e := newTokenEstimator(config.TPMEstimateConfig{})
	est, _ := e.estimate(40, 100) // 40 bytes / 4 = 10 input + 100 output
	if est != 110 {
		t.Fatalf("est=%d want 110", est)
	}
}

func TestTokenEstimatorPenaltyFallback(t *testing.T) {
	e := newTokenEstimator(config.TPMEstimateConfig{PenaltyRatio: 1, BytesPerToken: 8, DefaultOutput: 1})
	est, reason := e.estimate(100, 0)
	// inputEst=100/8=12.5, output=1, total=13.5; penalty=100 > that
	if est < 100 {
		t.Fatalf("penalty should dominate, est=%d reason=%s", est, reason)
	}
	if reason != "no_sample" {
		t.Fatalf("reason=%q", reason)
	}
}

func TestTokenEstimatorEWMAConverges(t *testing.T) {
	e := newTokenEstimator(config.TPMEstimateConfig{MinSamples: 3, EWMAAlpha: 1, DefaultOutput: 10, BytesPerToken: 4})
	for i := 0; i < 5; i++ {
		e.observe(40, 10, 20) // 4 bytes/token, output 20
	}
	est, reason := e.estimate(40, 0)
	if reason != "" {
		t.Fatalf("warmed estimator should not fallback, reason=%s", reason)
	}
	// input 40/4=10 + output EWMA 20 = 30
	if est != 30 {
		t.Fatalf("est=%d want 30", est)
	}
}

func TestExtractMaxOutputTokens(t *testing.T) {
	if n := ExtractMaxOutputTokens([]byte(`{"max_completion_tokens":32,"max_tokens":8}`)); n != 32 {
		t.Fatalf("prefer max_completion_tokens, got %d", n)
	}
	if n := ExtractMaxOutputTokens([]byte(`{"max_output_tokens":64}`)); n != 64 {
		t.Fatalf("got %d", n)
	}
	if n := ExtractMaxOutputTokens([]byte(`{"max_tokens":16}`)); n != 16 {
		t.Fatalf("got %d", n)
	}
	if n := ExtractMaxOutputTokens([]byte(`{}`)); n != 0 {
		t.Fatalf("got %d", n)
	}
}

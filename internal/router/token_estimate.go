package router

import (
	"sync"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

const (
	defaultBytesPerToken = 4.0
	defaultPenaltyRatio  = 1.0
	defaultOutputTokens  = 512
	defaultMinSamples    = 5
	defaultEWMAAlpha     = 0.2
)

type tokenEstimator struct {
	mu            sync.Mutex
	bytesPerToken float64
	outputTokens  float64
	inSamples     int
	outSamples    int
	cfg           config.TPMEstimateConfig
}

func newTokenEstimator(cfg config.TPMEstimateConfig) *tokenEstimator {
	e := &tokenEstimator{cfg: normalizeTPMEstimate(cfg)}
	e.bytesPerToken = e.cfg.BytesPerToken
	e.outputTokens = float64(e.cfg.DefaultOutput)
	return e
}

func normalizeTPMEstimate(cfg config.TPMEstimateConfig) config.TPMEstimateConfig {
	if cfg.BytesPerToken <= 0 {
		cfg.BytesPerToken = defaultBytesPerToken
	}
	if cfg.PenaltyRatio <= 0 {
		cfg.PenaltyRatio = defaultPenaltyRatio
	}
	if cfg.DefaultOutput <= 0 {
		cfg.DefaultOutput = defaultOutputTokens
	}
	if cfg.MinSamples <= 0 {
		cfg.MinSamples = defaultMinSamples
	}
	if cfg.EWMAAlpha <= 0 || cfg.EWMAAlpha > 1 {
		cfg.EWMAAlpha = defaultEWMAAlpha
	}
	return cfg
}

// estimate returns a token need and an optional fallback reason
// ("no_sample" when the EWMA has not warmed up).
func (e *tokenEstimator) estimate(promptBytes int64, maxOut int) (int64, string) {
	if e == nil {
		if promptBytes > 0 {
			return promptBytes, "no_sample"
		}
		return 1, "no_sample"
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	bpt := e.bytesPerToken
	if bpt <= 0 {
		bpt = e.cfg.BytesPerToken
	}
	if bpt <= 0 {
		bpt = defaultBytesPerToken
	}

	inputEst := float64(promptBytes) / bpt
	var outputEst float64
	if maxOut > 0 {
		outputEst = float64(maxOut)
	} else if e.outSamples >= e.cfg.MinSamples {
		outputEst = e.outputTokens
	} else {
		outputEst = float64(e.cfg.DefaultOutput)
	}

	est := inputEst + outputEst
	reason := ""
	if e.inSamples < e.cfg.MinSamples {
		reason = "no_sample"
		penalty := float64(promptBytes) * e.cfg.PenaltyRatio
		if penalty > est {
			est = penalty
		}
	}
	if est < 1 {
		est = 1
	}
	return int64(est), reason
}

func (e *tokenEstimator) observe(promptBytes int64, input, output int) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	alpha := e.cfg.EWMAAlpha
	if alpha <= 0 || alpha > 1 {
		alpha = defaultEWMAAlpha
	}
	if promptBytes > 0 && input > 0 {
		ratio := float64(promptBytes) / float64(input)
		if e.inSamples == 0 {
			e.bytesPerToken = ratio
		} else {
			e.bytesPerToken = alpha*ratio + (1-alpha)*e.bytesPerToken
		}
		e.inSamples++
	}
	if output > 0 {
		o := float64(output)
		if e.outSamples == 0 {
			e.outputTokens = o
		} else {
			e.outputTokens = alpha*o + (1-alpha)*e.outputTokens
		}
		e.outSamples++
	}
}

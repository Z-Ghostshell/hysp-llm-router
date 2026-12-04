package config

import "time"

// EffectiveAllowFallbacks returns whether to try additional accounts and model fallbacks.
func EffectiveAllowFallbacks(m Model, request *bool) bool {
	if request != nil {
		return *request
	}
	if m.AllowFallbacks != nil {
		return *m.AllowFallbacks
	}
	return true
}

// EffectiveFallbackTimeout resolves per-attempt timeout (request overrides model overrides defaults).
func EffectiveFallbackTimeout(cfg *Config, m Model, request time.Duration, requestSet bool) time.Duration {
	if requestSet && request > 0 {
		return request
	}
	if m.FallbackTimeout != nil && *m.FallbackTimeout > 0 {
		return *m.FallbackTimeout
	}
	if cfg.Defaults.FallbackTimeout > 0 {
		return cfg.Defaults.FallbackTimeout
	}
	return 0
}

// EffectiveBreakerCooldown resolves per-account cooldown after 429: account overrides defaults.
func EffectiveBreakerCooldown(cfg *Config, acc AccountEntry) time.Duration {
	if acc.BreakerCooldown > 0 {
		return acc.BreakerCooldown
	}
	if cfg != nil && cfg.Defaults.BreakerCooldown > 0 {
		return cfg.Defaults.BreakerCooldown
	}
	return 30 * time.Second
}

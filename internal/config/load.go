package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// Load reads and parses a YAML config file, applies defaults, and validates.
func Load(path string) (*Config, *Index, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("read config: %w", err)
	}
	var c Config
	if err := yaml.Unmarshal(b, &c); err != nil {
		return nil, nil, fmt.Errorf("yaml: %w", err)
	}
	if c.Server.Listen == "" {
		c.Server.Listen = ":8080"
	}
	if c.Defaults.UpstreamTimeout == 0 {
		c.Defaults.UpstreamTimeout = 120 * time.Second
	}
	if c.Defaults.BreakerCooldown == 0 {
		c.Defaults.BreakerCooldown = 30 * time.Second
	}
	if c.Defaults.RealtimeDialTimeout == 0 {
		c.Defaults.RealtimeDialTimeout = 10 * time.Second
	}
	if c.Defaults.RealtimeMaxDuration == 0 {
		c.Defaults.RealtimeMaxDuration = 30 * time.Minute
	}
	if c.Defaults.RealtimeIdleTimeout == 0 {
		c.Defaults.RealtimeIdleTimeout = 5 * time.Minute
	}
	if c.Defaults.RealtimeMaxMsgSize == 0 {
		c.Defaults.RealtimeMaxMsgSize = 4 << 20 // 4 MB
	}
	if err := validateUsageTracking(&c.UsageTracking); err != nil {
		return nil, nil, err
	}
	if err := validateDatabase(&c); err != nil {
		return nil, nil, err
	}
	if err := validateObservability(&c.Observability); err != nil {
		return nil, nil, err
	}
	if err := validateCluster(&c.Cluster); err != nil {
		return nil, nil, err
	}
	// Merge included voice catalogs before Index() resolves speech_voices_profile
	// references on model rows.
	if err := c.resolveSpeechVoiceProfileFiles(path); err != nil {
		return nil, nil, err
	}
	// Merge the shared provider/quota definitions before Index() resolves
	// providers and quota references.
	if err := c.resolveQuotaDefsFile(path); err != nil {
		return nil, nil, err
	}
	idx, err := c.Index()
	if err != nil {
		return nil, nil, err
	}
	return &c, idx, nil
}

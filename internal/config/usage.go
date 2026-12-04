package config

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/usage"
)

func validateDatabase(c *Config) error {
	if c == nil {
		return nil
	}
	if strings.TrimSpace(c.UsageTracking.DSNEnv) != "" {
		return fmt.Errorf("usage_tracking.dsn_env is removed; set database.dsn_env instead (e.g. HYSP_LLM_ROUTER_DB_DSN)")
	}
	needsDB := c.UsageTracking.Enabled || c.AccountKeys.Enabled || c.UsageTracking.DebugCapture.Enabled
	if !needsDB {
		return nil
	}
	if strings.TrimSpace(c.Database.DSNEnv) == "" {
		return fmt.Errorf("database.dsn_env is required when usage_tracking.enabled, usage_tracking.debug_capture.enabled, or account_keys.enabled is true")
	}
	return nil
}

func validateUsageTracking(u *UsageTracking) error {
	if u == nil {
		return nil
	}
	if u.Enabled {
		mode := strings.ToLower(strings.TrimSpace(u.RawBodyMode))
		if mode == "" {
			u.RawBodyMode = "on_failure"
		} else {
			switch mode {
			case "always", "on_failure", "never":
				u.RawBodyMode = mode
			default:
				return fmt.Errorf("usage_tracking.raw_body_mode: unknown value %q (want always, on_failure, or never)", u.RawBodyMode)
			}
		}
		if u.VideoTasks.PollInterval == 0 {
			u.VideoTasks.PollInterval = 30 * time.Second
		}
		if u.VideoTasks.PollInterval < 0 {
			return fmt.Errorf("usage_tracking.video_tasks.poll_interval must be >= 0")
		}
		if u.VideoTasks.BatchSize == 0 {
			u.VideoTasks.BatchSize = 100
		}
		if u.VideoTasks.BatchSize < 1 || u.VideoTasks.BatchSize > 200 {
			return fmt.Errorf("usage_tracking.video_tasks.batch_size must be 1..200")
		}
		if u.VideoTasks.MaxTrackAge == 0 {
			u.VideoTasks.MaxTrackAge = 24 * time.Hour
		}
		if u.VideoTasks.MaxTrackAge < 0 {
			return fmt.Errorf("usage_tracking.video_tasks.max_track_age must be >= 0")
		}
	}
	if u.DebugCapture.Enabled {
		if u.DebugCapture.MaxBodyBytes == 0 {
			u.DebugCapture.MaxBodyBytes = usage.DefaultDebugMaxBodyBytes
		}
		if u.DebugCapture.MaxBodyBytes < 0 {
			return fmt.Errorf("usage_tracking.debug_capture.max_body_bytes must be >= 0")
		}
		if u.DebugCapture.Retention == 0 {
			u.DebugCapture.Retention = usage.DefaultDebugRetention
		}
		if u.DebugCapture.Retention < 0 {
			return fmt.Errorf("usage_tracking.debug_capture.retention must be >= 0")
		}
	}
	return nil
}

// DatabaseDSN returns the Postgres DSN from the environment when database.dsn_env is set.
func (c *Config) DatabaseDSN() string {
	if c == nil || strings.TrimSpace(c.Database.DSNEnv) == "" {
		return ""
	}
	return strings.TrimSpace(os.Getenv(c.Database.DSNEnv))
}

// NeedsDatabase is true when usage tracking or account keys require Postgres.
func (c *Config) NeedsDatabase() bool {
	if c == nil {
		return false
	}
	return c.UsageTracking.Enabled || c.AccountKeys.Enabled || c.UsageTracking.DebugCapture.Enabled
}

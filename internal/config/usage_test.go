package config

import (
	"testing"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/usage"
)

func TestValidateUsageTracking_VideoTaskDefaults(t *testing.T) {
	u := UsageTracking{Enabled: true}
	if err := validateUsageTracking(&u); err != nil {
		t.Fatal(err)
	}
	if !u.VideoTasks.On() || u.VideoTasks.PollInterval != 30*time.Second || u.VideoTasks.BatchSize != 100 || u.VideoTasks.MaxTrackAge != 24*time.Hour {
		t.Fatalf("defaults %+v", u.VideoTasks)
	}
	off := false
	u.VideoTasks.Enabled = &off
	if u.VideoTasks.On() {
		t.Fatal("explicit false should disable tracking")
	}
}

func TestValidateUsageTracking_RawBodyModeDefault(t *testing.T) {
	u := UsageTracking{Enabled: true}
	if err := validateUsageTracking(&u); err != nil {
		t.Fatal(err)
	}
	if u.RawBodyMode != "on_failure" {
		t.Fatalf("got %q", u.RawBodyMode)
	}
}

func TestValidateUsageTracking_InvalidMode(t *testing.T) {
	u := UsageTracking{Enabled: true, RawBodyMode: "bogus"}
	if err := validateUsageTracking(&u); err == nil {
		t.Fatal("expected error")
	}
}

func TestValidateDatabase_RequiresDSN(t *testing.T) {
	c := &Config{UsageTracking: UsageTracking{Enabled: true}}
	if err := validateDatabase(c); err == nil {
		t.Fatal("expected error")
	}
}

func TestValidateDatabase_RejectsLegacyDSNEnv(t *testing.T) {
	c := &Config{
		UsageTracking: UsageTracking{Enabled: true, DSNEnv: "OLD"},
		Database:      DatabaseConfig{DSNEnv: "HYSP_LLM_ROUTER_DB_DSN"},
	}
	if err := validateDatabase(c); err == nil {
		t.Fatal("expected migration error")
	}
}

func TestValidateUsageTracking_DebugCaptureDefaults(t *testing.T) {
	u := UsageTracking{DebugCapture: DebugCapture{Enabled: true}}
	if err := validateUsageTracking(&u); err != nil {
		t.Fatal(err)
	}
	if u.DebugCapture.MaxBodyBytes != usage.DefaultDebugMaxBodyBytes {
		t.Fatalf("max_body_bytes=%d", u.DebugCapture.MaxBodyBytes)
	}
	if u.DebugCapture.Retention != usage.DefaultDebugRetention {
		t.Fatalf("retention=%v", u.DebugCapture.Retention)
	}
}

func TestValidateDatabase_RequiresDSNForDebugCapture(t *testing.T) {
	c := &Config{UsageTracking: UsageTracking{DebugCapture: DebugCapture{Enabled: true}}}
	if err := validateDatabase(c); err == nil {
		t.Fatal("expected error")
	}
}

func TestNeedsDatabase_DebugCapture(t *testing.T) {
	c := &Config{UsageTracking: UsageTracking{DebugCapture: DebugCapture{Enabled: true}}}
	if !c.NeedsDatabase() {
		t.Fatal("expected NeedsDatabase true")
	}
}

func TestValidateUsageTracking_DebugCaptureNegativeRetention(t *testing.T) {
	u := UsageTracking{DebugCapture: DebugCapture{Enabled: true, Retention: -time.Hour}}
	if err := validateUsageTracking(&u); err == nil {
		t.Fatal("expected error")
	}
}

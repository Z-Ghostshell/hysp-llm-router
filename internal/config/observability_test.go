package config

import (
	"testing"
	"time"
)

func TestQuotaSamplingDefaults(t *testing.T) {
	var q QuotaSampling
	if !q.SamplingEnabled() {
		t.Fatal("quota sampling should be on unless turned off")
	}
	if q.EffectiveInterval() != DefaultQuotaSampleInterval {
		t.Fatalf("interval=%v", q.EffectiveInterval())
	}
	if q.EffectiveRetention() != DefaultQuotaSampleRetention {
		t.Fatalf("retention=%v", q.EffectiveRetention())
	}
	if !q.SkipIdleEnabled() {
		t.Fatal("skip_idle should default to true")
	}
}

func TestQuotaSamplingExplicitOff(t *testing.T) {
	off := false
	q := QuotaSampling{Enabled: &off}
	if q.SamplingEnabled() {
		t.Fatal("expected sampling off")
	}
	// A disabled sampler is never validated, so nonsense values are tolerated.
	o := Observability{QuotaSampling: QuotaSampling{Enabled: &off, Interval: -time.Second}}
	if err := validateObservability(&o); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestQuotaSamplingRetentionZeroKeepsForever(t *testing.T) {
	q := QuotaSampling{Retention: -1}
	if q.EffectiveRetention() != 0 {
		t.Fatalf("retention=%v", q.EffectiveRetention())
	}
}

func TestValidateObservabilityRejectsTooFastInterval(t *testing.T) {
	o := Observability{QuotaSampling: QuotaSampling{Interval: 100 * time.Millisecond}}
	if err := validateObservability(&o); err == nil {
		t.Fatal("expected an error for a sub-second interval")
	}
}

func TestValidateObservabilityRejectsRetentionBelowInterval(t *testing.T) {
	o := Observability{QuotaSampling: QuotaSampling{Interval: time.Minute, Retention: time.Second}}
	if err := validateObservability(&o); err == nil {
		t.Fatal("expected an error for retention shorter than the interval")
	}
}

func TestAlertDefaults(t *testing.T) {
	var a Alerts
	if !a.AlertsEnabled() {
		t.Fatal("alerts should be on unless turned off: the evaluator is the only thing watching the shared quotas")
	}
	if a.EffectiveInterval() != DefaultAlertInterval {
		t.Fatalf("interval=%v", a.EffectiveInterval())
	}
	if a.EffectiveRetention() != DefaultAlertRetention {
		t.Fatalf("retention=%v", a.EffectiveRetention())
	}
	if (Alerts{Retention: -1}).EffectiveRetention() != 0 {
		t.Fatal("a negative retention means keep events forever")
	}
}

func TestValidateAlertsChecksThresholds(t *testing.T) {
	for name, a := range map[string]Alerts{
		"interval too fast":       {Interval: time.Millisecond},
		"negative interval":       {Interval: -time.Second},
		"utilization above one":   {Thresholds: AlertThresholds{QuotaUtilization: 1.5}},
		"negative staleness":      {Thresholds: AlertThresholds{PeerStaleness: -time.Second}},
		"negative queue eta":      {Thresholds: AlertThresholds{QueueETA: -time.Second}},
		"negative retention past": {Retention: -time.Hour},
	} {
		o := Observability{Alerts: a}
		if err := validateObservability(&o); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestValidateAlertsAcceptsAMissingWebhookSecret(t *testing.T) {
	// The webhook is optional by design, so a config that names an env var the
	// cluster has not been given yet must still boot.
	o := Observability{Alerts: Alerts{WebhookURLEnv: "ALERT_HOOK_ABSENT"}}
	if err := validateObservability(&o); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	t.Setenv("ALERT_HOOK_ABSENT", "slack.example.com/hook")
	if err := validateObservability(&o); err == nil {
		t.Fatal("a URL without a scheme would fail silently on every transition; expected an error")
	}
	t.Setenv("ALERT_HOOK_ABSENT", "https://slack.example.com/hook")
	if err := validateObservability(&o); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	cfg := &Config{Observability: o}
	if got := cfg.AlertWebhookURL(); got != "https://slack.example.com/hook" {
		t.Fatalf("webhook url = %q", got)
	}
	if got := (&Config{}).AlertWebhookURL(); got != "" {
		t.Fatalf("unset webhook = %q", got)
	}
}

func TestValidateAlertsSkipsEverythingWhenOff(t *testing.T) {
	off := false
	o := Observability{Alerts: Alerts{Enabled: &off, Interval: -time.Second}}
	if err := validateObservability(&o); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInstanceIDFallsBackToHostname(t *testing.T) {
	c := &Config{}
	if got := c.InstanceID("pod-abc"); got != "pod-abc" {
		t.Fatalf("got %q", got)
	}
	c.Cluster.InstanceID = " vr-prod "
	if got := c.InstanceID("pod-abc"); got != "vr-prod" {
		t.Fatalf("got %q", got)
	}
	if got := (&Config{}).InstanceID(""); got != "unknown" {
		t.Fatalf("got %q", got)
	}
}

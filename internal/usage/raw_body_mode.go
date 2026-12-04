package usage

import (
	"fmt"
	"strings"
)

// RawBodyMode controls when raw_response_body is persisted.
type RawBodyMode int

const (
	RawBodyOnFailure RawBodyMode = iota // default: only when usage_json extraction fails
	RawBodyAlways
	RawBodyNever
)

// ParseRawBodyMode parses a config string (always | on_failure | never).
func ParseRawBodyMode(s string) (RawBodyMode, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "on_failure":
		return RawBodyOnFailure, nil
	case "always":
		return RawBodyAlways, nil
	case "never":
		return RawBodyNever, nil
	default:
		return RawBodyOnFailure, fmt.Errorf("usage_tracking.raw_body_mode: unknown value %q (want always, on_failure, or never)", s)
	}
}

// ShouldBuffer returns whether the tap should buffer the response body for parsing.
func (m RawBodyMode) ShouldBuffer() bool {
	return m != RawBodyNever
}

// ShouldStoreRaw decides whether to attach raw body bytes to a record.
func (m RawBodyMode) ShouldStoreRaw(usageExtracted bool) bool {
	switch m {
	case RawBodyAlways:
		return true
	case RawBodyOnFailure:
		return !usageExtracted
	default:
		return false
	}
}

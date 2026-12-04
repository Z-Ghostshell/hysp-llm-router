package accounts

import (
	"encoding/json"
)

// Limits holds optional per-account or per-key rate limits.
type Limits struct {
	RPM          *int `json:"rpm,omitempty"`
	Concurrent   *int `json:"concurrent,omitempty"`
	TokensPerDay *int `json:"tokens_per_day,omitempty"`
}

// Merge returns key limits overriding account limits where set.
func Merge(account, key *Limits) Limits {
	var out Limits
	if account != nil {
		out = *account
	}
	if key == nil {
		return out
	}
	if key.RPM != nil {
		out.RPM = key.RPM
	}
	if key.Concurrent != nil {
		out.Concurrent = key.Concurrent
	}
	if key.TokensPerDay != nil {
		out.TokensPerDay = key.TokensPerDay
	}
	return out
}

func limitsFromJSON(raw json.RawMessage) *Limits {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var l Limits
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil
	}
	if l.RPM == nil && l.Concurrent == nil && l.TokensPerDay == nil {
		return nil
	}
	return &l
}

func allowlistFromJSON(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil
	}
	return list
}

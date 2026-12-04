package upstream

import (
	"net/url"
	"strings"
)

// URLForLog returns a copy of the outbound request URL suitable for access logs.
// Query values for common secret keys are replaced with "***".
func URLForLog(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed == nil {
		return raw
	}
	if q := parsed.Query(); len(q) > 0 {
		for k := range q {
			if sensitiveQueryKey(k) {
				q.Set(k, "***")
			}
		}
		parsed.RawQuery = q.Encode()
	}
	return parsed.String()
}

func sensitiveQueryKey(k string) bool {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "key", "api-key", "api_key", "access_token", "subscription-key", "token", "secret":
		return true
	default:
		return false
	}
}

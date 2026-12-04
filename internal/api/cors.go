package api

import (
	"net/http"
	"strings"
)

// corsOriginsEffective returns nil to disable CORS middleware, or a non-empty origin list.
// YAML omitted field unmarshals as nil → default allow-all ["*"].
// Explicit cors_origins: [] is a non-nil empty slice → disable CORS.
func corsOriginsEffective(origins []string) []string {
	if origins == nil {
		return []string{"*"}
	}
	if len(origins) == 0 {
		return nil
	}
	return origins
}

func withCORS(origins []string, next http.Handler) http.Handler {
	if len(origins) == 0 {
		return next
	}
	allowAll := false
	allowed := make(map[string]struct{}, len(origins))
	for _, o := range origins {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		if o == "*" {
			allowAll = true
			break
		}
		allowed[o] = struct{}{}
	}
	if !allowAll && len(allowed) == 0 {
		return next
	}
	// LM Studio (Express) uses wildcard ACAO/ACAH and a broad method list on /v1/models — align default allow-all.
	const (
		allowMethodsAll    = "GET, POST, PUT, PATCH, DELETE, OPTIONS, HEAD"
		allowHeadersStrict = "Authorization, Content-Type, x-api-key, X-Route-Affinity, anthropic-version"
	)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			allowedOrigin := allowAll
			if !allowAll {
				_, allowedOrigin = allowed[origin]
			}
			if allowedOrigin {
				if allowAll {
					w.Header().Set("Access-Control-Allow-Origin", "*")
					w.Header().Set("Access-Control-Allow-Headers", "*")
					w.Header().Set("Access-Control-Allow-Methods", allowMethodsAll)
				} else {
					w.Header().Set("Access-Control-Allow-Origin", origin)
					w.Header().Set("Access-Control-Allow-Methods", allowMethodsAll)
					if acrh := strings.TrimSpace(r.Header.Get("Access-Control-Request-Headers")); acrh != "" {
						w.Header().Set("Access-Control-Allow-Headers", mergeAllowHeaders(allowHeadersStrict, acrh))
					} else {
						w.Header().Set("Access-Control-Allow-Headers", allowHeadersStrict)
					}
				}
				w.Header().Set("Access-Control-Max-Age", "86400")
				// HTTPS page → http://localhost (Chrome Private Network Access preflight).
				if strings.EqualFold(r.Header.Get("Access-Control-Request-Private-Network"), "true") {
					w.Header().Set("Access-Control-Allow-Private-Network", "true")
				}
			}
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func mergeAllowHeaders(defaults, requested string) string {
	// De-duplicate header names (case-insensitive) while preserving defaults first.
	seen := make(map[string]struct{})
	var out []string
	for _, part := range strings.Split(defaults, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key := strings.ToLower(part)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, part)
	}
	for _, part := range strings.Split(requested, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key := strings.ToLower(part)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, part)
	}
	return strings.Join(out, ", ")
}

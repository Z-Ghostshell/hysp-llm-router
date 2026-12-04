package accounts

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

var ErrModelNotFound = errors.New("unknown model")

// ModelNotFoundError is the standard client-facing message when a model is unknown or inaccessible.
func ModelNotFoundError(model string) string {
	model = strings.TrimSpace(model)
	if model == "" {
		return "unknown model"
	}
	return fmt.Sprintf("unknown model %q", model)
}

// ModelAllowed returns true when allowlist is empty (all models) or model matches a glob.
func ModelAllowed(allowlist []string, model string) bool {
	if len(allowlist) == 0 {
		return true
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return false
	}
	for _, pattern := range allowlist {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" || pattern == "*" {
			return true
		}
		if ok, _ := filepath.Match(pattern, model); ok {
			return true
		}
	}
	return false
}

// ModelAllowedAll requires the model to pass every non-empty allowlist (account AND key layers).
func ModelAllowedAll(model string, lists ...[]string) bool {
	for _, list := range lists {
		if !ModelAllowed(list, model) {
			return false
		}
	}
	return true
}

// ValidateKeyAllowlistAgainstAccount rejects literal key patterns that fall outside the account allowlist.
// Glob patterns in the key allowlist are not validated (runtime AND checks are the hard guarantee).
func ValidateKeyAllowlistAgainstAccount(accountAllowlist, keyAllowlist []string) error {
	if len(accountAllowlist) == 0 {
		return nil
	}
	for _, pattern := range keyAllowlist {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			continue
		}
		if strings.ContainsAny(pattern, "*?[") {
			continue
		}
		if !ModelAllowed(accountAllowlist, pattern) {
			return fmt.Errorf("%s", ModelNotFoundError(pattern))
		}
	}
	return nil
}

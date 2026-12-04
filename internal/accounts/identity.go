package accounts

import "context"

const LegacyAccountID = "legacy"

type ctxKey int

const identityKey ctxKey = 1

// Identity is the authenticated caller for a business request.
type Identity struct {
	AccountID        string
	KeyID            int64 // 0 for legacy shared key
	AccountAllowlist []string
	KeyAllowlist     []string
	Limits           Limits
	Legacy           bool
	// SubOwner is an optional sub-tenant within the account (e.g. a caller
	// workspace id). It is asserted by trusted first-party callers via header and
	// scopes voice ownership/visibility below the account level. Empty for the
	// portal (one account, no sub-owner) case.
	SubOwner string
}

// WithIdentity stores identity on the context.
func WithIdentity(ctx context.Context, id *Identity) context.Context {
	if id == nil {
		return ctx
	}
	return context.WithValue(ctx, identityKey, id)
}

// IdentityFrom returns the identity from context, or nil.
func IdentityFrom(ctx context.Context) *Identity {
	if ctx == nil {
		return nil
	}
	v, _ := ctx.Value(identityKey).(*Identity)
	return v
}

// LegacyIdentity is the built-in identity for router.api_key_env fallback.
func LegacyIdentity() *Identity {
	return &Identity{
		AccountID: LegacyAccountID,
		KeyID:     0,
		Legacy:    true,
	}
}

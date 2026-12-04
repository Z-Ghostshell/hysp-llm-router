package kvstore

import (
	"context"
	"time"
)

// Store is a generic TTL key-value store with one-time consume semantics.
// A future Redis implementation can map Set to SET EX and ConsumeOnce to GETDEL.
type Store interface {
	// Set writes key=value with the given TTL.
	Set(ctx context.Context, key, value string, ttl time.Duration) error
	// ConsumeOnce atomically reads and deletes key. Returns ok=false when missing or expired.
	ConsumeOnce(ctx context.Context, key string) (value string, ok bool, err error)
}

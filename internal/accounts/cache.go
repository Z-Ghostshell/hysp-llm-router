package accounts

import (
	"context"
	"sync"
	"time"
)

const (
	positiveTTL = 60 * time.Second
	negativeTTL = 10 * time.Second
	cacheSize   = 10000
)

type cacheEntry struct {
	service *ServiceKeyInfo
	admin   *AdminKeyInfo
	neg     bool
	expires time.Time
}

// KeyStore resolves key hashes with an in-memory LRU cache.
type KeyStore struct {
	store *Store
	mu    sync.RWMutex
	items map[string]cacheEntry
	order []string
}

// NewKeyStore wraps a Store with caching.
func NewKeyStore(store *Store) *KeyStore {
	return &KeyStore{
		store: store,
		items: make(map[string]cacheEntry, 256),
		order: make([]string, 0, 256),
	}
}

// LookupService resolves a service key hash.
func (k *KeyStore) LookupService(ctx context.Context, hash string) (*ServiceKeyInfo, error) {
	if ent, ok := k.get(hash); ok {
		if ent.neg {
			return nil, ErrNotFound
		}
		return ent.service, nil
	}
	info, err := k.store.LookupServiceKeyByHash(ctx, hash)
	if err != nil {
		k.put(hash, cacheEntry{neg: true, expires: time.Now().Add(negativeTTL)})
		return nil, err
	}
	if info.ExpiresAt != nil && time.Now().After(*info.ExpiresAt) {
		k.put(hash, cacheEntry{neg: true, expires: time.Now().Add(negativeTTL)})
		return nil, ErrNotFound
	}
	k.put(hash, cacheEntry{service: info, expires: time.Now().Add(positiveTTL)})
	return info, nil
}

// LookupAdmin resolves an admin key hash.
func (k *KeyStore) LookupAdmin(ctx context.Context, hash string) (*AdminKeyInfo, error) {
	if ent, ok := k.get(hash); ok {
		if ent.neg {
			return nil, ErrNotFound
		}
		if ent.admin != nil {
			return ent.admin, nil
		}
	}
	info, err := k.store.LookupAdminKeyByHash(ctx, hash)
	if err != nil {
		k.put(hash, cacheEntry{neg: true, expires: time.Now().Add(negativeTTL)})
		return nil, err
	}
	k.put(hash, cacheEntry{admin: info, expires: time.Now().Add(positiveTTL)})
	return info, nil
}

// Invalidate drops a cache entry (after revoke/rotate).
func (k *KeyStore) Invalidate(hash string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.items, hash)
}

func (k *KeyStore) get(hash string) (cacheEntry, bool) {
	k.mu.RLock()
	ent, ok := k.items[hash]
	k.mu.RUnlock()
	if !ok {
		return cacheEntry{}, false
	}
	if time.Now().After(ent.expires) {
		k.mu.Lock()
		delete(k.items, hash)
		k.mu.Unlock()
		return cacheEntry{}, false
	}
	return ent, true
}

func (k *KeyStore) put(hash string, ent cacheEntry) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, exists := k.items[hash]; !exists {
		k.order = append(k.order, hash)
		if len(k.order) > cacheSize {
			oldest := k.order[0]
			k.order = k.order[1:]
			delete(k.items, oldest)
		}
	}
	k.items[hash] = ent
}

// LastUsedBatcher throttles last_used_at writes.
type LastUsedBatcher struct {
	store *Store
	mu    sync.Mutex
	last  map[int64]time.Time
}

// NewLastUsedBatcher creates a throttled last-used updater.
func NewLastUsedBatcher(store *Store) *LastUsedBatcher {
	return &LastUsedBatcher{store: store, last: make(map[int64]time.Time)}
}

// Touch records usage at most once per minute per key.
func (b *LastUsedBatcher) Touch(ctx context.Context, keyID int64) {
	if keyID <= 0 || b == nil || b.store == nil {
		return
	}
	now := time.Now().UTC()
	b.mu.Lock()
	if t, ok := b.last[keyID]; ok && now.Sub(t) < time.Minute {
		b.mu.Unlock()
		return
	}
	b.last[keyID] = now
	b.mu.Unlock()
	go func() {
		_ = b.store.TouchServiceKeyLastUsed(context.Background(), keyID, now)
	}()
}

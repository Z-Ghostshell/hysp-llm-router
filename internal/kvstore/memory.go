package kvstore

import (
	"context"
	"sync"
	"time"
)

type entry struct {
	value     string
	expiresAt time.Time
}

// MemoryStore is an in-process TTL KV suitable for single-replica deployments.
type MemoryStore struct {
	mu    sync.Mutex
	items map[string]entry
}

// NewMemory returns an empty in-memory Store.
func NewMemory() *MemoryStore {
	return &MemoryStore{items: make(map[string]entry)}
}

// Set stores key=value until now+ttl.
func (s *MemoryStore) Set(_ context.Context, key, value string, ttl time.Duration) error {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeExpiredLocked(now)
	s.items[key] = entry{value: value, expiresAt: now.Add(ttl)}
	return nil
}

// ConsumeOnce returns the value for key and deletes it when still valid.
func (s *MemoryStore) ConsumeOnce(_ context.Context, key string) (string, bool, error) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	ent, exists := s.items[key]
	if !exists || !now.Before(ent.expiresAt) {
		delete(s.items, key)
		return "", false, nil
	}
	delete(s.items, key)
	return ent.value, true, nil
}

func (s *MemoryStore) purgeExpiredLocked(now time.Time) {
	for key, ent := range s.items {
		if !now.Before(ent.expiresAt) {
			delete(s.items, key)
		}
	}
}

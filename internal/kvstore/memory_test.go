package kvstore

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMemoryStore_SetConsumeOnce(t *testing.T) {
	ctx := context.Background()
	s := NewMemory()
	if err := s.Set(ctx, "k1", "acct-a", time.Minute); err != nil {
		t.Fatal(err)
	}
	val, ok, err := s.ConsumeOnce(ctx, "k1")
	if err != nil || !ok || val != "acct-a" {
		t.Fatalf("first consume: val=%q ok=%v err=%v", val, ok, err)
	}
	_, ok, err = s.ConsumeOnce(ctx, "k1")
	if err != nil || ok {
		t.Fatalf("second consume: ok=%v err=%v", ok, err)
	}
}

func TestMemoryStore_ConsumeMissing(t *testing.T) {
	ctx := context.Background()
	s := NewMemory()
	_, ok, err := s.ConsumeOnce(ctx, "missing")
	if err != nil || ok {
		t.Fatalf("missing consume: ok=%v err=%v", ok, err)
	}
}

func TestMemoryStore_Expires(t *testing.T) {
	ctx := context.Background()
	s := NewMemory()
	if err := s.Set(ctx, "k1", "acct-a", 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	_, ok, err := s.ConsumeOnce(ctx, "k1")
	if err != nil || ok {
		t.Fatalf("expired consume: ok=%v err=%v", ok, err)
	}
}

func TestMemoryStore_ConcurrentConsumeOnce(t *testing.T) {
	ctx := context.Background()
	s := NewMemory()
	if err := s.Set(ctx, "k1", "acct-a", time.Minute); err != nil {
		t.Fatal(err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ok, err := s.ConsumeOnce(ctx, "k1")
			if err != nil {
				t.Error(err)
				return
			}
			if ok {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("expected exactly one winner, got %d", wins.Load())
	}
}

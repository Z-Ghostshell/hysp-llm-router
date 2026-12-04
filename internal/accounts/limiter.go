package accounts

import (
	"context"
	"errors"
	"sync"
	"time"
)

var ErrRateLimited = errors.New("rate limit exceeded")

type tokenBucket struct {
	mu       sync.Mutex
	tokens   float64
	capacity float64
	refill   float64 // per second
	last     time.Time
}

func newTokenBucket(rpm int) *tokenBucket {
	if rpm <= 0 {
		return nil
	}
	return &tokenBucket{
		tokens:   float64(rpm),
		capacity: float64(rpm),
		refill:   float64(rpm) / 60.0,
		last:     time.Now(),
	}
}

func (b *tokenBucket) allow() bool {
	if b == nil {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	elapsed := now.Sub(b.last).Seconds()
	b.tokens += elapsed * b.refill
	if b.tokens > b.capacity {
		b.tokens = b.capacity
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

type concurrentGate struct {
	sem chan struct{}
}

func newConcurrentGate(max int) *concurrentGate {
	if max <= 0 {
		return nil
	}
	g := &concurrentGate{sem: make(chan struct{}, max)}
	for i := 0; i < max; i++ {
		g.sem <- struct{}{}
	}
	return g
}

func (g *concurrentGate) acquire(ctx context.Context) error {
	if g == nil {
		return nil
	}
	select {
	case <-g.sem:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *concurrentGate) release() {
	if g == nil {
		return
	}
	select {
	case g.sem <- struct{}{}:
	default:
	}
}

type keyLimiter struct {
	rpm  *tokenBucket
	conc *concurrentGate
}

// Limiter enforces per-key rpm/concurrent and per-account daily token quotas.
type Limiter struct {
	mu          sync.Mutex
	byKey       map[string]*keyLimiter
	tokensToday map[string]int64
	quota       map[string]int
	store       *Store
}

// NewLimiter creates a limiter; store may be nil if token quotas disabled.
func NewLimiter(store *Store) *Limiter {
	return &Limiter{
		byKey:       make(map[string]*keyLimiter),
		tokensToday: make(map[string]int64),
		quota:       make(map[string]int),
		store:       store,
	}
}

// StartQuotaRefresh runs periodic DB aggregation for tokens_per_day.
func (l *Limiter) StartQuotaRefresh(ctx context.Context) {
	if l == nil || l.store == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		l.refreshQuotas(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				l.refreshQuotas(ctx)
			}
		}
	}()
}

func (l *Limiter) refreshQuotas(ctx context.Context) {
	l.mu.Lock()
	accounts := make([]string, 0, len(l.quota))
	for acct := range l.quota {
		accounts = append(accounts, acct)
	}
	l.mu.Unlock()
	for _, acct := range accounts {
		sum, err := l.store.SumAccountTokensToday(ctx, acct)
		if err != nil {
			continue
		}
		l.mu.Lock()
		l.tokensToday[acct] = sum
		l.mu.Unlock()
	}
}

func (l *Limiter) registerQuota(accountID string, limits Limits) {
	if limits.TokensPerDay == nil || *limits.TokensPerDay <= 0 {
		return
	}
	l.mu.Lock()
	l.quota[accountID] = *limits.TokensPerDay
	l.mu.Unlock()
}

func (l *Limiter) keyLimiter(key string, limits Limits) *keyLimiter {
	l.mu.Lock()
	defer l.mu.Unlock()
	kl, ok := l.byKey[key]
	if !ok {
		kl = &keyLimiter{}
		if limits.RPM != nil {
			kl.rpm = newTokenBucket(*limits.RPM)
		}
		if limits.Concurrent != nil {
			kl.conc = newConcurrentGate(*limits.Concurrent)
		}
		l.byKey[key] = kl
	}
	return kl
}

// Acquire checks rpm and concurrent limits; returns release func on success.
func (l *Limiter) Acquire(ctx context.Context, accountID string, keyID int64, limits Limits) (func(), error) {
	if l == nil {
		return func() {}, nil
	}
	l.registerQuota(accountID, limits)
	if limits.TokensPerDay != nil && *limits.TokensPerDay > 0 {
		l.mu.Lock()
		used := l.tokensToday[accountID]
		l.mu.Unlock()
		if used >= int64(*limits.TokensPerDay) {
			return nil, ErrRateLimited
		}
	}
	key := accountID
	if keyID > 0 {
		key = accountID + ":" + itoa(keyID)
	}
	kl := l.keyLimiter(key, limits)
	if !kl.rpm.allow() {
		return nil, ErrRateLimited
	}
	if err := kl.conc.acquire(ctx); err != nil {
		return nil, err
	}
	return func() { kl.conc.release() }, nil
}

// AddTokens increments in-memory daily token counter after a request completes.
func (l *Limiter) AddTokens(accountID string, tokens int) {
	if l == nil || tokens <= 0 {
		return
	}
	l.mu.Lock()
	l.tokensToday[accountID] += int64(tokens)
	l.mu.Unlock()
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	neg := v < 0
	if neg {
		v = -v
	}
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

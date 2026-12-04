package router

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Z-Ghostshell/hysp-llm-router/internal/config"
)

func testGate(t *testing.T, cfg GateConfig) *Gate {
	t.Helper()
	if cfg.Model == "" {
		cfg.Model = "m"
	}
	if cfg.Provider == "" {
		cfg.Provider = "p"
	}
	g := NewGate(cfg)
	t.Cleanup(g.Close)
	return g
}

func waitWaiting(t *testing.T, g *Gate, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for g.Stats().Waiting < n {
		if time.Now().After(deadline) {
			t.Fatalf("waiting never reached %d, got %d", n, g.Stats().Waiting)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestGateNoopWhenZeroConcurrency(t *testing.T) {
	g := testGate(t, GateConfig{})
	ctx := context.Background()
	for i := 0; i < 100; i++ {
		if err := g.Acquire(ctx); err != nil {
			t.Fatalf("no-op gate should never block or error: %v", err)
		}
		g.Release()
	}
}

func TestGateBasicAcquireRelease(t *testing.T) {
	g := testGate(t, GateConfig{MaxConcurrency: 2})
	ctx := context.Background()

	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}

	stats := g.Stats()
	if stats.Active != 2 {
		t.Fatalf("expected 2 active, got %d", stats.Active)
	}

	g.Release()
	g.Release()

	stats = g.Stats()
	if stats.Active != 0 {
		t.Fatalf("expected 0 active after release, got %d", stats.Active)
	}
}

func TestGateQueueFull(t *testing.T) {
	g := testGate(t, GateConfig{MaxConcurrency: 1, QueueCapacity: 2})
	ctx := context.Background()

	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	acquired := make(chan struct{}, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := g.Acquire(ctx); err == nil {
				acquired <- struct{}{}
				g.Release()
			}
		}()
	}
	waitWaiting(t, g, 2)

	err := g.Acquire(ctx)
	if !errors.Is(err, ErrQueueFull) {
		t.Fatalf("expected ErrQueueFull, got %v", err)
	}

	g.Release()
	wg.Wait()
}

func TestGateCtxCancellation(t *testing.T) {
	g := testGate(t, GateConfig{MaxConcurrency: 1, QueueCapacity: 10})
	ctx := context.Background()

	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- g.Acquire(cancelCtx)
	}()
	waitWaiting(t, g, 1)
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Acquire did not unblock after ctx cancellation")
	}

	stats := g.Stats()
	if stats.Waiting != 0 {
		t.Fatalf("expected 0 waiting after cancel, got %d", stats.Waiting)
	}

	g.Release()
}

func TestGateContextDeadline(t *testing.T) {
	g := testGate(t, GateConfig{MaxConcurrency: 1, QueueCapacity: 10})
	ctx := context.Background()

	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}

	deadlineCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	err := g.Acquire(deadlineCtx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}

	g.Release()
}

func TestGateConcurrentStress(t *testing.T) {
	const (
		concurrency = 5
		capacity    = 20
		goroutines  = 50
		workTime    = 5 * time.Millisecond
	)

	g := testGate(t, GateConfig{MaxConcurrency: concurrency, QueueCapacity: capacity})
	ctx := context.Background()

	var (
		wg        sync.WaitGroup
		maxActive atomic.Int64
		rejected  atomic.Int64
	)

	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := g.Acquire(ctx)
			if errors.Is(err, ErrQueueFull) {
				rejected.Add(1)
				return
			}
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			stats := g.Stats()
			for {
				cur := maxActive.Load()
				if int64(stats.Active) <= cur || maxActive.CompareAndSwap(cur, int64(stats.Active)) {
					break
				}
			}
			time.Sleep(workTime)
			g.Release()
		}()
	}

	wg.Wait()

	if maxActive.Load() > concurrency {
		t.Fatalf("active exceeded concurrency limit: max_active=%d concurrency=%d", maxActive.Load(), concurrency)
	}

	stats := g.Stats()
	if stats.Active != 0 || stats.Waiting != 0 {
		t.Fatalf("gate not idle after stress: active=%d waiting=%d", stats.Active, stats.Waiting)
	}
}

func TestGatedBodyReleasesOnClose(t *testing.T) {
	g := testGate(t, GateConfig{MaxConcurrency: 1})
	ctx := context.Background()

	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	if g.Stats().Active != 1 {
		t.Fatal("expected 1 active before gatedBody close")
	}

	body := &gatedBody{ReadCloser: nopCloser{}, gate: g}
	_ = body.Close()

	if g.Stats().Active != 0 {
		t.Fatal("expected 0 active after gatedBody.Close()")
	}
	_ = body.Close()
	if g.Stats().Active != 0 {
		t.Fatal("double-close should not change active count")
	}
}

func TestGate_AccumulatesQueueWaitMs(t *testing.T) {
	g := testGate(t, GateConfig{MaxConcurrency: 1, QueueCapacity: 10})
	rl := &RouteLog{}
	ctx := WithRouteLog(context.Background(), rl)

	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		done <- g.Acquire(ctx)
	}()
	waitWaiting(t, g, 1)
	time.Sleep(25 * time.Millisecond)
	g.Release()

	if err := <-done; err != nil {
		t.Fatal(err)
	}
	g.Release()

	if rl.QueueWaitMs <= 0 {
		t.Fatalf("expected positive queue wait, got %d", rl.QueueWaitMs)
	}
}

func TestGateRPMOnlyNotNoop(t *testing.T) {
	g := testGate(t, GateConfig{MaxRPM: 2, RPMWindow: 200 * time.Millisecond})
	if g.unlimited() {
		t.Fatal("max_rpm-only gate must not be a no-op")
	}
	ctx := context.Background()
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	g.Release()
	if g.Stats().RPMInWindow < 1 {
		t.Fatalf("expected rpm reservation counted, got %+v", g.Stats())
	}
}

func TestGateRPMSlidingWindow(t *testing.T) {
	const window = 200 * time.Millisecond
	g := testGate(t, GateConfig{MaxRPM: 3, RPMWindow: window, QueueCapacity: 10})
	ctx := context.Background()

	start := time.Now()
	for i := 0; i < 3; i++ {
		if err := g.Acquire(ctx); err != nil {
			t.Fatalf("acquire %d: %v", i, err)
		}
		g.Release()
	}
	if elapsed := time.Since(start); elapsed > 80*time.Millisecond {
		t.Fatalf("first 3 acquires should be immediate, took %s", elapsed)
	}

	done := make(chan time.Duration, 1)
	go func() {
		t0 := time.Now()
		if err := g.Acquire(ctx); err != nil {
			t.Errorf("4th acquire: %v", err)
		}
		done <- time.Since(t0)
		g.Release()
	}()

	select {
	case waited := <-done:
		if waited < window-50*time.Millisecond {
			t.Fatalf("4th acquire should wait ~%s, waited %s", window, waited)
		}
	case <-time.After(2 * window):
		t.Fatal("4th acquire timed out")
	}
}

func TestGateRPMQueueFull(t *testing.T) {
	const window = time.Second
	g := testGate(t, GateConfig{MaxRPM: 1, RPMWindow: window, QueueCapacity: 1})
	ctx := context.Background()

	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	g.Release()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = g.Acquire(ctx)
		g.Release()
	}()
	waitWaiting(t, g, 1)

	err := g.Acquire(ctx)
	if !errors.Is(err, ErrQueueFull) {
		t.Fatalf("expected ErrQueueFull while one waiter holds queue slot, got %v", err)
	}
	wg.Wait()
}

func TestGateRPMCancelDoesNotLeak(t *testing.T) {
	const window = 200 * time.Millisecond
	g := testGate(t, GateConfig{MaxRPM: 1, RPMWindow: window, QueueCapacity: 10})
	ctx := context.Background()

	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	g.Release()

	cancelCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- g.Acquire(cancelCtx)
	}()
	waitWaiting(t, g, 1)
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Acquire did not return after cancel")
	}

	start := time.Now()
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	g.Release()
	if elapsed := time.Since(start); elapsed > window+100*time.Millisecond {
		t.Fatalf("canceled waiter leaked quota; waited %s (window=%s)", elapsed, window)
	}
}

func TestGateRPMBurstNoOverCommit(t *testing.T) {
	const (
		limit  = 12
		window = 200 * time.Millisecond
		burst  = 100
	)
	var g *Gate
	var admits []time.Time
	var lastID uint64
	g = testGate(t, GateConfig{
		MaxRPM:        limit,
		RPMWindow:     window,
		QueueCapacity: burst,
		Now: func() time.Time {
			// Record committed admissions under adm.mu before pruning. Caller
			// wakeup and logging delays after Acquire are not admission times.
			for _, e := range g.rpm.entries {
				if e.id > lastID {
					admits = append(admits, e.at)
					lastID = e.id
				}
			}
			return time.Now()
		},
	})
	ctx := context.Background()

	var wg sync.WaitGroup
	wg.Add(burst)
	for i := 0; i < burst; i++ {
		go func() {
			defer wg.Done()
			if err := g.Acquire(ctx); err != nil {
				t.Errorf("acquire: %v", err)
				return
			}
			g.Release()
		}()
	}
	wg.Wait()
	g.adm.mu.Lock()
	g.adm.now() // Capture the final commit if no later clock read observed it.
	g.adm.mu.Unlock()

	if len(admits) != burst {
		t.Fatalf("got %d admits, want %d", len(admits), burst)
	}
	for i, t0 := range admits {
		n := 0
		end := t0.Add(window)
		for _, ts := range admits {
			if !ts.Before(t0) && ts.Before(end) {
				n++
			}
		}
		if n > limit {
			t.Fatalf("sliding window starting at admit %d has %d starts, limit %d", i, n, limit)
		}
	}
}

func TestGateRPMCancelMidQueueNoHole(t *testing.T) {
	const (
		limit  = 2
		window = 150 * time.Millisecond
		queued = 18
	)
	g := testGate(t, GateConfig{MaxRPM: limit, RPMWindow: window, QueueCapacity: 32})
	ctx := context.Background()

	for i := 0; i < limit; i++ {
		if err := g.Acquire(ctx); err != nil {
			t.Fatal(err)
		}
	}

	var admits atomic.Int64
	var wg sync.WaitGroup
	cancels := make([]context.CancelFunc, 0, 10)
	for i := 0; i < queued; i++ {
		wg.Add(1)
		reqCtx := ctx
		if i < 10 {
			var cancel context.CancelFunc
			reqCtx, cancel = context.WithCancel(ctx)
			cancels = append(cancels, cancel)
		}
		go func(c context.Context) {
			defer wg.Done()
			if err := g.Acquire(c); err != nil {
				return
			}
			admits.Add(1)
			g.Release()
		}(reqCtx)
		waitWaiting(t, g, i+1)
	}
	for _, c := range cancels {
		c()
	}
	for i := 0; i < limit; i++ {
		g.Release()
	}
	wg.Wait()

	if got := admits.Load(); got != 8 {
		t.Fatalf("expected 8 admits after canceling 10 of 18 waiters, got %d", got)
	}
}

func TestGateFIFOOrder(t *testing.T) {
	const window = 80 * time.Millisecond
	g := testGate(t, GateConfig{MaxRPM: 1, RPMWindow: window, QueueCapacity: 10})
	ctx := context.Background()

	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}

	const n = 5
	order := make(chan int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if err := g.Acquire(ctx); err != nil {
				t.Errorf("acquire %d: %v", id, err)
				return
			}
			order <- id
			g.Release()
		}(i)
		waitWaiting(t, g, i+1)
	}
	g.Release()
	wg.Wait()
	close(order)

	var got []int
	for id := range order {
		got = append(got, id)
	}
	for i, id := range got {
		if id != i {
			t.Fatalf("FIFO violated: got %v", got)
		}
	}
}

func TestGateRPMWithConcurrencyThroughput(t *testing.T) {
	const window = 250 * time.Millisecond
	g := testGate(t, GateConfig{MaxConcurrency: 4, MaxRPM: 12, RPMWindow: window, QueueCapacity: 20})
	ctx := context.Background()

	var wg sync.WaitGroup
	start := time.Now()
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := g.Acquire(ctx); err != nil {
				t.Errorf("acquire: %v", err)
				return
			}
			g.Release()
		}()
	}
	wg.Wait()
	if elapsed := time.Since(start); elapsed > window-30*time.Millisecond {
		t.Fatalf("12 acquires with max_rpm=12 should fit in one window, took %s", elapsed)
	}
}

func TestGateReleaseWakesWaiter(t *testing.T) {
	g := testGate(t, GateConfig{MaxConcurrency: 1, QueueCapacity: 5})
	ctx := context.Background()
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		if err := g.Acquire(ctx); err != nil {
			t.Errorf("acquire: %v", err)
		}
		close(done)
		g.Release()
	}()
	waitWaiting(t, g, 1)
	g.Release()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Release did not wake waiter")
	}
}

func TestGateCloseUnblocksWaiters(t *testing.T) {
	g := NewGate(GateConfig{MaxConcurrency: 1, QueueCapacity: 10, Model: "m", Provider: "p"})
	ctx := context.Background()
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		done <- g.Acquire(ctx)
	}()
	waitWaiting(t, g, 1)
	g.Close()

	select {
	case err := <-done:
		if !errors.Is(err, ErrShuttingDown) {
			t.Fatalf("expected ErrShuttingDown, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not unblock waiter")
	}
	g.Release()
}

func TestGateHeadCancelAdvancesQueue(t *testing.T) {
	g := testGate(t, GateConfig{MaxConcurrency: 1, QueueCapacity: 10})
	ctx := context.Background()
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}

	headCtx, cancelHead := context.WithCancel(ctx)
	headDone := make(chan error, 1)
	go func() { headDone <- g.Acquire(headCtx) }()
	waitWaiting(t, g, 1)

	secondDone := make(chan error, 1)
	go func() { secondDone <- g.Acquire(ctx) }()
	waitWaiting(t, g, 2)

	cancelHead()
	select {
	case err := <-headDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("head: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("head did not cancel")
	}

	g.Release()
	select {
	case err := <-secondDone:
		if err != nil {
			t.Fatalf("second waiter should admit after head cancel: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("queue did not advance after head cancel")
	}
	g.Release()
}

func TestGateTPMOnlyNotNoop(t *testing.T) {
	g := testGate(t, GateConfig{MaxTPM: 100, TPMWindow: time.Second, Estimator: newTokenEstimator(config.TPMEstimateConfig{})})
	if g.unlimited() {
		t.Fatal("max_tpm-only gate must not be a no-op")
	}
}

func TestGateTPMAndRPMTakeMaxWait(t *testing.T) {
	const window = 150 * time.Millisecond
	est := newTokenEstimator(config.TPMEstimateConfig{})
	g := testGate(t, GateConfig{
		MaxRPM:        100,
		RPMWindow:     window,
		MaxTPM:        50,
		TPMWindow:     window,
		Estimator:     est,
		QueueCapacity: 10,
	})
	rl := &RouteLog{EstimatedTokens: 40}
	ctx := WithRouteLog(context.Background(), rl)

	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	g.Release()

	// Second request of 40 tokens exceeds remaining 10 in the TPM window.
	t0 := time.Now()
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	g.Release()
	if waited := time.Since(t0); waited < window-40*time.Millisecond {
		t.Fatalf("expected TPM wait ~%s, got %s", window, waited)
	}
}

func TestGateNeedExceedsLimitClamps(t *testing.T) {
	const window = 120 * time.Millisecond
	g := testGate(t, GateConfig{MaxTPM: 10, TPMWindow: window, QueueCapacity: 5})
	rl := &RouteLog{EstimatedTokens: 10_000}
	ctx := WithRouteLog(context.Background(), rl)

	start := time.Now()
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	g.Release()
	if time.Since(start) > 50*time.Millisecond {
		t.Fatal("first oversized request should admit immediately (clamped to one window)")
	}

	t0 := time.Now()
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	g.Release()
	if waited := time.Since(t0); waited < window-40*time.Millisecond {
		t.Fatalf("second oversized request should wait one window, got %s", waited)
	}
}

func TestGateAdjustTPMFreesQuota(t *testing.T) {
	const window = time.Second
	g := testGate(t, GateConfig{MaxTPM: 100, TPMWindow: window, QueueCapacity: 5})
	rl := &RouteLog{EstimatedTokens: 90}
	ctx := WithRouteLog(context.Background(), rl)
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	if rl.tpmID == 0 {
		t.Fatal("expected tpm ticket id")
	}
	g.adjustTPM(rl.tpmID, 10)
	g.Release()

	rl2 := &RouteLog{EstimatedTokens: 50}
	ctx2 := WithRouteLog(context.Background(), rl2)
	start := time.Now()
	if err := g.Acquire(ctx2); err != nil {
		t.Fatal(err)
	}
	g.Release()
	if time.Since(start) > 50*time.Millisecond {
		t.Fatal("adjust down should free quota for the next request")
	}
}

func TestGateWithoutLimitsCountsAndNeverBlocks(t *testing.T) {
	g := testGate(t, GateConfig{})
	if !g.unlimited() {
		t.Fatal("a gate with no limits should throttle nothing")
	}
	ctx := context.Background()
	start := time.Now()
	for i := 0; i < 50; i++ {
		if err := g.Acquire(ctx); err != nil {
			t.Fatalf("acquire %d: %v", i, err)
		}
		g.Release()
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("the unlimited fast path should not queue, took %s", elapsed)
	}
	st := g.Stats()
	if st.RPMInWindow != 50 {
		t.Fatalf("expected 50 requests counted, got %d", st.RPMInWindow)
	}
	if st.MaxRPM != 0 || st.MaxTPM != 0 || st.MaxConcurrency != 0 {
		t.Fatalf("expected no limits reported, got %+v", st)
	}
	if st.Waiting != 0 || st.ETASeconds != 0 {
		t.Fatalf("expected nobody waiting, got %+v", st)
	}
}

func TestGateWithoutTPMLimitCountsActualTokens(t *testing.T) {
	g := testGate(t, GateConfig{})
	rl := &RouteLog{PromptBytes: 4000}
	ctx := WithRouteLog(context.Background(), rl)
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	if rl.EstimatedTokens != 0 {
		t.Fatalf("an unlimited TPM window should not estimate, got %d", rl.EstimatedTokens)
	}
	if g.Stats().TPMInWindow != 0 {
		t.Fatalf("expected nothing reserved before the response, got %d", g.Stats().TPMInWindow)
	}
	if rl.tpmID == 0 {
		t.Fatal("expected a tpm ticket so the actual token count can be recorded")
	}
	g.adjustTPM(rl.tpmID, 1234)
	if got := g.Stats().TPMInWindow; got != 1234 {
		t.Fatalf("expected the reported token count in the window, got %d", got)
	}
}

func TestGateRPMLimitedTPMUnlimitedDoesNotEstimate(t *testing.T) {
	g := testGate(t, GateConfig{MaxRPM: 10, RPMWindow: time.Second, QueueCapacity: 5})
	rl := &RouteLog{PromptBytes: 8000}
	ctx := WithRouteLog(context.Background(), rl)
	if err := g.Acquire(ctx); err != nil {
		t.Fatal(err)
	}
	g.Release()
	if rl.EstimatedTokens != 0 {
		t.Fatalf("no TPM ceiling means no look-ahead estimate, got %d", rl.EstimatedTokens)
	}
	st := g.Stats()
	if st.RPMInWindow != 1 {
		t.Fatalf("expected the request counted against RPM, got %d", st.RPMInWindow)
	}
	if st.TPMInWindow != 0 {
		t.Fatalf("expected no tokens reserved, got %d", st.TPMInWindow)
	}
}

// nopCloser is a minimal io.ReadCloser for tests.
type nopCloser struct{}

func (nopCloser) Read(p []byte) (int, error) { return 0, nil }
func (nopCloser) Close() error               { return nil }

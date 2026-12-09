package leadweb

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRateLimiterAcquireExitsImmediatelyWhenBreakerAlreadyTripped(t *testing.T) {
	rl := NewRateLimiter()
	for range breakerThreshold {
		rl.ReportFailure("tripped.example")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	start := time.Now()
	err := rl.Acquire(ctx, "tripped.example")
	elapsed := time.Since(start)

	if !errors.Is(err, ErrCircuitBreakerTripped) {
		t.Fatalf("err = %v, want ErrCircuitBreakerTripped", err)
	}
	if elapsed >= 500*time.Millisecond {
		t.Fatalf("Acquire waited %v despite tripped breaker", elapsed)
	}
}

func TestRateLimiterConcurrentWaitersExitPromptlyWhenBreakerTrips(t *testing.T) {
	rl := NewRateLimiter()
	const domain = "slow.example"

	// Drain initial burst tokens so subsequent concurrent callers must wait.
	for range defaultRPM {
		if !rl.TryAcquire(domain) {
			t.Fatalf("expected initial burst token on %s", domain)
		}
	}

	const waiters = 4
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	errs := make(chan error, waiters)
	var wg sync.WaitGroup
	start := time.Now()
	for range waiters {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- rl.Acquire(ctx, domain)
		}()
	}

	// Wait until at least one waiter is registered on the bucket's trip channel.
	deadline := time.Now().Add(time.Second)
	for {
		rl.mu.Lock()
		b := rl.buckets[domain]
		waiting := b != nil && b.tripCh != nil
		rl.mu.Unlock()
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for Acquire goroutines to enter wait state")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Another concurrent goroutine trips the breaker via consecutive failures.
	go func() {
		for range breakerThreshold {
			rl.ReportFailure(domain)
		}
	}()

	wg.Wait()
	elapsed := time.Since(start)
	close(errs)

	for err := range errs {
		if !errors.Is(err, ErrCircuitBreakerTripped) {
			t.Fatalf("waiting Acquire returned %v, want ErrCircuitBreakerTripped", err)
		}
	}
	if elapsed >= time.Second {
		t.Fatalf("concurrent waiters took %v to exit after breaker tripped", elapsed)
	}
}

func TestRateLimiterAcquireHonorsContextCancellationAndDeadlines(t *testing.T) {
	t.Run("cancelled_before_call_even_with_available_tokens", func(t *testing.T) {
		rl := NewRateLimiter()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := rl.Acquire(ctx, "fresh.example")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	})

	t.Run("cancelled_mid_wait", func(t *testing.T) {
		rl := NewRateLimiter()
		const domain = "linkedin.com"
		for range 2 {
			if err := rl.Acquire(context.Background(), domain); err != nil {
				t.Fatal(err)
			}
		}

		ctx, cancel := context.WithCancel(context.Background())
		start := time.Now()
		go func() {
			time.Sleep(30 * time.Millisecond)
			cancel()
		}()

		err := rl.Acquire(ctx, domain)
		elapsed := time.Since(start)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if elapsed >= 500*time.Millisecond {
			t.Fatalf("Acquire took %v to honor cancellation", elapsed)
		}
	})
}

func TestRateLimiterNormalRateLimitingAndBreakerRecovery(t *testing.T) {
	var now atomic.Int64
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	now.Store(t0.UnixNano())

	rl := NewRateLimiter()
	rl.now = func() time.Time { return time.Unix(0, now.Load()) }
	const domain = "steady.example"

	// Drain all initial tokens.
	for range defaultRPM {
		if !rl.TryAcquire(domain) {
			t.Fatalf("expected burst token")
		}
	}
	if rl.TryAcquire(domain) {
		t.Fatal("bucket should be empty after draining all tokens")
	}

	// Normal rate limiting: advancing clock by 6s (10 RPM) refills one token and Acquire succeeds.
	now.Add(int64(6 * time.Second))
	if err := rl.Acquire(context.Background(), domain); err != nil {
		t.Fatalf("Acquire after refill interval failed: %v", err)
	}

	// Trip the breaker and verify immediate rejection until recovery window passes.
	for range breakerThreshold {
		rl.ReportFailure(domain)
	}
	if err := rl.Acquire(context.Background(), domain); !errors.Is(err, ErrCircuitBreakerTripped) {
		t.Fatalf("expected ErrCircuitBreakerTripped, got %v", err)
	}

	// Advance clock past breakerRecovery + refill time: domain recovers cleanly.
	now.Add(int64(breakerRecovery + time.Second))
	if err := rl.Acquire(context.Background(), domain); err != nil {
		t.Fatalf("Acquire after breaker recovery failed: %v", err)
	}
}

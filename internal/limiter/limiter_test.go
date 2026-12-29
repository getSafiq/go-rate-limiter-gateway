package limiter

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTokenBucketBurstAndRefill(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	tb := newTokenBucketWithClock(2, 3, time.Minute, func() time.Time { return now })
	defer tb.Close()

	for i := 0; i < 3; i++ {
		d := tb.Allow("client-a")
		if !d.Allowed {
			t.Fatalf("expected request %d to be allowed", i+1)
		}
	}

	d := tb.Allow("client-a")
	if d.Allowed {
		t.Fatalf("expected 4th request to be rate-limited")
	}
	if d.RetryAfter <= 0 {
		t.Fatalf("expected positive retry_after, got %v", d.RetryAfter)
	}

	// Other key is unaffected.
	if !tb.Allow("client-b").Allowed {
		t.Fatalf("expected separate key client-b to be allowed")
	}

	// Advance 1 second -> 2 tokens refilled.
	now = now.Add(time.Second)
	if !tb.Allow("client-a").Allowed || !tb.Allow("client-a").Allowed {
		t.Fatalf("expected 2 refilled tokens after 1s")
	}
	if tb.Allow("client-a").Allowed {
		t.Fatalf("expected bucket to be empty again")
	}
}

func TestTokenBucketConcurrency(t *testing.T) {
	tb := NewTokenBucket(1000, 50, time.Minute)
	defer tb.Close()

	var allowed atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if tb.Allow("hot-key").Allowed {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()

	if allowed.Load() < 50 {
		t.Fatalf("expected at least burst (50) requests allowed, got %d", allowed.Load())
	}
}

func TestSlidingWindowRollover(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	sw := newSlidingWindowWithClock(4, 10*time.Second, time.Minute, func() time.Time { return now })
	defer sw.Close()

	for i := 0; i < 4; i++ {
		if !sw.Allow("user-1").Allowed {
			t.Fatalf("expected request %d to be allowed", i+1)
		}
	}
	if sw.Allow("user-1").Allowed {
		t.Fatalf("expected 5th request in window to be rejected")
	}

	// Halfway into the next window: previous weight is 0.5 -> 4*0.5 = 2 estimated -> 2 more allowed.
	now = now.Add(15 * time.Second)
	if !sw.Allow("user-1").Allowed || !sw.Allow("user-1").Allowed {
		t.Fatalf("expected 2 requests allowed halfway into next window")
	}
	if sw.Allow("user-1").Allowed {
		t.Fatalf("expected 3rd request halfway into next window to be rejected")
	}

	// Two windows later: fully reset.
	now = now.Add(25 * time.Second)
	for i := 0; i < 4; i++ {
		if !sw.Allow("user-1").Allowed {
			t.Fatalf("expected full quota after idle windows, failed on %d", i+1)
		}
	}
}

func TestEviction(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	tb := newTokenBucketWithClock(10, 10, 10*time.Second, func() time.Time { return now })
	defer tb.Close()

	tb.Allow("ephemeral")
	now = now.Add(15 * time.Second)
	tb.evictStale()

	tb.mu.Lock()
	defer tb.mu.Unlock()
	if len(tb.entries) != 0 {
		t.Fatalf("expected stale entry to be evicted, found %d", len(tb.entries))
	}
}

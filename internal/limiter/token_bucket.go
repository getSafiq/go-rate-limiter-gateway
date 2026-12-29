package limiter

import (
	"math"
	"sync"
	"time"
)

type bucketEntry struct {
	tokens     float64
	lastRefill time.Time
	lastSeen   time.Time
}

// TokenBucket implements a thread-safe per-key token bucket rate limiter
// with periodic eviction of idle keys.
type TokenBucket struct {
	mu      sync.Mutex
	rate    float64 // tokens per second
	burst   int
	ttl     time.Duration
	now     func() time.Time
	entries map[string]*bucketEntry
	stopCh  chan struct{}
	once    sync.Once
}

// NewTokenBucket creates a TokenBucket limiter.
// rate is tokens added per second; burst is maximum bucket capacity.
func NewTokenBucket(rate float64, burst int, ttl time.Duration) *TokenBucket {
	return newTokenBucketWithClock(rate, burst, ttl, time.Now)
}

func newTokenBucketWithClock(rate float64, burst int, ttl time.Duration, clock func() time.Time) *TokenBucket {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	tb := &TokenBucket{
		rate:    rate,
		burst:   burst,
		ttl:     ttl,
		now:     clock,
		entries: make(map[string]*bucketEntry),
		stopCh:  make(chan struct{}),
	}
	go tb.cleanupLoop()
	return tb
}

// Allow consumes one token for key if available.
func (tb *TokenBucket) Allow(key string) Decision {
	tb.mu.Lock()
	defer tb.mu.Unlock()

	now := tb.now()
	e, ok := tb.entries[key]
	if !ok {
		e = &bucketEntry{
			tokens:     float64(tb.burst),
			lastRefill: now,
			lastSeen:   now,
		}
		tb.entries[key] = e
	}

	elapsed := now.Sub(e.lastRefill).Seconds()
	if elapsed > 0 {
		e.tokens = math.Min(float64(tb.burst), e.tokens+elapsed*tb.rate)
		e.lastRefill = now
	}
	e.lastSeen = now

	if e.tokens >= 1.0 {
		e.tokens -= 1.0
		remaining := int(math.Floor(e.tokens))
		secondsToFull := (float64(tb.burst) - e.tokens) / tb.rate
		resetAt := now.Add(time.Duration(secondsToFull * float64(time.Second)))
		return Decision{
			Allowed:   true,
			Limit:     tb.burst,
			Remaining: remaining,
			ResetAt:   resetAt,
		}
	}

	deficit := 1.0 - e.tokens
	retryAfter := time.Duration(math.Ceil((deficit / tb.rate) * float64(time.Second)))
	if retryAfter < time.Millisecond {
		retryAfter = time.Millisecond
	}
	return Decision{
		Allowed:    false,
		Limit:      tb.burst,
		Remaining:  0,
		ResetAt:    now.Add(retryAfter),
		RetryAfter: retryAfter,
	}
}

// Close stops the background eviction goroutine.
func (tb *TokenBucket) Close() {
	tb.once.Do(func() {
		close(tb.stopCh)
	})
}

func (tb *TokenBucket) cleanupLoop() {
	interval := tb.ttl / 2
	if interval < 100*time.Millisecond {
		interval = 100 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-tb.stopCh:
			return
		case <-ticker.C:
			tb.evictStale()
		}
	}
}

func (tb *TokenBucket) evictStale() {
	tb.mu.Lock()
	defer tb.mu.Unlock()
	cutoff := tb.now().Add(-tb.ttl)
	for k, e := range tb.entries {
		if e.lastSeen.Before(cutoff) {
			delete(tb.entries, k)
		}
	}
}

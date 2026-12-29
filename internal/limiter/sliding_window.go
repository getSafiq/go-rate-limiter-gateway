package limiter

import (
	"math"
	"sync"
	"time"
)

type windowEntry struct {
	prevCount   int
	currCount   int
	windowStart time.Time
	lastSeen    time.Time
}

// SlidingWindow implements a thread-safe per-key sliding window counter rate limiter.
// It approximates a rolling window in O(1) memory per key by weighting the previous
// fixed window against the elapsed fraction of the current window.
type SlidingWindow struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	ttl     time.Duration
	now     func() time.Time
	entries map[string]*windowEntry
	stopCh  chan struct{}
	once    sync.Once
}

// NewSlidingWindow creates a SlidingWindow limiter allowing up to limit requests per window.
func NewSlidingWindow(limit int, window, ttl time.Duration) *SlidingWindow {
	return newSlidingWindowWithClock(limit, window, ttl, time.Now)
}

func newSlidingWindowWithClock(limit int, window, ttl time.Duration, clock func() time.Time) *SlidingWindow {
	if ttl <= 0 {
		ttl = window * 3
		if ttl < time.Minute {
			ttl = time.Minute
		}
	}
	sw := &SlidingWindow{
		limit:   limit,
		window:  window,
		ttl:     ttl,
		now:     clock,
		entries: make(map[string]*windowEntry),
		stopCh:  make(chan struct{}),
	}
	go sw.cleanupLoop()
	return sw
}

// Allow checks and records a request for key.
func (sw *SlidingWindow) Allow(key string) Decision {
	sw.mu.Lock()
	defer sw.mu.Unlock()

	now := sw.now()
	winStart := now.Truncate(sw.window)

	e, ok := sw.entries[key]
	if !ok {
		e = &windowEntry{
			windowStart: winStart,
			lastSeen:    now,
		}
		sw.entries[key] = e
	}

	if winStart.After(e.windowStart) {
		windowsElapsed := int(winStart.Sub(e.windowStart) / sw.window)
		if windowsElapsed == 1 {
			e.prevCount = e.currCount
		} else {
			e.prevCount = 0
		}
		e.currCount = 0
		e.windowStart = winStart
	}
	e.lastSeen = now

	elapsed := now.Sub(e.windowStart)
	prevWeight := 1.0 - float64(elapsed)/float64(sw.window)
	if prevWeight < 0 {
		prevWeight = 0
	}
	estimated := float64(e.prevCount)*prevWeight + float64(e.currCount)
	resetAt := e.windowStart.Add(sw.window)

	if estimated+1.0 <= float64(sw.limit) {
		e.currCount++
		remaining := int(math.Floor(float64(sw.limit) - (estimated + 1.0)))
		if remaining < 0 {
			remaining = 0
		}
		return Decision{
			Allowed:   true,
			Limit:     sw.limit,
			Remaining: remaining,
			ResetAt:   resetAt,
		}
	}

	retryAfter := resetAt.Sub(now)
	if retryAfter < time.Millisecond {
		retryAfter = time.Millisecond
	}
	return Decision{
		Allowed:    false,
		Limit:      sw.limit,
		Remaining:  0,
		ResetAt:    resetAt,
		RetryAfter: retryAfter,
	}
}

// Close stops the background eviction goroutine.
func (sw *SlidingWindow) Close() {
	sw.once.Do(func() {
		close(sw.stopCh)
	})
}

func (sw *SlidingWindow) cleanupLoop() {
	interval := sw.ttl / 2
	if interval < 100*time.Millisecond {
		interval = 100 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-sw.stopCh:
			return
		case <-ticker.C:
			sw.evictStale()
		}
	}
}

func (sw *SlidingWindow) evictStale() {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	cutoff := sw.now().Add(-sw.ttl)
	for k, e := range sw.entries {
		if e.lastSeen.Before(cutoff) {
			delete(sw.entries, k)
		}
	}
}

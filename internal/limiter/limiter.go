package limiter

import "time"

// Decision describes the outcome of a rate-limit evaluation.
type Decision struct {
	Allowed    bool
	Limit      int
	Remaining  int
	ResetAt    time.Time
	RetryAfter time.Duration
}

// Limiter evaluates whether a request identified by key is permitted.
type Limiter interface {
	Allow(key string) Decision
	Close()
}

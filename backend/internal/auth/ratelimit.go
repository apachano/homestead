package auth

import (
	"sync"
	"time"
)

const maxTrackedClients = 10000

// Limiter applies a thread-safe per-key sliding-window rate limit.
type Limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	now    func() time.Time
	hits   map[string][]time.Time
}

// NewLimiter returns a sliding-window limiter allowing max requests per window per key.
func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{
		max:    max,
		window: window,
		now:    time.Now,
		hits:   make(map[string][]time.Time),
	}
}

// Allow records an attempt for key and returns (true, 0) if permitted or (false, retryAfter) if throttled.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	if key == "" {
		key = "unknown"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-l.window)
	if len(l.hits) >= maxTrackedClients {
		l.pruneLocked(cutoff)
		if _, exists := l.hits[key]; !exists && len(l.hits) >= maxTrackedClients {
			return false, l.window
		}
	}
	existing := pruneTimestamps(l.hits[key], cutoff)
	if len(existing) >= l.max {
		l.hits[key] = existing
		retry := existing[0].Add(l.window).Sub(now)
		if retry < time.Second {
			retry = time.Second
		}
		return false, retry
	}
	l.hits[key] = append(existing, now)
	return true, 0
}

func (l *Limiter) pruneLocked(cutoff time.Time) {
	for key, stamps := range l.hits {
		kept := pruneTimestamps(stamps, cutoff)
		if len(kept) == 0 {
			delete(l.hits, key)
		} else {
			l.hits[key] = kept
		}
	}
}

func pruneTimestamps(stamps []time.Time, cutoff time.Time) []time.Time {
	kept := stamps[:0]
	for _, ts := range stamps {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	return kept
}

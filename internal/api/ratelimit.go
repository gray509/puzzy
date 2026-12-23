package api

import (
	"sync"
	"time"
)

// limiter is a per-key sliding-window rate limiter, single-node
// in-memory by design (the platform spec's phase-1 deployment). Wordle
// needs ~30 guesses/min/user (WORDLE_SPEC §6, step 8): six guesses per
// game makes brute force pointless, the limit just keeps bots polite.
type limiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

func newLimiter() *limiter {
	return &limiter{hits: make(map[string][]time.Time)}
}

// Allow records a hit for key unless the window already holds max hits.
func (l *limiter) Allow(key string, now time.Time, max int, window time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	cutoff := now.Add(-window)
	hits := l.hits[key]
	kept := hits[:0]
	for _, h := range hits {
		if h.After(cutoff) {
			kept = append(kept, h)
		}
	}
	if len(kept) >= max {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)
	return true
}

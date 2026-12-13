package security

import (
	"sync"
	"time"
)

const defaultRateLimiterMaxEntries = 10000

// RateLimiter implements a thread-safe, memory-bounded per-key sliding-window rate limiter.
type RateLimiter struct {
	mu         sync.Mutex
	limit      int
	window     time.Duration
	maxEntries int
	nowFn      func() time.Time
	entries    map[string][]time.Time
	ops        int
}

// NewRateLimiter creates a limiter allowing up to limit requests per key within window.
func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	return NewRateLimiterWithMaxEntries(limit, window, defaultRateLimiterMaxEntries)
}

// NewRateLimiterWithMaxEntries creates a rate limiter bounded to at most maxEntries distinct keys.
func NewRateLimiterWithMaxEntries(limit int, window time.Duration, maxEntries int) *RateLimiter {
	if maxEntries <= 0 {
		maxEntries = defaultRateLimiterMaxEntries
	}
	return &RateLimiter{
		limit:      limit,
		window:     window,
		maxEntries: maxEntries,
		nowFn:      time.Now,
		entries:    make(map[string][]time.Time),
	}
}

// Allow checks whether key may proceed. If denied, retryAfter indicates when the next slot opens.
func (r *RateLimiter) Allow(key string) (allowed bool, retryAfter time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()

	now := r.nowFn()
	cutoff := now.Add(-r.window)

	timestamps, exists := r.entries[key]
	kept := timestamps[:0]
	for _, ts := range timestamps {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}

	if len(kept) >= r.limit {
		r.entries[key] = kept
		oldest := kept[0]
		wait := oldest.Add(r.window).Sub(now)
		if wait < time.Second {
			wait = time.Second
		}
		return false, wait
	}

	if !exists && len(r.entries) >= r.maxEntries {
		r.evictExpiredLocked(cutoff)
		if len(r.entries) >= r.maxEntries {
			r.evictOldestLocked()
		}
	}

	kept = append(kept, now)
	r.entries[key] = kept

	// Periodic lightweight cleanup to discard expired buckets.
	r.ops++
	if r.ops%256 == 0 {
		r.evictExpiredLocked(cutoff)
	}

	return true, 0
}

// Len returns the number of currently tracked keys.
func (r *RateLimiter) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}

func (r *RateLimiter) evictExpiredLocked(cutoff time.Time) {
	for k, list := range r.entries {
		if len(list) == 0 || !list[len(list)-1].After(cutoff) {
			delete(r.entries, k)
		}
	}
}

func (r *RateLimiter) evictOldestLocked() {
	var (
		oldestKey string
		oldestTS  time.Time
		found     bool
	)
	for k, list := range r.entries {
		if len(list) == 0 {
			delete(r.entries, k)
			return
		}
		last := list[len(list)-1]
		if !found || last.Before(oldestTS) {
			oldestKey = k
			oldestTS = last
			found = true
		}
	}
	if found {
		delete(r.entries, oldestKey)
	}
}

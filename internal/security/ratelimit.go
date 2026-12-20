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
	if limit < 1 {
		limit = 1
	}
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

	limit := r.limit
	if limit < 1 {
		limit = 1
	}

	now := r.nowFn()
	cutoff := now.Add(-r.window)

	timestamps, exists := r.entries[key]
	kept := timestamps[:0]
	for _, ts := range timestamps {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}

	if len(kept) >= limit {
		r.entries[key] = kept
		wait := r.window
		if len(kept) > 0 {
			oldest := kept[0]
			wait = oldest.Add(r.window).Sub(now)
		}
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
	limit := r.limit
	if limit < 1 {
		limit = 1
	}
	var (
		oldestUnblockedKey string
		oldestUnblockedTS  time.Time
		foundUnblocked     bool

		oldestBlockedKey string
		oldestBlockedTS  time.Time
		foundBlocked     bool
	)
	for k, list := range r.entries {
		if len(list) == 0 {
			delete(r.entries, k)
			return
		}
		last := list[len(list)-1]
		if len(list) < limit {
			if !foundUnblocked || last.Before(oldestUnblockedTS) {
				oldestUnblockedKey = k
				oldestUnblockedTS = last
				foundUnblocked = true
			}
		} else {
			if !foundBlocked || last.Before(oldestBlockedTS) {
				oldestBlockedKey = k
				oldestBlockedTS = last
				foundBlocked = true
			}
		}
	}
	if foundUnblocked {
		delete(r.entries, oldestUnblockedKey)
		return
	}
	if foundBlocked {
		delete(r.entries, oldestBlockedKey)
	}
}

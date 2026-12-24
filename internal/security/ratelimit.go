package security

import (
	"sync"
	"time"
)

// RateLimiter is a per-key token bucket (SAD §7: rate limiting at the API edge).
// It is in-memory per instance; behind a load balancer use a shared store if stricter limits are needed.
type RateLimiter struct {
	mu      sync.Mutex
	rate    float64 // tokens per second
	burst   float64
	buckets map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

func NewRateLimiter(perMinute int, burst int) *RateLimiter {
	rl := &RateLimiter{rate: float64(perMinute) / 60, burst: float64(burst), buckets: map[string]*bucket{}}
	go rl.gc()
	return rl
}

func (r *RateLimiter) Allow(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	b, ok := r.buckets[key]
	if !ok {
		b = &bucket{tokens: r.burst, last: now}
		r.buckets[key] = b
	}
	b.tokens += now.Sub(b.last).Seconds() * r.rate
	if b.tokens > r.burst {
		b.tokens = r.burst
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func (r *RateLimiter) gc() {
	for range time.Tick(10 * time.Minute) {
		r.mu.Lock()
		for k, b := range r.buckets {
			if time.Since(b.last) > 30*time.Minute {
				delete(r.buckets, k)
			}
		}
		r.mu.Unlock()
	}
}

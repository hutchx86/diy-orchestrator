package web

import (
	"math"
	"sync"
	"time"
)

type bucket struct {
	tokens float64
	last   time.Time
}

type limiter struct {
	mu      sync.Mutex
	rate    float64 // tokens per second
	burst   float64
	buckets map[string]*bucket
	now     func() time.Time
}

func newLimiter(perMinute int, now func() time.Time) *limiter {
	if perMinute <= 0 {
		perMinute = 60
	}
	burst := math.Max(5, float64(perMinute)/6)
	return &limiter{
		rate:    float64(perMinute) / 60,
		burst:   burst,
		buckets: make(map[string]*bucket),
		now:     now,
	}
}

// allow consumes one token for id. A burst is allowed, then refills at the
// configured per-minute rate.
func (l *limiter) allow(id string) bool {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.buckets) >= 20000 {
		l.sweepLocked(now)
		if len(l.buckets) >= 20000 {
			l.evictOldestLocked()
		}
	}
	b := l.buckets[id]
	if b == nil {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[id] = b
	}
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens = math.Min(l.burst, b.tokens+elapsed*l.rate)
		b.last = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func (l *limiter) evictOldestLocked() {
	var oldest string
	var at time.Time
	for id, b := range l.buckets {
		if oldest == "" || b.last.Before(at) {
			oldest, at = id, b.last
		}
	}
	if oldest != "" {
		delete(l.buckets, oldest)
	}
}

func (l *limiter) sweepLocked(now time.Time) {
	for id, b := range l.buckets {
		if now.Sub(b.last) > 15*time.Minute {
			delete(l.buckets, id)
		}
	}
}

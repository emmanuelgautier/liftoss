// SPDX-License-Identifier: AGPL-3.0-only

// Package ratelimit provides keyed token buckets (per identity on the API,
// per client IP on the public server). Idle keys are evicted so an attacker
// rotating keys or addresses cannot grow memory without bound.
package ratelimit

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Limiter holds one token bucket per key.
type Limiter struct {
	rps   rate.Limit
	burst int
	idle  time.Duration
	max   int
	now   func() time.Time

	mu      sync.Mutex
	buckets map[string]*bucket
	sweep   time.Time
}

type bucket struct {
	l    *rate.Limiter
	seen time.Time
}

// New builds a Limiter allowing rps requests per second per key with the
// given burst. At most maxKeys keys are tracked; past that, the least
// recently swept state is dropped (fail open on memory, not on traffic).
func New(rps float64, burst, maxKeys int) *Limiter {
	return &Limiter{rps: rate.Limit(rps), burst: burst, idle: 10 * time.Minute, max: maxKeys, now: time.Now,
		buckets: map[string]*bucket{}}
}

// Allow reports whether a request for key may proceed now.
func (l *Limiter) Allow(key string) bool {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.sweep) > time.Minute || len(l.buckets) >= l.max {
		for k, b := range l.buckets {
			if now.Sub(b.seen) > l.idle {
				delete(l.buckets, k)
			}
		}
		if len(l.buckets) >= l.max {
			clear(l.buckets)
		}
		l.sweep = now
	}
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{l: rate.NewLimiter(l.rps, l.burst)}
		l.buckets[key] = b
	}
	b.seen = now
	return b.l.AllowN(now, 1)
}

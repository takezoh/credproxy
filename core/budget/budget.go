// Package budget owns the pure timeout, refresh-interval, and concurrency
// admission decisions shared by the daemon and its providers.
package budget

import (
	"context"
	"time"
)

// ClampTimeout applies a daemon-wide ceiling to a per-route timeout.
func ClampTimeout(ceiling, requested time.Duration) time.Duration {
	if ceiling > 0 && (requested <= 0 || requested > ceiling) {
		return ceiling
	}
	return requested
}

// RefreshInterval returns the periodic refresh cadence for a set of TTLs: half
// the shortest TTL, clamped so a misconfiguration cannot become a request
// storm. A zero result means there is nothing to refresh.
func RefreshInterval(ttls []time.Duration) time.Duration {
	shortest := time.Duration(0)
	for _, ttl := range ttls {
		if ttl <= 0 {
			continue
		}
		if shortest == 0 || ttl < shortest {
			shortest = ttl
		}
	}
	if shortest == 0 {
		return 0
	}
	every := shortest / 2
	if every < time.Minute {
		every = time.Minute
	}
	if every > 30*time.Minute {
		every = 30 * time.Minute
	}
	return every
}

// Admit reports whether one more operation may start under limit. A
// non-positive limit means unlimited.
func Admit(inFlight, limit int) bool {
	return limit <= 0 || inFlight < limit
}

// Limiter bounds concurrent operations. A zero limit means unlimited.
type Limiter struct {
	slots chan struct{}
}

// NewLimiter returns a limiter with the given concurrency limit.
func NewLimiter(limit int) *Limiter {
	if limit <= 0 {
		return &Limiter{}
	}
	return &Limiter{slots: make(chan struct{}, limit)}
}

// Do runs fn while holding one slot. Waiting for a slot is bounded by ctx.
func (l *Limiter) Do(ctx context.Context, fn func() error) error {
	if l == nil || l.slots == nil {
		return fn()
	}
	select {
	case l.slots <- struct{}{}:
		defer func() { <-l.slots }()
		return fn()
	case <-ctx.Done():
		return ctx.Err()
	}
}

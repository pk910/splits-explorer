package rpc

import (
	"context"
	"sync"
	"time"
)

// limiter paces calls to a fixed rate without bursts: every call gets the
// next free slot, slots are 1/rate apart.
type limiter struct {
	mu       sync.Mutex
	interval time.Duration
	next     time.Time
}

// newLimiter returns a limiter for perSecond calls per second, or nil (no
// limit) if perSecond is not positive.
func newLimiter(perSecond float64) *limiter {
	if perSecond <= 0 {
		return nil
	}

	return &limiter{interval: time.Duration(float64(time.Second) / perSecond)}
}

// Wait takes count slots and blocks until the first of them has come or ctx
// is done.
func (l *limiter) Wait(ctx context.Context, count int) error {
	if l == nil || count <= 0 {
		return ctx.Err()
	}

	l.mu.Lock()

	now := time.Now()
	slot := l.next

	if slot.Before(now) {
		slot = now
	}

	l.next = slot.Add(time.Duration(count) * l.interval)
	l.mu.Unlock()

	delay := slot.Sub(now)
	if delay <= 0 {
		return ctx.Err()
	}

	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Package limit limits the rate of outbound calls with a token bucket.
package limit

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrTooMany is returned by Reserve and Wait when n is greater than the burst
// of the limiter, however long the caller is ready to wait.
var ErrTooMany = errors.New("limit: n is greater than the burst")

// Clock is the source of time of a Limiter.
type Clock interface {
	// Now returns the current time.
	Now() time.Time

	// Sleep blocks until d has passed or ctx is done, returning ctx.Err() in
	// the second case.
	Sleep(ctx context.Context, d time.Duration) error
}

// realClock is the Clock used when New is given none.
type realClock struct{}

// Now returns the current time.
func (realClock) Now() time.Time { return time.Now() }

// Sleep blocks until d has passed or ctx is done.
func (realClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Limiter hands out the tokens of a bucket that refills at a rate. It is safe
// for concurrent use.
type Limiter struct {
	mu     sync.Mutex
	rate   float64
	burst  int
	tokens float64
	last   time.Time
	clock  Clock
}

// New returns a Limiter whose bucket is full: burst tokens, refilled from the
// instant of the call. A nil clock means the real clock.
func New(rate float64, burst int, clock Clock) *Limiter {
	if clock == nil {
		clock = realClock{}
	}
	return &Limiter{
		rate:   rate,
		burst:  burst,
		tokens: float64(burst),
		last:   clock.Now(),
		clock:  clock,
	}
}

// Rate returns the tokens per second of the limiter.
func (l *Limiter) Rate() float64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rate
}

// Burst returns the largest number of tokens the bucket holds.
func (l *Limiter) Burst() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.burst
}

// SetRate sets the tokens per second of the limiter from the current instant
// on, keeping the tokens the old rate earned.
func (l *Limiter) SetRate(rate float64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refill(l.clock.Now())
	l.rate = rate
}

// refill adds the tokens the time since the last one earned, drops the excess
// of a full bucket and moves the bucket to now. It must be called with the
// lock held.
func (l *Limiter) refill(now time.Time) {
	if now.After(l.last) {
		l.tokens += l.rate * now.Sub(l.last).Seconds()
		l.last = now
	}
	if l.tokens > float64(l.burst) {
		l.tokens = float64(l.burst)
	}
}

// delay returns how long the deficit of the bucket takes to accrue at the
// current rate, zero when there is no deficit. It must be called with the lock
// held.
func (l *Limiter) delay() time.Duration {
	if l.tokens >= 0 {
		return 0
	}
	return time.Duration(-l.tokens * float64(time.Second) / l.rate)
}

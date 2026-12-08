// Package limit limits the rate of outbound calls.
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

// Limiter hands out at most burst tokens per second, counted with its Clock.
type Limiter struct {
	mu    sync.Mutex
	rate  float64
	burst int
	left  int
	next  time.Time
	clock Clock
}

// New returns a Limiter that hands out burst tokens per second, counted from
// the instant of the call. A nil clock means the real clock.
func New(rate float64, burst int, clock Clock) *Limiter {
	if clock == nil {
		clock = realClock{}
	}
	return &Limiter{
		rate:  rate,
		burst: burst,
		left:  burst,
		next:  clock.Now().Add(time.Second),
		clock: clock,
	}
}

// Rate returns the tokens per second of the limiter.
func (l *Limiter) Rate() float64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rate
}

// Burst returns the largest number of tokens the limiter hands out at once.
func (l *Limiter) Burst() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.burst
}

// SetRate sets the tokens per second of the limiter.
func (l *Limiter) SetRate(rate float64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// TODO(T218): the tokens the old rate accrued are lost here.
	l.rate = rate
}

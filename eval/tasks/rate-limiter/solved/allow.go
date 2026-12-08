package limit

import (
	"context"
	"fmt"
	"time"
)

// Allow reports whether one token is available now, and takes it when it is.
func (l *Limiter) Allow() bool {
	return l.AllowN(1)
}

// AllowN reports whether n tokens are available now, and takes them when they
// are. Nothing is taken when they are not.
func (l *Limiter) AllowN(n int) bool {
	if n <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if n > l.burst {
		return false
	}
	l.refill(l.clock.Now())
	if l.tokens < float64(n) {
		return false
	}
	l.tokens -= float64(n)
	return true
}

// Reserve takes n tokens at once, now or against the tokens that are still to
// accrue, and reports how long the caller must wait before they are there.
func (l *Limiter) Reserve(n int) (time.Duration, error) {
	if n <= 0 {
		return 0, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if n > l.burst {
		return 0, fmt.Errorf("limit: reserve %d tokens: %w", n, ErrTooMany)
	}
	l.refill(l.clock.Now())
	l.tokens -= float64(n)
	return l.delay(), nil
}

// Wait takes n tokens and blocks until they are there. When the wait is cut
// short the tokens are not consumed.
func (l *Limiter) Wait(ctx context.Context, n int) error {
	if n <= 0 {
		return nil
	}
	if n > l.burst {
		return fmt.Errorf("limit: wait for %d tokens: %w", n, ErrTooMany)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// The tokens are taken now, so that no other caller can take them while
	// this one waits.
	l.mu.Lock()
	now := l.clock.Now()
	tokens, last := l.tokens, l.last
	l.refill(now)
	l.tokens -= float64(n)
	delay := l.delay()
	if delay <= 0 {
		l.mu.Unlock()
		return nil
	}
	l.mu.Unlock()

	err := l.clock.Sleep(ctx, delay)
	l.mu.Lock()
	defer l.mu.Unlock()
	if err == nil {
		return nil
	}
	// The wait was cut short: the bucket goes back to where it was.
	l.tokens = tokens
	l.last = last
	return err
}

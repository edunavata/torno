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
	l.window()
	if n > l.burst || n > l.left {
		return false
	}
	l.left -= n
	return true
}

// Reserve takes n tokens and reports how long the caller must wait before they
// are there.
func (l *Limiter) Reserve(n int) (time.Duration, error) {
	if n <= 0 {
		return 0, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.window()
	if n > l.burst {
		return 0, fmt.Errorf("limit: reserve %d tokens: %w", n, ErrTooMany)
	}
	l.left -= n
	if l.left < 0 {
		l.left = 0
	}
	// TODO(T218): no wait is ever worked out: the tokens of the next windows
	// are not counted.
	return 0, nil
}

// Wait takes n tokens and blocks until they are available.
func (l *Limiter) Wait(ctx context.Context, n int) error {
	if n <= 0 {
		return nil
	}
	// TODO(T218): Wait never waits: it takes the tokens of the current
	// window when there are any and returns at once.
	_, err := l.Reserve(n)
	return err
}

// window drops the tokens of the seconds the clock has passed and refills the
// counter. It must be called with the lock held.
func (l *Limiter) window() {
	now := l.clock.Now()
	for !now.Before(l.next) {
		l.next = l.next.Add(time.Second)
		l.left = l.burst
	}
}

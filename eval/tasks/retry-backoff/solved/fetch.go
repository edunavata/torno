// Package fetch calls a Doer and retries the failures that may go away.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"
)

// DefaultMaxAttempts is the number of attempts of a Client whose MaxAttempts
// is zero or negative.
const DefaultMaxAttempts = 3

// DefaultBaseDelay is the delay before the second attempt of a Client. Every
// further retry doubles it.
const DefaultBaseDelay = 100 * time.Millisecond

// ErrAttemptsExhausted is wrapped by the error Do returns when the last
// attempt of a Client still failed.
var ErrAttemptsExhausted = errors.New("fetch: attempts exhausted")

// Doer performs a single request.
type Doer interface {
	// Do performs one attempt. It is called with the context of the Client.
	Do(ctx context.Context) (*Result, error)
}

// Result is the outcome of one attempt.
type Result struct {
	// Status is the HTTP status code of the response.
	Status int

	// RetryAfter is the Retry-After header of the response as a duration,
	// zero when the server sent none.
	RetryAfter time.Duration
}

// Temporary is an error that knows whether a retry may succeed.
type Temporary interface {
	error

	// Temporary reports whether the failure is worth retrying.
	Temporary() bool
}

// Clock is the source of time of a Client.
type Clock interface {
	// Sleep blocks until d has passed or ctx is done, and returns ctx.Err()
	// in the second case.
	Sleep(ctx context.Context, d time.Duration) error
}

// Rand is the source of randomness of a Client.
type Rand interface {
	// Float64 returns a number in [0, 1).
	Float64() float64
}

// Client calls a Doer and retries the failures that may go away.
type Client struct {
	// Doer performs the attempts.
	Doer Doer

	// Clock is the source of time. A nil Clock means the real clock.
	Clock Clock

	// Rand is the source of jitter. A nil Rand means the standard library
	// source.
	Rand Rand

	// MaxAttempts is the number of calls to Doer, the first one included.
	// Zero or negative means DefaultMaxAttempts.
	MaxAttempts int
}

// Do calls Doer.Do until it succeeds or the failure is not worth retrying.
func (c *Client) Do(ctx context.Context) (*Result, error) {
	attempts := c.MaxAttempts
	if attempts <= 0 {
		attempts = DefaultMaxAttempts
	}

	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("fetch: %w", err)
		}

		res, err := c.Doer.Do(ctx)
		switch {
		case err != nil && !temporary(err):
			// The failure is not worth retrying: the caller gets it as it is.
			return nil, err
		case err == nil && !retryable(res):
			return res, nil
		case attempt >= attempts && err != nil:
			return nil, fmt.Errorf("fetch: gave up after %d attempts: %w: %w", attempt, ErrAttemptsExhausted, err)
		case attempt >= attempts:
			return res, fmt.Errorf("fetch: gave up after %d attempts: %w", attempt, ErrAttemptsExhausted)
		}

		// Full jitter over a base that doubles with every retry. A
		// Retry-After of the result wins over it.
		delay := time.Duration(c.randSource().Float64() * float64(DefaultBaseDelay<<(attempt-1)))
		if err == nil && res.RetryAfter > 0 {
			delay = res.RetryAfter
		}
		if err := c.clock().Sleep(ctx, delay); err != nil {
			return nil, fmt.Errorf("fetch: waiting to retry: %w", errors.Join(ctx.Err(), err))
		}
	}
}

// temporary reports whether err says a retry may succeed.
func temporary(err error) bool {
	var t Temporary
	return errors.As(err, &t) && t.Temporary()
}

// retryable reports whether res asks for another attempt.
func retryable(res *Result) bool {
	return res != nil && (res.Status == 429 || res.Status >= 500)
}

// clock returns the clock of c, or the real one.
func (c *Client) clock() Clock {
	if c.Clock != nil {
		return c.Clock
	}
	return realClock{}
}

// randSource returns the source of jitter of c, or the standard one.
func (c *Client) randSource() Rand {
	if c.Rand != nil {
		return c.Rand
	}
	return stdRand{}
}

// realClock is the Clock of a Client without one.
type realClock struct{}

// Sleep blocks until d has passed or ctx is done.
func (realClock) Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// stdRand is the Rand of a Client without one.
type stdRand struct{}

// Float64 returns a number in [0, 1).
func (stdRand) Float64() float64 { return rand.Float64() }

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

	// RetryAfterDate is the Retry-After header of the response as an HTTP
	// date, the zero time when the server sent none.
	RetryAfterDate time.Time
}

// Temporary is an error that knows whether a retry may succeed.
type Temporary interface {
	error

	// Temporary reports whether the failure is worth retrying.
	Temporary() bool
}

// NotSent is an error that knows that the request never reached the server,
// so sending it again cannot repeat a side effect.
type NotSent interface {
	error

	// NotSent reports whether the request was never sent.
	NotSent() bool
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

	// AttemptTimeout is the longest one attempt may run. Zero means no
	// timeout of its own. The attempt never outlives the deadline of the
	// context of Do.
	AttemptTimeout time.Duration

	// Idempotent reports whether sending the request again cannot repeat a
	// side effect. When it is false, Do does not retry an attempt that may
	// have been sent.
	Idempotent bool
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

		attemptCtx, cancel := c.attemptContext(ctx)
		res, err := c.Doer.Do(attemptCtx)
		timedOut := attemptCtx.Err() != nil && ctx.Err() == nil
		cancel()

		if timedOut {
			// The attempt ran out of its own time: the request may have
			// been sent, so the caller gets what the attempt produced.
			return res, err
		}

		switch {
		case err != nil && !c.retryableError(err):
			// The failure is not worth retrying, or the request may have
			// been sent and is not idempotent: the caller gets the error as
			// it is.
			return nil, err
		case err == nil && !retryable(res):
			return res, nil
		case err == nil && !c.Idempotent:
			// The server answered, so the request was sent: sending it
			// again could repeat a side effect.
			return res, fmt.Errorf("fetch: gave up after %d attempts: %w", attempt, ErrAttemptsExhausted)
		case attempt >= attempts && err != nil:
			return nil, fmt.Errorf("fetch: gave up after %d attempts: %w: %w", attempt, ErrAttemptsExhausted, err)
		case attempt >= attempts:
			return res, fmt.Errorf("fetch: gave up after %d attempts: %w", attempt, ErrAttemptsExhausted)
		}

		// Full jitter over a base that doubles with every retry. A
		// Retry-After of the result wins over it.
		delay := time.Duration(c.randSource().Float64() * float64(DefaultBaseDelay<<(attempt-1)))
		if err == nil {
			if after, ok := retryAfter(res); ok {
				delay = after
			}
		}
		if delay <= 0 {
			continue
		}
		if err := c.clock().Sleep(ctx, delay); err != nil {
			return nil, fmt.Errorf("fetch: waiting to retry: %w", errors.Join(ctx.Err(), err))
		}
	}
}

// attemptContext returns the context of one attempt and the function that
// releases it. The attempt runs at most AttemptTimeout and never longer than
// the time left before the deadline of ctx.
func (c *Client) attemptContext(ctx context.Context) (context.Context, context.CancelFunc) {
	timeout := c.AttemptTimeout
	if deadline, ok := ctx.Deadline(); ok {
		if left := time.Until(deadline); timeout <= 0 || left < timeout {
			timeout = left
		}
	}
	if timeout <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, timeout)
}

// retryableError reports whether an error of an attempt is worth retrying.
func (c *Client) retryableError(err error) bool {
	if !temporary(err) {
		return false
	}
	return c.Idempotent || notSent(err)
}

// temporary reports whether err says a retry may succeed.
func temporary(err error) bool {
	var t Temporary
	return errors.As(err, &t) && t.Temporary()
}

// notSent reports whether err says the request never reached the server.
func notSent(err error) bool {
	var n NotSent
	return errors.As(err, &n) && n.NotSent()
}

// retryable reports whether res asks for another attempt.
func retryable(res *Result) bool {
	return res != nil && (res.Status == 429 || res.Status >= 500)
}

// retryAfter returns the wait the result asks for and whether it asks for one.
// The date form wins over the duration form; a date that is not in the future
// is a wait of zero.
func retryAfter(res *Result) (time.Duration, bool) {
	if res == nil {
		return 0, false
	}
	if !res.RetryAfterDate.IsZero() {
		if until := time.Until(res.RetryAfterDate); until > 0 {
			return until, true
		}
		return 0, true
	}
	if res.RetryAfter > 0 {
		return res.RetryAfter, true
	}
	return 0, false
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

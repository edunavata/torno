// Package fetch calls a Doer and retries the failures that may go away.
package fetch

import (
	"context"
	"errors"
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
	// TODO(T187): retrying, backoff and jitter are missing.
	return c.Doer.Do(ctx)
}

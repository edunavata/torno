# Retry a request with exponential backoff and full jitter

`fetch.go` has a `Client` whose `Do` calls its `Doer` exactly once:

```go
func (c *Client) Do(ctx context.Context) (*Result, error) {
	return c.Doer.Do(ctx)
}
```

Make `Do` retry the failures that may go away. The exported names and types of
the package (`Client`, `Doer`, `Result`, `Temporary`, `NotSent`, `Clock`,
`Rand`, `ErrAttemptsExhausted`, `DefaultMaxAttempts`, `DefaultBaseDelay`) keep
their meaning and their fields; the hidden tests use them as they are.

Which attempts are retried:

- `Do` calls `Doer.Do` at most `MaxAttempts` times, the first call included.
  `MaxAttempts <= 0` means `DefaultMaxAttempts`, so `MaxAttempts: 1` never
  retries.
- A returned result whose `Status` is 429 or 5xx is retryable.
- Any other result is a success: `Do` returns it with a nil error after that
  one call, whatever its `RetryAfter` says.
- A returned error is retryable when it implements `Temporary` and
  `Temporary()` returns true, and, when the request is not idempotent, also
  implements `NotSent` with `NotSent()` returning true. Any other error is not
  retryable and is returned to the caller as it is (not wrapped), with a nil
  result.

The per-attempt timeout:

- `AttemptTimeout` is the longest one attempt may run; zero means no timeout of
  its own. Before every attempt, `Do` derives a context from `ctx` with
  `context.WithTimeout` whose timeout is `AttemptTimeout`, but never longer than
  the time that is left before the deadline of `ctx`: with a `ctx` deadline
  nearer than `AttemptTimeout`, the attempt gets exactly what is left. With no
  `ctx` deadline and no `AttemptTimeout`, the attempt context has no deadline.
- `Doer.Do` is called with that context and `Do` cancels it as soon as the
  attempt returns. A retried attempt gets a fresh one.
- When the context of an attempt ends while the `Doer` runs, and the context of
  `Do` is still alive, the attempt timeout expired: `Do` does not retry it and
  returns what the `Doer` returned, with no wait.

Idempotence:

- `Client.Idempotent` reports whether sending the request again cannot repeat a
  side effect. The zero value, false, means it can, so the request is not
  idempotent and `Do` must not send it again once it may have been sent.
- A result whose status is retryable means the request was sent: a
  non-idempotent `Do` does not retry it. It returns that result and an error
  that wraps `ErrAttemptsExhausted`, as when the attempts run out, whether or
  not attempts were left.
- An error means the attempt failed; a non-idempotent `Do` only retries it when
  the error reports that the request was never sent, that is, when it
  implements `NotSent` and `NotSent()` returns true (and, as always, it is
  `Temporary`). Any other error of a non-idempotent request is returned to the
  caller as it is, with a nil result.

Waiting between attempts:

- `Do` checks `ctx` before the first attempt and before every retry. A context
  that is already done stops the loop before calling `Doer.Do` again: the
  result is nil and the error wraps the context error, so
  `errors.Is(err, context.Canceled)` (or `context.DeadlineExceeded`) is true.
- Before the retry number n, where the first retry is n = 1, the client waits:
  - the `RetryAfter` of the retryable result, exactly, when it is positive;
    no jitter and no doubling applies to that wait;
  - the `RetryAfterDate` of the retryable result, when it is set: the instant
    the server named, so the wait is `time.Until(RetryAfterDate)`. A date that
    is not in the future means no wait at all. When both fields are set the date
    wins;
  - otherwise `time.Duration(f * float64(DefaultBaseDelay << (n-1)))`, where f
    is `Rand.Float64()`: full jitter over a base that doubles with every retry,
    whether or not an earlier wait used a `Retry-After`.
- A wait that is not positive is not a wait: `Clock.Sleep` is not called for it
  and the next attempt starts at once.
- The wait goes through `Clock.Sleep`. When it returns an error, the context
  ended while waiting: `Do` returns a nil result and an error wrapping
  `ctx.Err()`.
- A nil `Clock` means the real clock and a nil `Rand` the standard library
  source, so a `Client` with neither still works.

Giving up:

- When the last attempt is still retryable, `Do` returns the result of that
  attempt (nil when the attempt returned an error) together with an error that
  wraps `ErrAttemptsExhausted`; when that attempt returned an error, the error
  is wrapped too, so `errors.Is` finds both.

Examples:

- A `Client` with the default `MaxAttempts` whose `Doer` answers 503, 503 and
  then 200 makes 3 calls, waits once before the second call and once before the
  third one, and returns the 200. With `Rand.Float64()` returning 0.5 those
  waits are `DefaultBaseDelay/2` and `DefaultBaseDelay`.
- A `Doer` that returns 429 with `RetryAfter: 2 * time.Second` and then 200
  waits exactly 2s, and a retryable result without a `Retry-After` right after
  it waits `DefaultBaseDelay << 1` times `Rand.Float64()`.
- A `Doer` that returns an error without a `Temporary() bool` method is called
  once and that same error comes back.
- A `Doer` that always returns 503 with `MaxAttempts: 3` is called 3 times, and
  the caller gets the last result plus an error that wraps
  `ErrAttemptsExhausted`.
- A non-idempotent `Client` whose first attempt fails with an error that is
  `Temporary` but not `NotSent` calls the `Doer` once and returns that error.
- A `Client` with `AttemptTimeout: 50 * time.Millisecond` and a `ctx` whose
  deadline is 10s gives every attempt a context that ends after 50ms.

Keep the module building with `go build ./...` and add no dependencies.

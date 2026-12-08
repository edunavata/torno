# A token bucket behind an injectable clock

`limit.go` and `allow.go` hold a `Limiter` that counts tokens per wall-clock
second: it refills its counter when the second is over, `Reserve` never reports
a wait and `Wait` never waits. Replace that counter with a token bucket whose
only source of time is the `Clock` it is built with.

The exported API keeps its shape and its names; the hidden tests use them as
they are:

```go
var ErrTooMany error

type Clock interface {
	Now() time.Time
	Sleep(ctx context.Context, d time.Duration) error
}

type Limiter struct{ /* opaque */ }

func New(rate float64, burst int, clock Clock) *Limiter
func (l *Limiter) Rate() float64
func (l *Limiter) Burst() int
func (l *Limiter) SetRate(rate float64)
func (l *Limiter) Allow() bool
func (l *Limiter) AllowN(n int) bool
func (l *Limiter) Reserve(n int) (time.Duration, error)
func (l *Limiter) Wait(ctx context.Context, n int) error
```

## The bucket

- `rate` is tokens per second and may be fractional (`0.5`, `2.5`). `burst` is
  the largest number of tokens the bucket holds. `New` is only ever called
  with a positive `rate` and a `burst` of zero or more.
- The bucket holds a balance of `tokens`, a `float64`. The balance never
  exceeds `burst`: the excess of a refill is dropped. A `Reserve` may push the
  balance below zero.
- `New` returns a full bucket: `tokens` is `burst` and the last instant the
  limiter knows is `clock.Now()`. A nil `clock` means the real clock, that is
  `time.Now` and a timer that respects the context; such a limiter works like
  any other.
- Every method that looks at or changes the balance refills it first, at
  `now` = `clock.Now()`:

  ```
  elapsed = now - last
  if elapsed > 0 { tokens += rate * elapsed.Seconds(); last = now }
  if tokens > burst { tokens = burst }
  ```

  An instant that is not after `last` adds no token and does not move `last`.
- The `Limiter` never calls `time.Now` or `time.Sleep` itself: every instant
  and every wait comes from its `Clock`. The real clock behind a nil `Clock` is
  the only place of the package where the `time` package may serve as the
  source of time.

## Allow, AllowN

`Allow()` is `AllowN(1)`. `AllowN(n)` hands out n tokens when they are
available now:

- `n <= 0` hands out nothing and returns true.
- `n > burst` returns false: no instant can ever give n tokens at once.
- otherwise it refills, takes the n tokens and returns true when the balance is
  at least n; when it is not, it returns false and takes nothing.

Examples: a full bucket of `burst` 3 at rate 1 accepts `AllowN(3)` once and
then refuses `AllowN(1)`; a second later it accepts `AllowN(1)`. At rate 0.5
and `burst` 2, `AllowN(2)` empties the bucket and `AllowN(1)` needs two
seconds to succeed again.

## Reserve

`Reserve(n)` hands out n tokens at once, now or against the tokens that are
still to accrue, and reports how long the caller must wait before those n
tokens are there:

- `n <= 0` takes nothing, changes nothing and returns `0, nil`.
- `n > burst` takes nothing and returns `0` with an error that wraps
  `ErrTooMany`, so `errors.Is(err, ErrTooMany)` is true.
- otherwise it refills, subtracts n from the balance - the balance may go
  below zero, there is no floor - and returns:
  - `0` when the balance is not negative;
  - else the time the deficit needs at the current rate, that is
    `time.Duration(-tokens * float64(time.Second) / rate)`, with the
    truncation towards zero that the conversion to a duration does.

A caller that sleeps the returned delay has its n tokens. A second call made
before the first delay has passed takes its tokens too, so its delay is longer
than the first one.

Examples, with the clock stopped and a full bucket of `burst` 3 at rate 1:
`Reserve(1)` three times returns `0` each time, a fourth returns `1s` and a
fifth `2s`. At rate 4 and `burst` 1, `Reserve(1)` on an empty bucket returns
`250ms`; at rate 0.5 it returns `2s`.

## Wait

`Wait(ctx, n)` blocks until the caller may take n tokens:

- `n <= 0` returns nil at once: nothing is taken and `ctx` is not looked at.
- `n > burst` returns an error that wraps `ErrTooMany` at once, without
  waiting and without taking anything; this wins over a `ctx` that has already
  ended.
- a `ctx` that has already ended returns `ctx.Err()` as it is, without taking
  any token and without calling `Clock.Sleep`.
- otherwise it takes the n tokens and works out the delay as `Reserve` does. A
  delay of zero returns nil without calling `Clock.Sleep` at all.
- a positive delay calls `Clock.Sleep(ctx, delay)` exactly once:
  - when `Sleep` returns nil, the n tokens stay taken and `Wait` returns nil;
  - when `Sleep` returns an error, `Wait` returns that error as it is - a real
    clock returns the error of the context, so `errors.Is` finds
    `context.Canceled` or `context.DeadlineExceeded` - and the bucket is
    exactly as it was before the call: no token was taken, and the balance and
    the last instant are the ones of the call. The tokens of an interrupted
    wait are not consumed.

Examples: a full bucket of `burst` 3 at rate 1 answers `Wait(ctx, 3)` with nil
and without a single `Sleep` call; at rate 4, `Wait(ctx, 1)` on an empty
`burst` 1 bucket sleeps `250ms`; a call that returns `1s` from a `Wait`
interrupted by the context leaves the bucket with the tokens it had before the
call.

## SetRate

`SetRate(rate)` changes the rate without losing what the old rate earned:

- it first refills at the current instant with the old rate, then installs the
  new one, with `last` set to the current instant;
- time that has already elapsed is therefore never re-rated at the new rate,
  and no accrued token is lost;
- `Rate` and `Burst` report what `New` and `SetRate` set.

Example: `burst` 10 at rate 1, the bucket freshly emptied, then two seconds
later `SetRate(10)`: the bucket holds the 2 tokens the old rate earned, so
`AllowN(10)` is false and `AllowN(2)` is true. One second after that it holds
10 tokens - 10 per second over 1s, capped at `burst` - so `AllowN(10)` is
true.

## Concurrency

Any number of goroutines may call any method of a `Limiter` at the same time,
sharing one `Clock`: the hidden tests run with `-race` and expect no data race.

Keep the module building with `go build ./...` and add no dependencies.

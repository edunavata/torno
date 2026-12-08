#!/usr/bin/env bash
# Hidden checks for the retry-backoff scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > fetch_hidden_test.go <<'EOF'
package fetch

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"
)

// hbStep is one scripted attempt of hbDoer.
type hbStep struct {
	res *Result
	err error
}

// hbDoer is a Doer that replays a script and counts its calls. When the script
// runs out it keeps returning its last step.
type hbDoer struct {
	steps []hbStep
	calls int
}

// Do replays the next step of the script.
func (d *hbDoer) Do(ctx context.Context) (*Result, error) {
	i := d.calls
	d.calls++
	if i >= len(d.steps) {
		i = len(d.steps) - 1
	}
	return d.steps[i].res, d.steps[i].err
}

// hbStatuses builds a Doer that returns the given statuses in order.
func hbStatuses(statuses ...int) *hbDoer {
	steps := make([]hbStep, 0, len(statuses))
	for _, s := range statuses {
		steps = append(steps, hbStep{res: &Result{Status: s}})
	}
	return &hbDoer{steps: steps}
}

// hbClock records the durations it is asked to sleep and returns the error of
// its context, like a clock whose wait was interrupted.
type hbClock struct {
	sleeps []time.Duration
}

// Sleep records d and returns ctx.Err().
func (c *hbClock) Sleep(ctx context.Context, d time.Duration) error {
	c.sleeps = append(c.sleeps, d)
	return ctx.Err()
}

// hbRand is a Rand that always returns the same number in [0, 1).
type hbRand struct {
	v float64
}

// Float64 returns the fixed number.
func (r hbRand) Float64() float64 { return r.v }

// hbTempErr is an error that implements Temporary.
type hbTempErr struct {
	temporary bool
}

func (e *hbTempErr) Error() string   { return "hb: temporary error" }
func (e *hbTempErr) Temporary() bool { return e.temporary }

// hbNotSentErr is an error that reports whether the failure is worth retrying
// and whether the request was sent.
type hbNotSentErr struct {
	temporary bool
	notSent   bool
}

func (e *hbNotSentErr) Error() string   { return "hb: attempt error" }
func (e *hbNotSentErr) Temporary() bool { return e.temporary }
func (e *hbNotSentErr) NotSent() bool   { return e.notSent }

// hbErrSentinel is a plain error: it has no Temporary method.
var hbErrSentinel = errors.New("hb: sentinel")

// hbCancelDoer cancels its context while the attempt runs.
type hbCancelDoer struct {
	cancel context.CancelFunc
	calls  int
}

// Do cancels the context and returns a retryable status.
func (d *hbCancelDoer) Do(ctx context.Context) (*Result, error) {
	d.calls++
	d.cancel()
	return &Result{Status: 503}, nil
}

// hbDeadlineDoer records the context of every attempt and answers the scripted
// statuses, 200 when the script runs out.
type hbDeadlineDoer struct {
	statuses []int
	contexts []context.Context
}

// Do records ctx and returns the status of this attempt.
func (d *hbDeadlineDoer) Do(ctx context.Context) (*Result, error) {
	i := len(d.contexts)
	d.contexts = append(d.contexts, ctx)
	status := 200
	if i < len(d.statuses) {
		status = d.statuses[i]
	}
	return &Result{Status: status}, nil
}

// hbWaitDoer waits for its context to end, or for two seconds when it never
// does, and reports how long it waited.
type hbWaitDoer struct {
	calls  int
	err    error
	waited time.Duration
}

// Do waits for ctx and returns its error.
func (d *hbWaitDoer) Do(ctx context.Context) (*Result, error) {
	d.calls++
	start := time.Now()
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
	}
	d.waited = time.Since(start)
	d.err = ctx.Err()
	return nil, ctx.Err()
}

// hbCheckSleeps fails when the recorded sleeps are not the wanted ones.
func hbCheckSleeps(t *testing.T, got []time.Duration, want ...time.Duration) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("sleeps = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sleeps = %v, want %v", got, want)
		}
	}
}

// hbCheckSleepNear fails when d is not about want, within slack.
func hbCheckSleepNear(t *testing.T, d, want, slack time.Duration) {
	t.Helper()
	if d < want-slack || d > want+slack {
		t.Fatalf("sleep = %v, want about %v", d, want)
	}
}

// hbCheckDeadlineNear fails when the deadline of ctx is not about want away
// from now, within slack.
func hbCheckDeadlineNear(t *testing.T, ctx context.Context, want, slack time.Duration) {
	t.Helper()
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatalf("the attempt context has no deadline, want one about %v away", want)
	}
	if left := time.Until(deadline); left < want-slack || left > want+slack {
		t.Fatalf("the attempt context ends in %v, want about %v", left, want)
	}
}

// TestHiddenSuccessNeedsNoRetry checks that a good response is returned after
// one call and without waiting.
func TestHiddenSuccessNeedsNoRetry(t *testing.T) {
	doer := hbStatuses(200)
	clock := &hbClock{}
	c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, Idempotent: true}

	res, err := c.Do(context.Background())
	if err != nil {
		t.Fatalf("Do: %v, want no error", err)
	}
	if res == nil || res.Status != 200 {
		t.Fatalf("result = %+v, want status 200", res)
	}
	if doer.calls != 1 {
		t.Fatalf("Doer called %d times, want 1", doer.calls)
	}
	if len(clock.sleeps) != 0 {
		t.Fatalf("sleeps = %v, want none", clock.sleeps)
	}
}

// TestHiddenRetriesStatuses checks that 429 and 5xx are retried and that the
// call after them is made.
func TestHiddenRetriesStatuses(t *testing.T) {
	for _, status := range []int{429, 500, 502, 503, 504, 599} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			doer := hbStatuses(status, status, 200)
			clock := &hbClock{}
			c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, Idempotent: true}

			res, err := c.Do(context.Background())
			if err != nil {
				t.Fatalf("Do: %v, want no error", err)
			}
			if res == nil || res.Status != 200 {
				t.Fatalf("result = %+v, want status 200", res)
			}
			if doer.calls != 3 {
				t.Fatalf("Doer called %d times, want 3", doer.calls)
			}
			if len(clock.sleeps) != 2 {
				t.Fatalf("sleeps = %v, want 2 of them", clock.sleeps)
			}
		})
	}
}

// TestHiddenNonRetryableStatuses checks that every other status is returned
// after a single call, with no error and no wait.
func TestHiddenNonRetryableStatuses(t *testing.T) {
	for _, status := range []int{200, 201, 204, 301, 400, 401, 404, 418, 422} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			doer := hbStatuses(status)
			clock := &hbClock{}
			c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, Idempotent: true}

			res, err := c.Do(context.Background())
			if err != nil {
				t.Fatalf("Do: %v, want no error", err)
			}
			if res == nil || res.Status != status {
				t.Fatalf("result = %+v, want status %d", res, status)
			}
			if doer.calls != 1 {
				t.Fatalf("Doer called %d times, want 1", doer.calls)
			}
			if len(clock.sleeps) != 0 {
				t.Fatalf("sleeps = %v, want none", clock.sleeps)
			}
		})
	}
}

// TestHiddenRetryAfterIgnoredOnSuccess checks that a Retry-After of a response
// that is not retried does not make the client wait.
func TestHiddenRetryAfterIgnoredOnSuccess(t *testing.T) {
	doer := &hbDoer{steps: []hbStep{{res: &Result{Status: 200, RetryAfter: 5 * time.Second}}}}
	clock := &hbClock{}
	c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, Idempotent: true}

	res, err := c.Do(context.Background())
	if err != nil {
		t.Fatalf("Do: %v, want no error", err)
	}
	if res == nil || res.Status != 200 {
		t.Fatalf("result = %+v, want status 200", res)
	}
	if doer.calls != 1 {
		t.Fatalf("Doer called %d times, want 1", doer.calls)
	}
	if len(clock.sleeps) != 0 {
		t.Fatalf("sleeps = %v, want none", clock.sleeps)
	}
}

// TestHiddenStatusExhausted checks the result and the error of a client whose
// last attempt is still a retryable status.
func TestHiddenStatusExhausted(t *testing.T) {
	doer := hbStatuses(500, 503, 429)
	clock := &hbClock{}
	c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, Idempotent: true, MaxAttempts: 3}

	res, err := c.Do(context.Background())
	if err == nil {
		t.Fatal("Do returned no error, want one")
	}
	if !errors.Is(err, ErrAttemptsExhausted) {
		t.Fatalf("err = %v, want one wrapping ErrAttemptsExhausted", err)
	}
	if res == nil || res.Status != 429 {
		t.Fatalf("result = %+v, want the last status 429", res)
	}
	if doer.calls != 3 {
		t.Fatalf("Doer called %d times, want 3", doer.calls)
	}
	hbCheckSleeps(t, clock.sleeps, DefaultBaseDelay/2, DefaultBaseDelay)
}

// TestHiddenTemporaryErrorRetried checks that an error whose Temporary is true
// gets another attempt.
func TestHiddenTemporaryErrorRetried(t *testing.T) {
	tempErr := &hbTempErr{temporary: true}
	doer := &hbDoer{steps: []hbStep{{err: tempErr}, {res: &Result{Status: 200}}}}
	clock := &hbClock{}
	c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, Idempotent: true}

	res, err := c.Do(context.Background())
	if err != nil {
		t.Fatalf("Do: %v, want no error", err)
	}
	if res == nil || res.Status != 200 {
		t.Fatalf("result = %+v, want status 200", res)
	}
	if doer.calls != 2 {
		t.Fatalf("Doer called %d times, want 2", doer.calls)
	}
	hbCheckSleeps(t, clock.sleeps, DefaultBaseDelay/2)
}

// TestHiddenNonTemporaryErrorReturned checks that an error that is not worth
// retrying stops the loop and reaches the caller unchanged.
func TestHiddenNonTemporaryErrorReturned(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"temporary false", &hbTempErr{temporary: false}},
		{"no Temporary method", hbErrSentinel},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doer := &hbDoer{steps: []hbStep{{err: tt.err}}}
			clock := &hbClock{}
			c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, Idempotent: true}

			res, err := c.Do(context.Background())
			if !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want %v", err, tt.err)
			}
			if errors.Is(err, ErrAttemptsExhausted) {
				t.Fatalf("err = %v, want no ErrAttemptsExhausted in it", err)
			}
			if res != nil {
				t.Fatalf("result = %+v, want nil", res)
			}
			if doer.calls != 1 {
				t.Fatalf("Doer called %d times, want 1", doer.calls)
			}
			if len(clock.sleeps) != 0 {
				t.Fatalf("sleeps = %v, want none", clock.sleeps)
			}
		})
	}
}

// TestHiddenTemporaryErrorExhausted checks that running out of attempts wraps
// both ErrAttemptsExhausted and the error of the last attempt.
func TestHiddenTemporaryErrorExhausted(t *testing.T) {
	first := &hbTempErr{temporary: true}
	last := &hbTempErr{temporary: true}
	doer := &hbDoer{steps: []hbStep{{err: first}, {err: last}}}
	clock := &hbClock{}
	c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, Idempotent: true, MaxAttempts: 2}

	res, err := c.Do(context.Background())
	if err == nil {
		t.Fatal("Do returned no error, want one")
	}
	if !errors.Is(err, ErrAttemptsExhausted) {
		t.Fatalf("err = %v, want one wrapping ErrAttemptsExhausted", err)
	}
	if !errors.Is(err, last) {
		t.Fatalf("err = %v, want one wrapping the error of the last attempt", err)
	}
	if res != nil {
		t.Fatalf("result = %+v, want nil", res)
	}
	if doer.calls != 2 {
		t.Fatalf("Doer called %d times, want 2", doer.calls)
	}
	hbCheckSleeps(t, clock.sleeps, DefaultBaseDelay/2)
}

// TestHiddenBackoffJitter checks the exponential backoff and the full jitter:
// the wait of the retry n is Rand.Float64() times DefaultBaseDelay << (n-1).
func TestHiddenBackoffJitter(t *testing.T) {
	tests := []struct {
		name string
		f    float64
		want []time.Duration
	}{
		{"half", 0.5, []time.Duration{DefaultBaseDelay / 2, DefaultBaseDelay, 2 * DefaultBaseDelay}},
		{"quarter", 0.25, []time.Duration{DefaultBaseDelay / 4, DefaultBaseDelay / 2, DefaultBaseDelay}},
		{"eighth", 0.125, []time.Duration{DefaultBaseDelay / 8, DefaultBaseDelay / 4, DefaultBaseDelay / 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doer := hbStatuses(503, 500, 502, 200)
			clock := &hbClock{}
			c := &Client{Doer: doer, Clock: clock, Rand: hbRand{tt.f}, Idempotent: true, MaxAttempts: 4}

			res, err := c.Do(context.Background())
			if err != nil {
				t.Fatalf("Do: %v, want no error", err)
			}
			if res == nil || res.Status != 200 {
				t.Fatalf("result = %+v, want status 200", res)
			}
			if doer.calls != 4 {
				t.Fatalf("Doer called %d times, want 4", doer.calls)
			}
			hbCheckSleeps(t, clock.sleeps, tt.want...)
		})
	}
}

// TestHiddenRetryAfter checks that a positive Retry-After of a retryable
// result is used as it is, without jitter, and that it does not stop the
// backoff from doubling.
func TestHiddenRetryAfter(t *testing.T) {
	tests := []struct {
		name  string
		f     float64
		steps []hbStep
		want  []time.Duration
	}{
		{
			"429 with two seconds then a plain 503",
			0.5,
			[]hbStep{
				{res: &Result{Status: 429, RetryAfter: 2 * time.Second}},
				{res: &Result{Status: 503}},
				{res: &Result{Status: 200}},
			},
			[]time.Duration{2 * time.Second, DefaultBaseDelay},
		},
		{
			"500 with three seconds",
			0.9,
			[]hbStep{
				{res: &Result{Status: 500, RetryAfter: 3 * time.Second}},
				{res: &Result{Status: 200}},
			},
			[]time.Duration{3 * time.Second},
		},
		{
			"a Retry-After every time is never jittered",
			0.125,
			[]hbStep{
				{res: &Result{Status: 503, RetryAfter: time.Second}},
				{res: &Result{Status: 503, RetryAfter: time.Second}},
				{res: &Result{Status: 200}},
			},
			[]time.Duration{time.Second, time.Second},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doer := &hbDoer{steps: tt.steps}
			clock := &hbClock{}
			c := &Client{Doer: doer, Clock: clock, Rand: hbRand{tt.f}, Idempotent: true, MaxAttempts: 3}

			res, err := c.Do(context.Background())
			if err != nil {
				t.Fatalf("Do: %v, want no error", err)
			}
			if res == nil || res.Status != 200 {
				t.Fatalf("result = %+v, want status 200", res)
			}
			if doer.calls != len(tt.steps) {
				t.Fatalf("Doer called %d times, want %d", doer.calls, len(tt.steps))
			}
			hbCheckSleeps(t, clock.sleeps, tt.want...)
		})
	}
}

// TestHiddenRetryAfterDate checks the HTTP date form of Retry-After: the wait
// is the time until the named instant, a date that has passed means no wait at
// all, and the date wins over the duration form.
func TestHiddenRetryAfterDate(t *testing.T) {
	t.Run("a date in the future", func(t *testing.T) {
		doer := &hbDoer{steps: []hbStep{
			{res: &Result{Status: 429, RetryAfterDate: time.Now().Add(2 * time.Second)}},
			{res: &Result{Status: 200}},
		}}
		clock := &hbClock{}
		c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.9}, Idempotent: true, MaxAttempts: 3}

		res, err := c.Do(context.Background())
		if err != nil {
			t.Fatalf("Do: %v, want no error", err)
		}
		if res == nil || res.Status != 200 {
			t.Fatalf("result = %+v, want status 200", res)
		}
		if doer.calls != 2 {
			t.Fatalf("Doer called %d times, want 2", doer.calls)
		}
		if len(clock.sleeps) != 1 {
			t.Fatalf("sleeps = %v, want one", clock.sleeps)
		}
		hbCheckSleepNear(t, clock.sleeps[0], 2*time.Second, 300*time.Millisecond)
	})

	t.Run("a date that has passed", func(t *testing.T) {
		doer := &hbDoer{steps: []hbStep{
			{res: &Result{Status: 503, RetryAfterDate: time.Now().Add(-time.Second)}},
			{res: &Result{Status: 200}},
		}}
		clock := &hbClock{}
		c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.9}, Idempotent: true, MaxAttempts: 3}

		res, err := c.Do(context.Background())
		if err != nil {
			t.Fatalf("Do: %v, want no error", err)
		}
		if res == nil || res.Status != 200 {
			t.Fatalf("result = %+v, want status 200", res)
		}
		if doer.calls != 2 {
			t.Fatalf("Doer called %d times, want 2", doer.calls)
		}
		if len(clock.sleeps) != 0 {
			t.Fatalf("sleeps = %v, want none", clock.sleeps)
		}
	})

	t.Run("the date wins over the duration", func(t *testing.T) {
		doer := &hbDoer{steps: []hbStep{
			{res: &Result{Status: 503, RetryAfter: 5 * time.Second, RetryAfterDate: time.Now().Add(time.Second)}},
			{res: &Result{Status: 200}},
		}}
		clock := &hbClock{}
		c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, Idempotent: true, MaxAttempts: 3}

		res, err := c.Do(context.Background())
		if err != nil {
			t.Fatalf("Do: %v, want no error", err)
		}
		if res == nil || res.Status != 200 {
			t.Fatalf("result = %+v, want status 200", res)
		}
		if len(clock.sleeps) != 1 {
			t.Fatalf("sleeps = %v, want one", clock.sleeps)
		}
		hbCheckSleepNear(t, clock.sleeps[0], time.Second, 300*time.Millisecond)
	})
}

// TestHiddenAttemptContext checks the context of an attempt: it is derived from
// the context of Do, it ends at the attempt timeout or at the deadline of Do,
// whichever comes first, and Do cancels it when the attempt returns.
func TestHiddenAttemptContext(t *testing.T) {
	t.Run("no deadline and no timeout", func(t *testing.T) {
		doer := &hbDeadlineDoer{}
		c := &Client{Doer: doer, Clock: &hbClock{}, Rand: hbRand{0.5}, Idempotent: true}

		if _, err := c.Do(context.Background()); err != nil {
			t.Fatalf("Do: %v", err)
		}
		if len(doer.contexts) != 1 {
			t.Fatalf("Doer called %d times, want 1", len(doer.contexts))
		}
		if _, ok := doer.contexts[0].Deadline(); ok {
			t.Fatal("the attempt context has a deadline, want none")
		}
		if err := doer.contexts[0].Err(); !errors.Is(err, context.Canceled) {
			t.Fatalf("the attempt context ended with %v, want context.Canceled after the attempt", err)
		}
	})

	t.Run("the attempt timeout", func(t *testing.T) {
		doer := &hbDeadlineDoer{}
		c := &Client{Doer: doer, Clock: &hbClock{}, Rand: hbRand{0.5}, Idempotent: true, AttemptTimeout: 300 * time.Millisecond}

		if _, err := c.Do(context.Background()); err != nil {
			t.Fatalf("Do: %v", err)
		}
		if len(doer.contexts) != 1 {
			t.Fatalf("Doer called %d times, want 1", len(doer.contexts))
		}
		hbCheckDeadlineNear(t, doer.contexts[0], 300*time.Millisecond, 150*time.Millisecond)
	})

	t.Run("the deadline of Do is nearer", func(t *testing.T) {
		deadline := time.Now().Add(300 * time.Millisecond)
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		defer cancel()

		doer := &hbDeadlineDoer{}
		c := &Client{Doer: doer, Clock: &hbClock{}, Rand: hbRand{0.5}, Idempotent: true, AttemptTimeout: 10 * time.Second}

		if _, err := c.Do(ctx); err != nil {
			t.Fatalf("Do: %v", err)
		}
		got, ok := doer.contexts[0].Deadline()
		if !ok {
			t.Fatal("the attempt context has no deadline, want the one of the context of Do")
		}
		if got.After(deadline) {
			t.Fatalf("the attempt ends at %v, after the deadline of the context of Do at %v", got, deadline)
		}
		hbCheckDeadlineNear(t, doer.contexts[0], 300*time.Millisecond, 150*time.Millisecond)
	})

	t.Run("the attempt timeout is nearer", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		doer := &hbDeadlineDoer{}
		c := &Client{Doer: doer, Clock: &hbClock{}, Rand: hbRand{0.5}, Idempotent: true, AttemptTimeout: 200 * time.Millisecond}

		if _, err := c.Do(ctx); err != nil {
			t.Fatalf("Do: %v", err)
		}
		hbCheckDeadlineNear(t, doer.contexts[0], 200*time.Millisecond, 150*time.Millisecond)
	})

	t.Run("a fresh context per attempt", func(t *testing.T) {
		doer := &hbDeadlineDoer{statuses: []int{503, 200}}
		c := &Client{Doer: doer, Clock: &hbClock{}, Rand: hbRand{0.5}, Idempotent: true, AttemptTimeout: 200 * time.Millisecond}

		if _, err := c.Do(context.Background()); err != nil {
			t.Fatalf("Do: %v", err)
		}
		if len(doer.contexts) != 2 {
			t.Fatalf("Doer called %d times, want 2", len(doer.contexts))
		}
		hbCheckDeadlineNear(t, doer.contexts[0], 200*time.Millisecond, 150*time.Millisecond)
		hbCheckDeadlineNear(t, doer.contexts[1], 200*time.Millisecond, 150*time.Millisecond)
	})
}

// TestHiddenAttemptTimeoutExpires checks that an attempt whose context ends
// before the Doer returns is the failure the Doer reports, not the context of
// Do.
func TestHiddenAttemptTimeoutExpires(t *testing.T) {
	ctx := context.Background()
	doer := &hbWaitDoer{}
	clock := &hbClock{}
	c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, Idempotent: true, MaxAttempts: 3, AttemptTimeout: 50 * time.Millisecond}

	res, err := c.Do(ctx)
	if doer.waited > time.Second {
		t.Fatalf("the attempt ran for %v, want it to end with its own timeout", doer.waited)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want one wrapping context.DeadlineExceeded", err)
	}
	if res != nil {
		t.Fatalf("result = %+v, want nil", res)
	}
	if doer.calls != 1 {
		t.Fatalf("Doer called %d times, want 1", doer.calls)
	}
	if ctx.Err() != nil {
		t.Fatalf("the context of Do ended with %v, want it untouched", ctx.Err())
	}
	if len(clock.sleeps) != 0 {
		t.Fatalf("sleeps = %v, want none", clock.sleeps)
	}
}

// TestHiddenNonIdempotent checks that a request that is not idempotent is only
// retried when the attempt failed before the request was sent.
func TestHiddenNonIdempotent(t *testing.T) {
	t.Run("a retryable status is not retried", func(t *testing.T) {
		doer := hbStatuses(503, 200)
		clock := &hbClock{}
		c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, MaxAttempts: 3}

		res, err := c.Do(context.Background())
		if err == nil {
			t.Fatal("Do returned no error, want one")
		}
		if !errors.Is(err, ErrAttemptsExhausted) {
			t.Fatalf("err = %v, want one wrapping ErrAttemptsExhausted", err)
		}
		if res == nil || res.Status != 503 {
			t.Fatalf("result = %+v, want the status of the only attempt 503", res)
		}
		if doer.calls != 1 {
			t.Fatalf("Doer called %d times, want 1", doer.calls)
		}
		if len(clock.sleeps) != 0 {
			t.Fatalf("sleeps = %v, want none", clock.sleeps)
		}
	})

	t.Run("an error that may have been sent is returned as it is", func(t *testing.T) {
		tempErr := &hbTempErr{temporary: true}
		doer := &hbDoer{steps: []hbStep{{err: tempErr}, {res: &Result{Status: 200}}}}
		clock := &hbClock{}
		c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, MaxAttempts: 3}

		res, err := c.Do(context.Background())
		if !errors.Is(err, tempErr) {
			t.Fatalf("err = %v, want %v", err, tempErr)
		}
		if errors.Is(err, ErrAttemptsExhausted) {
			t.Fatalf("err = %v, want no ErrAttemptsExhausted in it", err)
		}
		if res != nil {
			t.Fatalf("result = %+v, want nil", res)
		}
		if doer.calls != 1 {
			t.Fatalf("Doer called %d times, want 1", doer.calls)
		}
		if len(clock.sleeps) != 0 {
			t.Fatalf("sleeps = %v, want none", clock.sleeps)
		}
	})

	t.Run("an unsent temporary error is retried", func(t *testing.T) {
		unsent := &hbNotSentErr{temporary: true, notSent: true}
		doer := &hbDoer{steps: []hbStep{{err: unsent}, {res: &Result{Status: 200}}}}
		clock := &hbClock{}
		c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, MaxAttempts: 3}

		res, err := c.Do(context.Background())
		if err != nil {
			t.Fatalf("Do: %v, want no error", err)
		}
		if res == nil || res.Status != 200 {
			t.Fatalf("result = %+v, want status 200", res)
		}
		if doer.calls != 2 {
			t.Fatalf("Doer called %d times, want 2", doer.calls)
		}
		hbCheckSleeps(t, clock.sleeps, DefaultBaseDelay/2)
	})

	t.Run("an unsent error that is not temporary is returned as it is", func(t *testing.T) {
		unsent := &hbNotSentErr{temporary: false, notSent: true}
		doer := &hbDoer{steps: []hbStep{{err: unsent}, {res: &Result{Status: 200}}}}
		clock := &hbClock{}
		c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, MaxAttempts: 3}

		res, err := c.Do(context.Background())
		if !errors.Is(err, unsent) {
			t.Fatalf("err = %v, want %v", err, unsent)
		}
		if res != nil {
			t.Fatalf("result = %+v, want nil", res)
		}
		if doer.calls != 1 {
			t.Fatalf("Doer called %d times, want 1", doer.calls)
		}
	})

	t.Run("an unsent temporary error that runs out of attempts", func(t *testing.T) {
		first := &hbNotSentErr{temporary: true, notSent: true}
		last := &hbNotSentErr{temporary: true, notSent: true}
		doer := &hbDoer{steps: []hbStep{{err: first}, {err: last}}}
		clock := &hbClock{}
		c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, MaxAttempts: 2}

		res, err := c.Do(context.Background())
		if !errors.Is(err, ErrAttemptsExhausted) {
			t.Fatalf("err = %v, want one wrapping ErrAttemptsExhausted", err)
		}
		if !errors.Is(err, last) {
			t.Fatalf("err = %v, want one wrapping the error of the last attempt", err)
		}
		if res != nil {
			t.Fatalf("result = %+v, want nil", res)
		}
		if doer.calls != 2 {
			t.Fatalf("Doer called %d times, want 2", doer.calls)
		}
		hbCheckSleeps(t, clock.sleeps, DefaultBaseDelay/2)
	})

	t.Run("an idempotent request retries the status", func(t *testing.T) {
		doer := hbStatuses(503, 200)
		clock := &hbClock{}
		c := &Client{Doer: doer, Clock: clock, Rand: hbRand{0.5}, Idempotent: true, MaxAttempts: 3}

		res, err := c.Do(context.Background())
		if err != nil {
			t.Fatalf("Do: %v, want no error", err)
		}
		if res == nil || res.Status != 200 {
			t.Fatalf("result = %+v, want status 200", res)
		}
		if doer.calls != 2 {
			t.Fatalf("Doer called %d times, want 2", doer.calls)
		}
		hbCheckSleeps(t, clock.sleeps, DefaultBaseDelay/2)
	})
}

// TestHiddenContextDoneBeforeFirstAttempt checks that a context that is
// already done stops the client before it calls the Doer.
func TestHiddenContextDoneBeforeFirstAttempt(t *testing.T) {
	tests := []struct {
		name string
		ctx  func() (context.Context, context.CancelFunc)
		want error
	}{
		{"cancelled", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		}, context.Canceled},
		{"deadline exceeded", func() (context.Context, context.CancelFunc) {
			return context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		}, context.DeadlineExceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := tt.ctx()
			defer cancel()

			doer := hbStatuses(200)
			c := &Client{Doer: doer, Clock: &hbClock{}, Rand: hbRand{0.5}, Idempotent: true}

			res, err := c.Do(ctx)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want one wrapping %v", err, tt.want)
			}
			if res != nil {
				t.Fatalf("result = %+v, want nil", res)
			}
			if doer.calls != 0 {
				t.Fatalf("Doer called %d times, want 0", doer.calls)
			}
		})
	}
}

// TestHiddenContextCancelledWhileWaiting checks that a context that ends
// during a wait stops the retries and is reported to the caller.
func TestHiddenContextCancelledWhileWaiting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	doer := &hbCancelDoer{cancel: cancel}
	c := &Client{Doer: doer, Clock: &hbClock{}, Rand: hbRand{0.5}, Idempotent: true}

	res, err := c.Do(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want one wrapping context.Canceled", err)
	}
	if res != nil {
		t.Fatalf("result = %+v, want nil", res)
	}
	if doer.calls != 1 {
		t.Fatalf("Doer called %d times, want 1", doer.calls)
	}
}

// TestHiddenMaxAttempts checks that MaxAttempts bounds the number of calls and
// that a zero or negative value means DefaultMaxAttempts.
func TestHiddenMaxAttempts(t *testing.T) {
	tests := []struct {
		name        string
		maxAttempts int
		statuses    []int
		wantCalls   int
		wantStatus  int
		wantErr     bool
	}{
		{"zero is the default", 0, []int{500, 503, 429, 200}, 3, 429, true},
		{"negative is the default", -2, []int{500, 503, 429, 200}, 3, 429, true},
		{"one never retries", 1, []int{503, 200}, 1, 503, true},
		{"two", 2, []int{503, 200}, 2, 200, false},
		{"five stops at the first success", 5, []int{503, 503, 503, 200}, 4, 200, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doer := hbStatuses(tt.statuses...)
			c := &Client{Doer: doer, Clock: &hbClock{}, Rand: hbRand{0.5}, Idempotent: true, MaxAttempts: tt.maxAttempts}

			res, err := c.Do(context.Background())
			if tt.wantErr {
				if err == nil {
					t.Fatal("Do returned no error, want one")
				}
				if !errors.Is(err, ErrAttemptsExhausted) {
					t.Fatalf("err = %v, want one wrapping ErrAttemptsExhausted", err)
				}
			} else if err != nil {
				t.Fatalf("Do: %v, want no error", err)
			}
			if res == nil || res.Status != tt.wantStatus {
				t.Fatalf("result = %+v, want status %d", res, tt.wantStatus)
			}
			if doer.calls != tt.wantCalls {
				t.Fatalf("Doer called %d times, want %d", doer.calls, tt.wantCalls)
			}
		})
	}
}

// TestHiddenDefaultClockAndRand checks that a Client without a clock and
// without a source of randomness still retries.
func TestHiddenDefaultClockAndRand(t *testing.T) {
	doer := hbStatuses(503, 200)
	c := &Client{Doer: doer, Idempotent: true, MaxAttempts: 2}

	res, err := c.Do(context.Background())
	if err != nil {
		t.Fatalf("Do: %v, want no error", err)
	}
	if res == nil || res.Status != 200 {
		t.Fatalf("result = %+v, want status 200", res)
	}
	if doer.calls != 2 {
		t.Fatalf("Doer called %d times, want 2", doer.calls)
	}
}
EOF

go test ./...

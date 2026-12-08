#!/usr/bin/env bash
# Hidden checks for the rate-limiter scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > limit_hidden_test.go <<'EOF'
package limit

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// hlEpoch is the instant every test clock starts at.
var hlEpoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// hlErrSentinel is an error that is not a context error.
var hlErrSentinel = errors.New("hidden: the wait was cut short")

// hlClock is a Clock the tests drive by hand.
type hlClock struct {
	mu      sync.Mutex
	now     time.Time
	sleeps  []time.Duration
	advance bool
	err     error
}

// hlNewClock returns a clock set to the epoch.
func hlNewClock() *hlClock {
	return &hlClock{now: hlEpoch}
}

// Now returns the instant the clock is set to.
func (c *hlClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Sleep records d and returns the error of the clock. It also moves the clock
// forward by d when advance is set.
func (c *hlClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sleeps = append(c.sleeps, d)
	if c.err != nil {
		return c.err
	}
	if c.advance {
		c.now = c.now.Add(d)
	}
	return nil
}

// forward moves the clock forward by d without sleeping.
func (c *hlClock) forward(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// delays returns the delays Sleep was called with.
func (c *hlClock) delays() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.sleeps...)
}

// hlLimiter returns a limiter on a new test clock, at the epoch.
func hlLimiter(rate float64, burst int) (*Limiter, *hlClock) {
	clock := hlNewClock()
	return New(rate, burst, clock), clock
}

// hlCheckDelays fails when the recorded sleeps are not want.
func hlCheckDelays(t *testing.T, got []time.Duration, want ...time.Duration) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("Sleep called with %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Sleep called with %v, want %v", got, want)
		}
	}
}

// hlDoneContext returns the context of a done context.Context and the error it
// ends with.
func hlDoneContext(t *testing.T, canceled bool) (context.Context, error) {
	t.Helper()
	if canceled {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return ctx, context.Canceled
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	t.Cleanup(cancel)
	return ctx, context.DeadlineExceeded
}

// TestHiddenNew checks that a new limiter is full, that a nil clock is the
// real clock and that a burst of zero rejects everything.
func TestHiddenNew(t *testing.T) {
	t.Run("a new bucket is full", func(t *testing.T) {
		l, clock := hlLimiter(1, 3)
		if got := l.Rate(); got != 1 {
			t.Fatalf("Rate() = %v, want 1", got)
		}
		if got := l.Burst(); got != 3 {
			t.Fatalf("Burst() = %v, want 3", got)
		}
		if !l.AllowN(3) {
			t.Fatal("AllowN(3) on a full burst-3 limiter = false, want true")
		}
		if l.Allow() {
			t.Fatal("Allow() right after draining the burst = true, want false")
		}
		if got := clock.Now(); !got.Equal(hlEpoch) {
			t.Fatalf("the limiter moved the clock to %v, want %v", got, hlEpoch)
		}
	})

	t.Run("a nil clock is the real clock", func(t *testing.T) {
		// A token every thirty years: no test can see one accrue.
		l := New(0.000000001, 5, nil)
		if got := l.Burst(); got != 5 {
			t.Fatalf("Burst() = %v, want 5", got)
		}
		if !l.AllowN(5) {
			t.Fatal("AllowN(5) on a full burst-5 limiter with a nil clock = false, want true")
		}
		if l.Allow() {
			t.Fatal("Allow() with a nil clock = true, want false: the real clock cannot have earned a token")
		}
	})

	t.Run("burst zero", func(t *testing.T) {
		l, clock := hlLimiter(1, 0)
		if got := l.Burst(); got != 0 {
			t.Fatalf("Burst() = %v, want 0", got)
		}
		if !l.AllowN(0) {
			t.Fatal("AllowN(0) with a burst of zero = false, want true")
		}
		if l.Allow() {
			t.Fatal("Allow() with a burst of zero = true, want false")
		}
		if l.AllowN(1) {
			t.Fatal("AllowN(1) with a burst of zero = true, want false")
		}
		if d, err := l.Reserve(1); !errors.Is(err, ErrTooMany) || d != 0 {
			t.Fatalf("Reserve(1) with a burst of zero = %v, %v, want 0 and ErrTooMany", d, err)
		}
		if err := l.Wait(context.Background(), 1); !errors.Is(err, ErrTooMany) {
			t.Fatalf("Wait(1) with a burst of zero = %v, want ErrTooMany", err)
		}
		hlCheckDelays(t, clock.delays())
	})
}

// hlAllowStep is one step of an AllowN script: move the clock forward by after,
// then ask the limiter for n tokens.
type hlAllowStep struct {
	after time.Duration
	n     int
	want  bool
}

// TestHiddenAllowN checks the tokens AllowN hands out, the burst cap, the
// fractional refill and the boundary values of n.
func TestHiddenAllowN(t *testing.T) {
	tests := []struct {
		name  string
		rate  float64
		burst int
		steps []hlAllowStep
	}{
		{
			"whole rate",
			1, 3,
			[]hlAllowStep{
				{0, 3, true},
				{0, 1, false},
				{time.Second, 1, true},
				{time.Second, 3, false},
				{time.Second, 2, true},
				{10 * time.Second, 3, true},
				{0, 1, false},
				{time.Second, 1, true},
				{0, 1, false},
				{0, 4, false},
				{0, 3, false},
			},
		},
		{
			"a fractional rate",
			0.5, 2,
			[]hlAllowStep{
				{0, 2, true},
				{time.Second, 1, false},
				{time.Second, 1, true},
				{0, 1, false},
				{4 * time.Second, 2, true},
				{0, 1, false},
				{time.Second, 1, false},
			},
		},
		{
			"a rate of 2.5 tokens per second",
			2.5, 5,
			[]hlAllowStep{
				{0, 5, true},
				{500 * time.Millisecond, 1, true},
				{0, 1, false},
				{0, 4, false},
				{2 * time.Second, 5, true},
				{500 * time.Millisecond, 1, true},
				{500 * time.Millisecond, 2, false},
				{500 * time.Millisecond, 1, true},
				{0, 2, false},
			},
		},
		{
			"the burst cap drops the excess of a refill",
			100, 2,
			[]hlAllowStep{
				{0, 2, true},
				{time.Hour, 1, true},
				{0, 1, true},
				{0, 1, false},
				{time.Hour, 2, true},
			},
		},
		{
			"zero and negative n take nothing",
			1, 1,
			[]hlAllowStep{
				{0, 1, true},
				{0, 0, true},
				{0, -1, true},
				{0, 1, false},
				{time.Second, 0, true},
				{0, 1, true},
			},
		},
		{
			"n larger than the burst is never allowed",
			1, 4,
			[]hlAllowStep{
				{0, 5, false},
				{0, 4, true},
				{0, 5, false},
				{0, 1, false},
				{time.Hour, 5, false},
				{0, 4, true},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, clock := hlLimiter(tt.rate, tt.burst)
			for i, s := range tt.steps {
				clock.forward(s.after)
				if got := l.AllowN(s.n); got != s.want {
					t.Fatalf("step %d: AllowN(%d) after %v = %v, want %v", i, s.n, s.after, got, s.want)
				}
			}
		})
	}
}

// TestHiddenAllow checks that Allow is AllowN(1).
func TestHiddenAllow(t *testing.T) {
	tests := []struct {
		name  string
		rate  float64
		burst int
		steps []hlAllowStep
	}{
		{
			"burst two",
			1, 2,
			[]hlAllowStep{
				{0, 1, true},
				{0, 1, true},
				{0, 1, false},
				{time.Second, 1, true},
				{0, 1, false},
				{2 * time.Second, 1, true},
			},
		},
		{
			"a quarter of a token per second",
			0.25, 1,
			[]hlAllowStep{
				{0, 1, true},
				{time.Second, 1, false},
				{3 * time.Second, 1, true},
				{time.Millisecond, 1, false},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, clock := hlLimiter(tt.rate, tt.burst)
			for i, s := range tt.steps {
				clock.forward(s.after)
				if got := l.Allow(); got != s.want {
					t.Fatalf("step %d: Allow() after %v = %v, want %v", i, s.after, got, s.want)
				}
			}
		})
	}
}

// hlReserveStep is one step of a Reserve script: move the clock forward by
// after, then reserve n tokens.
type hlReserveStep struct {
	after     time.Duration
	n         int
	want      time.Duration
	wantError bool
}

// TestHiddenReserve checks the delay of Reserve, the tokens it takes at once,
// the deficit it allows and the error of n greater than the burst.
func TestHiddenReserve(t *testing.T) {
	tests := []struct {
		name  string
		rate  float64
		burst int
		steps []hlReserveStep
	}{
		{
			"whole rate",
			1, 3,
			[]hlReserveStep{
				{0, 1, 0, false},
				{0, 1, 0, false},
				{0, 1, 0, false},
				{0, 1, time.Second, false},
				{0, 1, 2 * time.Second, false},
				{0, 1, 3 * time.Second, false},
				{3 * time.Second, 1, time.Second, false},
			},
		},
		{
			"a fast rate",
			4, 1,
			[]hlReserveStep{
				{0, 1, 0, false},
				{0, 1, 250 * time.Millisecond, false},
				{0, 1, 500 * time.Millisecond, false},
				{time.Second, 1, 0, false},
				{0, 1, 250 * time.Millisecond, false},
			},
		},
		{
			"a fractional rate",
			0.5, 2,
			[]hlReserveStep{
				{0, 2, 0, false},
				{0, 1, 2 * time.Second, false},
				{0, 1, 4 * time.Second, false},
				{6 * time.Second, 1, 0, false},
			},
		},
		{
			"n larger than the burst leaves the bucket alone",
			1, 3,
			[]hlReserveStep{
				{0, 3, 0, false},
				{0, 4, 0, true},
				{time.Second, 3, 2 * time.Second, false},
				{0, 0, 0, false},
				{0, -2, 0, false},
			},
		},
		{
			"burst zero",
			1, 0,
			[]hlReserveStep{
				{0, 0, 0, false},
				{0, 1, 0, true},
				{0, -1, 0, false},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, clock := hlLimiter(tt.rate, tt.burst)
			for i, s := range tt.steps {
				clock.forward(s.after)
				got, err := l.Reserve(s.n)
				if s.wantError {
					if !errors.Is(err, ErrTooMany) {
						t.Fatalf("step %d: Reserve(%d) = %v, %v, want ErrTooMany", i, s.n, got, err)
					}
					if got != 0 {
						t.Fatalf("step %d: Reserve(%d) with an error = %v, want 0", i, s.n, got)
					}
					continue
				}
				if err != nil {
					t.Fatalf("step %d: Reserve(%d) = %v", i, s.n, err)
				}
				if got != s.want {
					t.Fatalf("step %d: Reserve(%d) after %v = %v, want %v", i, s.n, s.after, got, s.want)
				}
			}
		})
	}
}

// TestHiddenReserveDelayIsExact checks that the delay of a Reserve is exactly
// the deficit of the bucket at the current rate.
func TestHiddenReserveDelayIsExact(t *testing.T) {
	l, clock := hlLimiter(0.5, 4)
	if !l.AllowN(4) {
		t.Fatal("AllowN(4) on a full burst-4 limiter = false, want true")
	}
	delay, err := l.Reserve(2)
	if err != nil {
		t.Fatalf("Reserve(2) = %v", err)
	}
	if delay != 4*time.Second {
		t.Fatalf("Reserve(2) = %v, want 4s: two tokens at half a token per second", delay)
	}
	clock.forward(delay)
	if l.Allow() {
		t.Fatal("Allow() after the reserved tokens accrued = true, want false: Reserve already took them")
	}
	clock.forward(time.Second)
	if l.AllowN(1) {
		t.Fatal("AllowN(1) with half a token = true, want false")
	}
	clock.forward(time.Second)
	if !l.AllowN(1) {
		t.Fatal("AllowN(1) after two more seconds at half a token per second = false, want true")
	}
}

// TestHiddenBackwardClock checks that an instant that is not after the last one
// adds no token and moves nothing.
func TestHiddenBackwardClock(t *testing.T) {
	l, clock := hlLimiter(1, 3)
	if !l.AllowN(3) {
		t.Fatal("AllowN(3) on a full burst-3 limiter = false, want true")
	}
	clock.forward(5 * time.Second)
	if !l.AllowN(3) {
		t.Fatal("AllowN(3) after five seconds = false, want true")
	}
	clock.forward(-3 * time.Second)
	if l.Allow() {
		t.Fatal("Allow() when the clock went backwards = true, want false")
	}
	clock.forward(3 * time.Second)
	if l.Allow() {
		t.Fatal("Allow() at the instant the bucket had already reached = true, want false")
	}
	clock.forward(time.Second)
	if !l.Allow() {
		t.Fatal("Allow() a second later = false, want true")
	}
}

// TestHiddenWait checks the wait of Wait, its Sleep calls and the tokens it
// gives back when the wait is cut short.
func TestHiddenWait(t *testing.T) {
	t.Run("no wait when the tokens are there", func(t *testing.T) {
		l, clock := hlLimiter(1, 3)
		if err := l.Wait(context.Background(), 3); err != nil {
			t.Fatalf("Wait(3) = %v, want nil", err)
		}
		hlCheckDelays(t, clock.delays())
		if l.Allow() {
			t.Fatal("Allow() after waiting for the whole burst = true, want false")
		}
	})

	t.Run("waits for the delay and keeps the tokens", func(t *testing.T) {
		l, clock := hlLimiter(4, 1)
		clock.advance = true
		if !l.AllowN(1) {
			t.Fatal("AllowN(1) on a full burst-1 limiter = false, want true")
		}
		if err := l.Wait(context.Background(), 1); err != nil {
			t.Fatalf("Wait(1) = %v, want nil", err)
		}
		hlCheckDelays(t, clock.delays(), 250*time.Millisecond)
		if l.Allow() {
			t.Fatal("Allow() right after Wait took its token = true, want false")
		}
	})

	t.Run("no wait at all for n <= 0", func(t *testing.T) {
		l, clock := hlLimiter(1, 1)
		ctx, _ := hlDoneContext(t, true)
		for _, n := range []int{0, -1} {
			if err := l.Wait(ctx, n); err != nil {
				t.Fatalf("Wait(done context, %d) = %v, want nil", n, err)
			}
		}
		hlCheckDelays(t, clock.delays())
		if !l.Allow() {
			t.Fatal("Allow() after Wait(0) = false, want true: nothing was taken")
		}
	})

	t.Run("n larger than the burst wins over a done context", func(t *testing.T) {
		l, clock := hlLimiter(1, 2)
		ctx, _ := hlDoneContext(t, true)
		if err := l.Wait(ctx, 3); !errors.Is(err, ErrTooMany) {
			t.Fatalf("Wait(done context, 3) = %v, want ErrTooMany", err)
		}
		hlCheckDelays(t, clock.delays())
		if !l.AllowN(2) {
			t.Fatal("AllowN(2) after the rejected Wait = false, want true: nothing was taken")
		}
	})

	t.Run("a context that is already done", func(t *testing.T) {
		for _, canceled := range []bool{true, false} {
			name := "deadline exceeded"
			if canceled {
				name = "canceled"
			}
			t.Run(name, func(t *testing.T) {
				l, clock := hlLimiter(1, 4)
				ctx, want := hlDoneContext(t, canceled)
				if err := l.Wait(ctx, 1); err != want {
					t.Fatalf("Wait with a done context = %v, want %v as it is", err, want)
				}
				hlCheckDelays(t, clock.delays())
				if !l.AllowN(4) {
					t.Fatal("AllowN(4) after the rejected Wait = false, want true: nothing was taken")
				}
			})
		}
	})

	t.Run("an interrupted wait gives the tokens back", func(t *testing.T) {
		l, clock := hlLimiter(1, 1)
		if !l.AllowN(1) {
			t.Fatal("AllowN(1) on a full burst-1 limiter = false, want true")
		}
		clock.err = context.Canceled
		if err := l.Wait(context.Background(), 1); err != context.Canceled {
			t.Fatalf("Wait(1) = %v, want the error of Sleep as it is", err)
		}
		hlCheckDelays(t, clock.delays(), time.Second)
		if l.Allow() {
			t.Fatal("Allow() after the interrupted Wait = true, want false")
		}
		clock.forward(time.Second)
		if !l.Allow() {
			t.Fatal("Allow() a second after the interrupted Wait = false, want true: the tokens of the wait were not consumed")
		}
	})

	t.Run("a wait cut short by another error", func(t *testing.T) {
		l, clock := hlLimiter(0.5, 2)
		if !l.AllowN(2) {
			t.Fatal("AllowN(2) on a full burst-2 limiter = false, want true")
		}
		clock.err = hlErrSentinel
		if err := l.Wait(context.Background(), 1); err != hlErrSentinel {
			t.Fatalf("Wait(1) = %v, want %v as it is", err, hlErrSentinel)
		}
		hlCheckDelays(t, clock.delays(), 2*time.Second)
		if l.Allow() {
			t.Fatal("Allow() after the interrupted Wait = true, want false")
		}
		clock.forward(2 * time.Second)
		clock.err = nil
		if err := l.Wait(context.Background(), 1); err != nil {
			t.Fatalf("Wait(1) = %v, want nil", err)
		}
	})
}

// TestHiddenSetRate checks that SetRate keeps the tokens the old rate earned
// and that the elapsed time is never re-rated.
func TestHiddenSetRate(t *testing.T) {
	tests := []struct {
		name     string
		rate     float64
		newRate  float64
		burst    int
		drain    int
		before   time.Duration
		steps    []hlAllowStep
		wantRate float64
	}{
		{
			"a faster rate does not re-rate the elapsed time",
			1, 10, 10, 10, 2 * time.Second,
			[]hlAllowStep{
				{0, 10, false},
				{0, 2, true},
				{time.Second, 10, true},
				{0, 1, false},
			},
			10,
		},
		{
			"a slower rate",
			4, 1, 10, 10, time.Second,
			[]hlAllowStep{
				{0, 4, true},
				{0, 1, false},
				{time.Second, 1, true},
				{time.Second, 1, true},
				{0, 2, false},
			},
			1,
		},
		{
			"a fractional new rate",
			2, 0.5, 10, 10, 3 * time.Second,
			[]hlAllowStep{
				{0, 6, true},
				{0, 1, false},
				{2 * time.Second, 1, true},
				{0, 1, false},
			},
			0.5,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, clock := hlLimiter(tt.rate, tt.burst)
			if !l.AllowN(tt.drain) {
				t.Fatalf("AllowN(%d) on a full bucket = false, want true", tt.drain)
			}
			clock.forward(tt.before)
			l.SetRate(tt.newRate)
			if got := l.Rate(); got != tt.wantRate {
				t.Fatalf("Rate() after SetRate(%v) = %v, want %v", tt.newRate, got, tt.wantRate)
			}
			if got := l.Burst(); got != tt.burst {
				t.Fatalf("Burst() after SetRate = %v, want %v", got, tt.burst)
			}
			for i, s := range tt.steps {
				clock.forward(s.after)
				if got := l.AllowN(s.n); got != s.want {
					t.Fatalf("step %d: AllowN(%d) after %v = %v, want %v", i, s.n, s.after, got, s.want)
				}
			}
		})
	}
}

// TestHiddenConcurrent checks that the limiter is safe for concurrent use: the
// hidden check runs with -race.
func TestHiddenConcurrent(t *testing.T) {
	t.Run("Allow never hands out more than the burst", func(t *testing.T) {
		const burst = 1000
		l, clock := hlLimiter(1, burst)
		var got atomic.Int64
		var wg sync.WaitGroup
		for i := 0; i < 2*burst; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if l.Allow() {
					got.Add(1)
				}
			}()
		}
		wg.Wait()
		if got.Load() != burst {
			t.Fatalf("Allow() succeeded %d times, want %d: the clock does not move", got.Load(), burst)
		}
		hlCheckDelays(t, clock.delays())
	})

	t.Run("Reserve hands out the burst at once", func(t *testing.T) {
		const burst = 100
		l, _ := hlLimiter(1000, burst)
		var zero, delayed, errs atomic.Int64
		var wg sync.WaitGroup
		for i := 0; i < 2*burst; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				d, err := l.Reserve(1)
				if err != nil {
					errs.Add(1)
					return
				}
				if d == 0 {
					zero.Add(1)
					return
				}
				delayed.Add(1)
			}()
		}
		wg.Wait()
		if errs.Load() != 0 {
			t.Fatalf("Reserve(1) failed %d times, want none", errs.Load())
		}
		if zero.Load() != burst {
			t.Fatalf("Reserve(1) returned no delay %d times, want %d", zero.Load(), burst)
		}
		if delayed.Load() != burst {
			t.Fatalf("Reserve(1) returned a delay %d times, want %d", delayed.Load(), burst)
		}
	})

	t.Run("every method at once", func(t *testing.T) {
		const burst = 50
		l, clock := hlLimiter(1000, burst)
		var allowed, errs atomic.Int64
		var wg sync.WaitGroup
		for i := 0; i < 40; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				for k := 0; k < 25; k++ {
					switch (i + k) % 3 {
					case 0:
						if l.AllowN(1) {
							allowed.Add(1)
						}
					case 1:
						if _, err := l.Reserve(1); err != nil {
							errs.Add(1)
						}
					default:
						l.SetRate(1000)
						_ = l.Rate()
						_ = l.Burst()
					}
				}
			}(i)
		}
		wg.Wait()
		if errs.Load() != 0 {
			t.Fatalf("Reserve(1) failed %d times, want none", errs.Load())
		}
		if allowed.Load() > burst {
			t.Fatalf("AllowN(1) succeeded %d times, want at most %d: the clock does not move", allowed.Load(), burst)
		}
		hlCheckDelays(t, clock.delays())
		l.SetRate(0.5)
		if got := l.Rate(); got != 0.5 {
			t.Fatalf("Rate() = %v, want 0.5", got)
		}
	})

	t.Run("Wait at once", func(t *testing.T) {
		const burst = 20
		l, clock := hlLimiter(1000, burst)
		clock.advance = true
		var errs atomic.Int64
		var wg sync.WaitGroup
		for i := 0; i < 40; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := l.Wait(context.Background(), 1); err != nil {
					errs.Add(1)
				}
			}()
		}
		wg.Wait()
		if errs.Load() != 0 {
			t.Fatalf("Wait(1) failed %d times, want none", errs.Load())
		}
	})
}
EOF

go test -race ./...

#!/usr/bin/env bash
# Hidden checks for the lru-ttl-cache scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > cache_hidden_test.go <<'EOF'
package cache

import (
	"strconv"
	"sync"
	"testing"
	"time"
)

// hxClock is a clock the tests move by hand.
type hxClock struct {
	mu  sync.Mutex
	now time.Time
}

// Now returns the time of the clock.
func (c *hxClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the clock by d.
func (c *hxClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// hxNewClock returns a clock at a fixed instant.
func hxNewClock() *hxClock {
	return &hxClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

// hxRec records the evictions of one cache.
type hxRec struct {
	mu  sync.Mutex
	evs []Eviction[string, int]
}

// add records ev.
func (r *hxRec) add(ev Eviction[string, int]) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.evs = append(r.evs, ev)
}

// drain returns the recorded evictions and forgets them.
func (r *hxRec) drain() []Eviction[string, int] {
	r.mu.Lock()
	defer r.mu.Unlock()
	evs := r.evs
	r.evs = nil
	return evs
}

// hxCache returns a string/int cache with the recorder attached.
func hxCache(capacity int, clk Clock) (*Cache[string, int], *hxRec) {
	rec := &hxRec{}
	c := &Cache[string, int]{Capacity: capacity, Clock: clk}
	c.OnEvict = rec.add
	return c, rec
}

// hxEv builds a string/int eviction.
func hxEv(key string, value int, reason EvictionReason) Eviction[string, int] {
	return Eviction[string, int]{Key: key, Value: value, Reason: reason}
}

// hxCheckEvictions fails when the recorded evictions are not the wanted ones.
func hxCheckEvictions(t *testing.T, got []Eviction[string, int], want ...Eviction[string, int]) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("evictions = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("evictions = %v, want %v", got, want)
		}
	}
}

// hxCheckLen fails when Len is not want.
func hxCheckLen(t *testing.T, c *Cache[string, int], want int) {
	t.Helper()
	if got := c.Len(); got != want {
		t.Fatalf("Len = %d, want %d", got, want)
	}
}

// hxGet fails unless Get finds want under k.
func hxGet(t *testing.T, c *Cache[string, int], k string, want int) {
	t.Helper()
	got, ok := c.Get(k)
	if !ok || got != want {
		t.Fatalf("Get(%q) = %d, %v, want %d, true", k, got, ok, want)
	}
}

// hxMiss fails when Get finds k.
func hxMiss(t *testing.T, c *Cache[string, int], k string) {
	t.Helper()
	if got, ok := c.Get(k); ok {
		t.Fatalf("Get(%q) = %d, true, want the zero value and false", k, got)
	}
}

// TestHiddenGetAndSet checks the plain cases: a miss, a hit, another pair of
// key and value types, the zero value of the cache and the ttls that never
// expire.
func TestHiddenGetAndSet(t *testing.T) {
	t.Run("an absent key", func(t *testing.T) {
		c, rec := hxCache(0, hxNewClock())
		hxMiss(t, c, "nope")
		hxCheckLen(t, c, 0)
		hxCheckEvictions(t, rec.drain())
	})

	t.Run("a stored key", func(t *testing.T) {
		c, rec := hxCache(0, hxNewClock())
		c.Set("a", 1, 0)
		hxGet(t, c, "a", 1)
		hxCheckLen(t, c, 1)
		hxCheckEvictions(t, rec.drain())
	})

	t.Run("another pair of key and value types", func(t *testing.T) {
		c := &Cache[int, string]{Capacity: 1, Clock: hxNewClock()}
		c.Set(7, "seven", 0)
		if got, ok := c.Get(7); !ok || got != "seven" {
			t.Fatalf("Get(7) = %q, %v, want \"seven\", true", got, ok)
		}
		c.Set(8, "eight", 0)
		if got, ok := c.Get(7); ok {
			t.Fatalf("Get(7) = %q after the capacity eviction, want a miss", got)
		}
		if got := c.Len(); got != 1 {
			t.Fatalf("Len = %d, want 1", got)
		}
	})

	t.Run("a ttl of zero or less never expires", func(t *testing.T) {
		for _, ttl := range []time.Duration{0, -time.Second, -time.Hour} {
			t.Run(ttl.String(), func(t *testing.T) {
				clk := hxNewClock()
				c, rec := hxCache(0, clk)
				c.Set("a", 1, ttl)
				clk.Advance(1000 * time.Hour)
				hxGet(t, c, "a", 1)
				hxCheckLen(t, c, 1)
				hxCheckEvictions(t, rec.drain())
			})
		}
	})

	t.Run("the zero value of the cache", func(t *testing.T) {
		var c Cache[string, int]
		hxCheckLen(t, &c, 0)
		hxMiss(t, &c, "a")
		c.Set("a", 1, 0)
		hxGet(t, &c, "a", 1)
		c.Delete("a")
		hxMiss(t, &c, "a")
	})

	t.Run("a nil clock and a nil OnEvict", func(t *testing.T) {
		c := &Cache[string, int]{Capacity: 1}
		c.Set("a", 1, time.Hour)
		hxGet(t, c, "a", 1)
		c.Set("b", 2, time.Hour) // must not panic without a callback
		hxCheckLen(t, c, 1)
		hxMiss(t, c, "a")
	})
}

// TestHiddenTTLExpiresAtTheDeadline checks that an entry is live until its
// deadline and expired at exactly its deadline.
func TestHiddenTTLExpiresAtTheDeadline(t *testing.T) {
	for _, ttl := range []time.Duration{time.Nanosecond, time.Second, 250 * time.Millisecond, 3 * time.Hour} {
		t.Run(ttl.String(), func(t *testing.T) {
			clk := hxNewClock()
			c, rec := hxCache(0, clk)
			c.Set("a", 7, ttl)

			clk.Advance(ttl - time.Nanosecond)
			hxGet(t, c, "a", 7)
			hxCheckLen(t, c, 1)
			hxCheckEvictions(t, rec.drain())

			clk.Advance(time.Nanosecond)
			hxCheckLen(t, c, 0)
			hxCheckEvictions(t, rec.drain())

			hxMiss(t, c, "a")
			hxCheckEvictions(t, rec.drain(), hxEv("a", 7, ReasonExpired))
			hxCheckLen(t, c, 0)
			hxMiss(t, c, "a")
			hxCheckEvictions(t, rec.drain())
		})
	}
}

// TestHiddenGetDoesNotExtendTheDeadline checks that reading an entry does not
// push its deadline.
func TestHiddenGetDoesNotExtendTheDeadline(t *testing.T) {
	clk := hxNewClock()
	c, rec := hxCache(0, clk)
	c.Set("a", 1, 2*time.Second)

	clk.Advance(time.Second)
	hxGet(t, c, "a", 1)
	hxCheckEvictions(t, rec.drain())

	clk.Advance(time.Second)
	hxMiss(t, c, "a")
	hxCheckEvictions(t, rec.drain(), hxEv("a", 1, ReasonExpired))
}

// TestHiddenCapacityEvictsTheLeastRecentlyUsed checks the order of recency,
// the capacity bound and the reporting of capacity evictions.
func TestHiddenCapacityEvictsTheLeastRecentlyUsed(t *testing.T) {
	t.Run("a Get refreshes recency", func(t *testing.T) {
		clk := hxNewClock()
		c, rec := hxCache(2, clk)
		c.Set("a", 1, 0)
		c.Set("b", 2, 0)
		hxGet(t, c, "a", 1)
		hxCheckEvictions(t, rec.drain())

		c.Set("c", 3, 0)
		hxCheckEvictions(t, rec.drain(), hxEv("b", 2, ReasonCapacity))
		hxCheckLen(t, c, 2)
		hxGet(t, c, "a", 1)
		hxGet(t, c, "c", 3)
		hxMiss(t, c, "b")
		hxCheckEvictions(t, rec.drain())
	})

	t.Run("a Len refreshes nothing", func(t *testing.T) {
		clk := hxNewClock()
		c, rec := hxCache(2, clk)
		c.Set("a", 1, 0)
		c.Set("b", 2, 0)
		hxCheckLen(t, c, 2)
		hxCheckEvictions(t, rec.drain())

		c.Set("c", 3, 0)
		hxCheckEvictions(t, rec.drain(), hxEv("a", 1, ReasonCapacity))
		hxCheckLen(t, c, 2)
		hxGet(t, c, "b", 2)
		hxGet(t, c, "c", 3)
	})

	t.Run("a Set refreshes recency", func(t *testing.T) {
		clk := hxNewClock()
		c, rec := hxCache(2, clk)
		c.Set("a", 1, 0)
		c.Set("b", 2, 0)
		c.Set("a", 9, 0)
		hxCheckEvictions(t, rec.drain(), hxEv("a", 1, ReasonReplaced))

		c.Set("c", 3, 0)
		hxCheckEvictions(t, rec.drain(), hxEv("b", 2, ReasonCapacity))
		hxGet(t, c, "a", 9)
		hxGet(t, c, "c", 3)
	})

	t.Run("one eviction per over-capacity entry", func(t *testing.T) {
		clk := hxNewClock()
		c, rec := hxCache(2, clk)
		c.Set("a", 1, 0)
		c.Set("b", 2, 0)
		hxCheckEvictions(t, rec.drain())

		c.Set("c", 3, 0)
		hxCheckEvictions(t, rec.drain(), hxEv("a", 1, ReasonCapacity))
		c.Set("d", 4, 0)
		hxCheckEvictions(t, rec.drain(), hxEv("b", 2, ReasonCapacity))
		c.Set("e", 5, 0)
		hxCheckEvictions(t, rec.drain(), hxEv("c", 3, ReasonCapacity))
		hxCheckLen(t, c, 2)
		hxGet(t, c, "d", 4)
		hxGet(t, c, "e", 5)
	})

	t.Run("a replacement does not evict for capacity", func(t *testing.T) {
		clk := hxNewClock()
		c, rec := hxCache(2, clk)
		c.Set("a", 1, 0)
		c.Set("b", 2, 0)
		hxCheckEvictions(t, rec.drain())

		c.Set("a", 9, 0)
		hxCheckEvictions(t, rec.drain(), hxEv("a", 1, ReasonReplaced))
		hxCheckLen(t, c, 2)
		hxGet(t, c, "a", 9)
		hxGet(t, c, "b", 2)
	})

	t.Run("zero or negative Capacity means no bound", func(t *testing.T) {
		for _, capacity := range []int{0, -3} {
			t.Run(strconv.Itoa(capacity), func(t *testing.T) {
				clk := hxNewClock()
				c, rec := hxCache(capacity, clk)
				for i := 0; i < 100; i++ {
					c.Set(strconv.Itoa(i), i, 0)
				}
				hxCheckLen(t, c, 100)
				hxCheckEvictions(t, rec.drain())
			})
		}
	})

	t.Run("lowering Capacity is honoured by the next Set", func(t *testing.T) {
		clk := hxNewClock()
		c, rec := hxCache(3, clk)
		c.Set("a", 1, 0)
		c.Set("b", 2, 0)
		c.Set("c", 3, 0)
		hxCheckEvictions(t, rec.drain())

		c.Capacity = 1
		c.Set("d", 4, 0)
		hxCheckEvictions(t, rec.drain(),
			hxEv("a", 1, ReasonCapacity),
			hxEv("b", 2, ReasonCapacity),
			hxEv("c", 3, ReasonCapacity),
		)
		hxCheckLen(t, c, 1)
		hxGet(t, c, "d", 4)
		hxCheckEvictions(t, rec.drain())
	})

	t.Run("a replacement still evicts when the cache is over Capacity", func(t *testing.T) {
		clk := hxNewClock()
		c, rec := hxCache(3, clk)
		c.Set("a", 1, 0)
		c.Set("b", 2, 0)
		c.Set("c", 3, 0)
		hxCheckEvictions(t, rec.drain())

		c.Capacity = 1
		c.Set("a", 9, 0)
		hxCheckEvictions(t, rec.drain(),
			hxEv("a", 1, ReasonReplaced),
			hxEv("b", 2, ReasonCapacity),
			hxEv("c", 3, ReasonCapacity),
		)
		hxCheckLen(t, c, 1)
		hxGet(t, c, "a", 9)
	})
}

// TestHiddenExpiredEntriesLeaveLazily checks that expired entries count as
// absent for Get, Len and the capacity while only their own key removes them.
func TestHiddenExpiredEntriesLeaveLazily(t *testing.T) {
	t.Run("Len counts only the live entries", func(t *testing.T) {
		clk := hxNewClock()
		c, rec := hxCache(0, clk)
		c.Set("a", 1, time.Second)
		c.Set("b", 2, 0)
		clk.Advance(time.Second)

		hxCheckLen(t, c, 1)
		hxCheckLen(t, c, 1)
		hxCheckEvictions(t, rec.drain())
		hxGet(t, c, "b", 2)
		hxCheckLen(t, c, 1)

		hxMiss(t, c, "a")
		hxCheckEvictions(t, rec.drain(), hxEv("a", 1, ReasonExpired))
		hxCheckLen(t, c, 1)
	})

	t.Run("a Set of another key leaves an expired entry alone", func(t *testing.T) {
		clk := hxNewClock()
		c, rec := hxCache(0, clk)
		c.Set("a", 1, time.Second)
		clk.Advance(time.Second)

		c.Set("b", 2, 0)
		hxCheckEvictions(t, rec.drain())
		hxCheckLen(t, c, 1)

		hxMiss(t, c, "a")
		hxCheckEvictions(t, rec.drain(), hxEv("a", 1, ReasonExpired))
	})

	t.Run("capacity counts only the live entries", func(t *testing.T) {
		clk := hxNewClock()
		c, rec := hxCache(1, clk)
		c.Set("a", 1, time.Second)
		clk.Advance(time.Second)

		c.Set("b", 2, 0)
		hxCheckEvictions(t, rec.drain())
		hxCheckLen(t, c, 1)
		hxGet(t, c, "b", 2)

		hxMiss(t, c, "a")
		hxCheckEvictions(t, rec.drain(), hxEv("a", 1, ReasonExpired))
		hxCheckLen(t, c, 1)
	})

	t.Run("an expired Get does not refresh anything", func(t *testing.T) {
		clk := hxNewClock()
		c, rec := hxCache(2, clk)
		c.Set("a", 1, time.Second)
		c.Set("b", 2, 0)
		clk.Advance(time.Second)

		hxMiss(t, c, "a")
		c.Set("c", 3, 0)
		hxCheckEvictions(t, rec.drain(), hxEv("a", 1, ReasonExpired))
		hxCheckLen(t, c, 2)
		hxGet(t, c, "b", 2)
		hxGet(t, c, "c", 3)
	})
}

// TestHiddenReplaced checks the reporting and the timing of a replacement.
func TestHiddenReplaced(t *testing.T) {
	t.Run("a Set reports the old value", func(t *testing.T) {
		clk := hxNewClock()
		c, rec := hxCache(0, clk)
		c.Set("a", 1, 0)
		c.Set("a", 2, 0)
		hxCheckLen(t, c, 1)
		hxCheckEvictions(t, rec.drain(), hxEv("a", 1, ReasonReplaced))
		hxGet(t, c, "a", 2)

		c.Set("a", 2, 0)
		hxCheckEvictions(t, rec.drain(), hxEv("a", 2, ReasonReplaced))
	})

	t.Run("a replacement stores its ttl", func(t *testing.T) {
		clk := hxNewClock()
		c, rec := hxCache(0, clk)
		c.Set("a", 1, time.Hour)
		c.Set("a", 2, time.Second)
		hxCheckEvictions(t, rec.drain(), hxEv("a", 1, ReasonReplaced))

		clk.Advance(time.Second)
		hxMiss(t, c, "a")
		hxCheckEvictions(t, rec.drain(), hxEv("a", 2, ReasonExpired))
	})

	t.Run("an expired entry that Set replaces is reported as replaced", func(t *testing.T) {
		clk := hxNewClock()
		c, rec := hxCache(0, clk)
		c.Set("a", 1, time.Second)
		clk.Advance(2 * time.Second)

		c.Set("a", 5, 0)
		hxCheckEvictions(t, rec.drain(), hxEv("a", 1, ReasonReplaced))
		hxGet(t, c, "a", 5)
		hxCheckLen(t, c, 1)
	})
}

// TestHiddenDelete checks Delete: it reports a live entry, an absent key and
// an expired entry.
func TestHiddenDelete(t *testing.T) {
	clk := hxNewClock()
	c, rec := hxCache(0, clk)

	c.Delete("a")
	hxCheckEvictions(t, rec.drain())
	hxCheckLen(t, c, 0)

	c.Set("a", 1, 0)
	c.Delete("a")
	hxCheckEvictions(t, rec.drain(), hxEv("a", 1, ReasonDeleted))
	hxCheckLen(t, c, 0)
	hxMiss(t, c, "a")
	hxCheckEvictions(t, rec.drain())

	c.Set("b", 2, time.Second)
	clk.Advance(time.Second)
	c.Delete("b")
	hxCheckEvictions(t, rec.drain(), hxEv("b", 2, ReasonDeleted))
	hxCheckLen(t, c, 0)
	hxMiss(t, c, "b")
	hxCheckEvictions(t, rec.drain())
}

// TestHiddenOnEvictRunsOutsideTheLock checks that a callback runs outside the
// lock: the calls it makes into the cache must not block.
func TestHiddenOnEvictRunsOutsideTheLock(t *testing.T) {
	tests := []struct {
		name      string
		wantLen   int
		evictions int
		run       func(c *Cache[string, int], clk *hxClock)
	}{
		{
			"a capacity eviction",
			1, 1,
			func(c *Cache[string, int], clk *hxClock) {
				c.Set("a", 1, 0)
				c.Set("b", 2, 0)
			},
		},
		{
			"a replacement",
			1, 1,
			func(c *Cache[string, int], clk *hxClock) {
				c.Set("a", 1, 0)
				c.Set("a", 2, 0)
			},
		},
		{
			"an expired entry",
			0, 1,
			func(c *Cache[string, int], clk *hxClock) {
				c.Set("a", 1, time.Second)
				clk.Advance(time.Second)
				c.Get("a")
			},
		},
		{
			"a deleted entry",
			0, 1,
			func(c *Cache[string, int], clk *hxClock) {
				c.Set("a", 1, 0)
				c.Delete("a")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clk := hxNewClock()
			c := &Cache[string, int]{Capacity: 1, Clock: clk}
			lens := make(chan int, 8)
			calls := 0
			c.OnEvict = func(ev Eviction[string, int]) {
				calls++
				_, _ = c.Get("b")
				lens <- c.Len()
			}

			done := make(chan struct{})
			go func() {
				defer close(done)
				tt.run(c, clk)
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("the call did not return: OnEvict looks like it runs under the lock")
			}

			if calls != tt.evictions {
				t.Fatalf("OnEvict called %d times, want %d", calls, tt.evictions)
			}
			close(lens)
			for got := range lens {
				if got != tt.wantLen {
					t.Fatalf("Len inside OnEvict = %d, want %d", got, tt.wantLen)
				}
			}
		})
	}
}

// TestHiddenConcurrentUse checks that the cache survives many goroutines
// hammering it: it runs under the race detector.
func TestHiddenConcurrentUse(t *testing.T) {
	const capacity = 8

	clk := hxNewClock()
	c := &Cache[string, int]{Capacity: capacity, Clock: clk}

	var mu sync.Mutex
	evictions := 0
	c.OnEvict = func(ev Eviction[string, int]) {
		switch ev.Reason {
		case ReasonCapacity, ReasonExpired, ReasonReplaced, ReasonDeleted:
		default:
			t.Errorf("OnEvict reason = %q, want one of the four reasons", ev.Reason)
		}
		mu.Lock()
		evictions++
		mu.Unlock()
	}

	stop := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				clk.Advance(time.Millisecond)
			}
		}
	}()

	const goroutines = 8
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				k := strconv.Itoa((g*7 + i) % 24)
				switch i % 4 {
				case 0:
					c.Set(k, i, 0)
				case 1:
					c.Set(k, i, 2*time.Millisecond)
				case 2:
					c.Get(k)
				default:
					c.Delete(k)
				}
				if i%64 == 0 {
					if got := c.Len(); got > capacity {
						t.Errorf("Len = %d during concurrent use, want at most %d", got, capacity)
					}
				}
			}
		}(g)
	}
	wg.Wait()
	close(stop)
	<-stopped

	if got := c.Len(); got > capacity {
		t.Fatalf("Len = %d after concurrent use, want at most %d", got, capacity)
	}
	mu.Lock()
	got := evictions
	mu.Unlock()
	t.Logf("evictions during concurrent use: %d", got)
}
EOF

go test -race ./...

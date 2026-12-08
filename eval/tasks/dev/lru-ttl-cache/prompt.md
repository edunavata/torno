# Make the cache a size-bounded LRU with per-entry TTLs

`cache.go` holds a `Cache` that is a plain `map`: it never expires an entry,
it grows without bound, and it never calls `OnEvict`. `evict.go` holds the rest
of the API of the package.

Make the cache a size-bounded LRU cache with per-entry TTLs, an injectable
clock and eviction callbacks. The exported names, types, fields and signatures
of the package (`Cache`, `Clock`, `Eviction`, `EvictionReason`, `ReasonCapacity`,
`ReasonExpired`, `ReasonReplaced`, `ReasonDeleted`, `Get`, `Set`, `Len`,
`Delete`) keep their meaning; the hidden tests use them as they are. The
implementation is the only thing that changes.

The API:

- `Clock` has one method, `Now() time.Time`. A nil `Clock` means the real clock
  (`time.Now`).
- `EvictionReason` is a string. `ReasonCapacity`, `ReasonExpired`,
  `ReasonReplaced` and `ReasonDeleted` hold exactly `"capacity"`, `"expired"`,
  `"replaced"` and `"deleted"`.
- `Eviction[K, V]` has the fields `Key K`, `Value V` and `Reason EvictionReason`.
- `Cache[K comparable, V any]` has the fields `Capacity int`, `Clock Clock` and
  `OnEvict func(Eviction[K, V])`, and the methods `Get(k K) (V, bool)`,
  `Set(k K, v V, ttl time.Duration)`, `Len() int` and `Delete(k K)`.
- The zero value of `Cache` is usable: no bound, the real clock, no callback.
  A cache built as a struct literal with the fields it needs works the same
  way.
- A nil `OnEvict` means no callback at all.

Order of recency:

- The cache orders its entries by last use: the most recently used entry first,
  the least recently used one last.
- `Set` makes `k` the most recently used entry, whether it inserted or replaced
  the entry.
- `Get` makes `k` the most recently used entry only when the entry it finds
  under `k` is live. A `Get` that does not find a live entry changes no order.
- `Len` changes no order and removes nothing.

Capacity:

- `Capacity` is the greatest number of live entries the cache may hold. Zero or
  negative means no bound.
- `Set` reads `Capacity` every time, so lowering the field makes the next `Set`
  evict.
- After a `Set` has stored its entry, when `Capacity` is positive, the cache
  evicts live entries, least recently used first, until the number of live
  entries is at most `Capacity`. Every one of them is reported with
  `ReasonCapacity`, so one `Set` may report several capacity evictions.
- Capacity eviction considers live entries only: it never removes an expired
  entry and never reports one.
- A `Set` that replaces an entry does not change the number of live entries,
  but it still evicts after the replacement when the cache is over `Capacity`.

Time to live and expiry:

- `Set` records the deadline `Clock.Now().Add(ttl)` when `ttl` is positive. A
  `ttl` of zero or less means the entry never expires.
- An entry is live until its deadline; it is expired when the clock is at or
  after it, that is, when `!Clock.Now().Before(deadline)`. At exactly the
  deadline the entry is already expired.
- `Get` on an expired entry is a miss: it returns the zero value of `V` and
  `false`, and it removes the entry, reporting it with `ReasonExpired`.
- `Get` does not extend the deadline: the time to live of an entry is fixed by
  the `Set` that stored it, however often the entry is read.
- `Len` reports the number of live entries. It removes nothing and reports
  nothing, so a `Len` alone may be smaller than the number of entries the cache
  still holds.
- Expired entries leave the cache lazily, only when their own key is touched:
  by `Get(k)`, by `Set(k, ...)` and by `Delete(k)`. A `Set` of another key and a
  `Len` leave them where they are: the cache may hold expired entries, and it
  counts and reports them only when their own key is touched.
- A `Set(k, ...)` that finds an entry under `k` replaces it, and it reports that
  entry with `ReasonReplaced` even when the entry had already expired: a
  replacement is not an expiry, and only a `Get` reports `ReasonExpired`. A
  `Delete(k)` of an expired entry reports it with `ReasonDeleted`, like a live
  one.

Callbacks:

- `OnEvict`, when it is not nil, is called exactly once for every entry that
  leaves the cache, with that entry: its key, the value it held (for a
  replacement, the old value) and the reason.
- The four reasons: `ReasonCapacity` when the cache was over its capacity,
  `ReasonExpired` when a `Get` found the entry expired, `ReasonReplaced` when a
  `Set` stored a new entry under the same key (the entry it replaced, live or
  expired), `ReasonDeleted` when `Delete` removed the entry.
- `OnEvict` is called outside the lock, after the cache has been updated, so
  the callback may call any method of the cache. The callbacks of one `Set` run
  in the order the entries left it: first the replacement, then the capacity
  evictions, from the least recently used one on.
- Nothing left, no callback: a `Get` of a key the cache does not hold, a
  `Delete` of a key the cache does not hold and a `Len` report nothing.

Concurrency:

- Every method of `Cache` is safe for concurrent use by many goroutines. The
  hidden tests run the scenario with the race detector (`go test -race`).
- A `Clock` may be used by many goroutines, and the cache may call it while it
  holds its own lock.

Examples:

- `c := &cache.Cache[string, int]{Capacity: 2, Clock: clk}`; `c.Set("a", 1, 0)`;
  `c.Set("b", 2, 0)`; `c.Get("a")` finds `1`, so `"a"` is the most recently
  used one and `c.Set("c", 3, 0)` reports one eviction of `{Key: "b", Value: 2,
  Reason: ReasonCapacity}`; `c.Len()` is 2 and `c.Get("b")` is a miss. With a
  `c.Len()` instead of the `c.Get("a")`, `"a"` is still the least recently used
  entry and the eviction is `{"a", 1, ReasonCapacity}`.
- `c.Set("a", 1, time.Second)`, then the clock moves exactly one second on:
  `c.Get("a")` returns the zero value and `false` and reports
  `{"a", 1, ReasonExpired}`. With the clock moved 999 ms on, `c.Get("a")`
  returns `1` and `true`.
- `c.Set("a", 1, 0)` then `c.Set("a", 2, 0)` holds one entry and reports
  `{"a", 1, ReasonReplaced}`; `c.Get("a")` returns `2`. Storing the same value
  again still reports `{"a", 2, ReasonReplaced}`.
- `c.Set("a", 1, time.Second)`, the clock moves two seconds on, then
  `c.Set("a", 5, 0)` reports `{"a", 1, ReasonReplaced}` and no expiry;
  `c.Get("a")` returns `5`.
- `Capacity: 1`; `c.Set("a", 1, time.Second)`; the clock moves one second on;
  `c.Set("b", 2, 0)` reports nothing (the entry under `"a"` is not live, so the
  cache is not over its capacity) and `c.Len()` is 1; `c.Get("a")` then reports
  `{"a", 1, ReasonExpired}`.
- `c.Delete("a")` on a cache holding `"a"` reports `{"a", 1,
  ReasonDeleted}`; a second `c.Delete("a")` reports nothing.
- `Capacity: 3` with `"a"`, `"b"` and `"c"` stored, then `c.Capacity = 1` and
  `c.Set("d", 4, 0)`: three evictions, `{"a", ...}`, `{"b", ...}` and
  `{"c", ...}`, all with `ReasonCapacity`, and `Len` is 1.
- A `ttl` of `-time.Second`, and a nil `Clock` with `ttl: time.Hour`, both hold
  their entry for ever: a `Get` a long time later still finds it.
- `var c cache.Cache[string, int]` works: `c.Set("a", 1, 0)`, `c.Get("a")`,
  `c.Len()` and `c.Delete("a")` behave like the examples above.
- `c.Set("a", 1, 2*time.Second)`, the clock moves one second on, `c.Get("a")`
  returns `1`, the clock moves one further second on: `c.Get("a")` is a miss
  and reports `{"a", 1, ReasonExpired}`, because the read did not extend the
  deadline.
- `Capacity: 2`; `c.Set("a", 1, time.Second)`; `c.Set("b", 2, 0)`; the clock
  moves one second on; `c.Get("a")` is a miss with the eviction
  `{"a", 1, ReasonExpired}`; `c.Set("c", 3, 0)` reports nothing, because the
  cache then holds the two live entries `"b"` and `"c"`.

Keep the module building with `go build ./...` and add no dependencies.

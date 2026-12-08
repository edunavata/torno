# A k-way merging iterator and compaction for `kv`

The package `kv` (`entry.go`, `store.go`) keeps a tiny in-memory key/value
store with versions. `merge.go` declares the merge API and implements none of
it: every function and method is a stub. Implement it.

The exported API keeps its shape and its names; the hidden tests use them as
they are:

```go
type Entry struct {
	Key       string
	Seq       uint64
	Value     []byte
	Tombstone bool
}

type Source []Entry

type Options struct {
	Start    *string // inclusive lower bound, nil means none
	End      *string // exclusive upper bound, nil means none
	Snapshot uint64  // zero means no snapshot
}

func NewIterator(sources []Source, opt Options) *Iterator
func (it *Iterator) Next() bool
func (it *Iterator) Seek(key string) bool
func (it *Iterator) Key() string
func (it *Iterator) Value() []byte
func (it *Iterator) Err() error

func Compact(sources []Source, bottom bool) (Source, error)
```

The store keeps its behaviour: do not change `NewStore`, `Put`, `Delete`, `Get`
or `Snapshot`.

## Sources

- A `Source` is one sorted run of entries. Its entries are ordered by `Key`
  ascending, and the entries that share a `Key` are ordered by `Seq`
  descending. No two entries of one source share a `Key` and a `Seq`.
- `Seq` is at least 1: an entry whose `Seq` is 0 makes its source invalid.
- Keys are byte strings compared like Go strings, so `"10" < "9"`. A key may be
  empty, and the empty key sorts before every other key.
- A value may be empty. `Tombstone` alone decides whether an entry is a
  deletion, so an entry with an empty value and `Tombstone` false is a regular
  value.
- Sources are never modified by this package. The entries of several sources
  may hold different versions of the same key, the same `Seq` included.
- A `nil` source and an empty source are valid and contribute nothing.

## Merging

`NewIterator` builds an iterator over `sources`. Every key that has at least
one visible entry is yielded at most once, in ascending key order, and the
entry that wins for a key is the one with the highest `Seq` among the visible
entries of that key in all sources. On equal `Seq` the entry of the source
that comes first in the `sources` slice wins, even when the two entries differ
in `Value` or in `Tombstone`.

- A key whose winning entry is a tombstone is not yielded at all; the keys
  after it are.
- `Value` returns the value of the winning entry, which is the source's slice,
  not a copy.
- `Key` and `Value` are only meaningful after `Next` or `Seek` returned true.
- `Next` returns false when no key is left. It returns false again when it is
  called after it already returned false.
- `Err` returns nil while the iterator is healthy, including when `Next`
  returned false because the keys simply ran out.
- `NewIterator` does not look at the entries. The first `Next` or `Seek` does.
- `NewIterator` does not position the iterator at the first key: a fresh
  iterator needs `Next` or `Seek` to yield anything.

Examples, with

```go
sources := []Source{
	{{Key: "a", Seq: 5, Tombstone: true}, {Key: "b", Seq: 2, Value: []byte("b2")}},
	{{Key: "a", Seq: 3, Value: []byte("a3")}, {Key: "c", Seq: 9, Value: []byte("c9")}},
}
```

- `NewIterator(sources, Options{})` yields `b`/`b2` and `c`/`c9`: the tombstone
  of `a` at seq 5 wins, so `a` is hidden.
- With the same sources and `{Key: "k", Seq: 7, Value: []byte("first")}` in the
  first source and `{Key: "k", Seq: 7, Value: []byte("second")}` in the second
  one, `NewIterator` yields `first`.

## The key range

In the examples below `ptr("c")` stands for a pointer to `"c"`, as in
`func ptr(s string) *string { return &s }`.

`Options.Start` and `Options.End` bound the keys the iterator yields: a key `k`
is in range when `Start` is nil or `k >= *Start`, and `End` is nil or
`k < *End`. `Start` is inclusive, `End` is exclusive.

- Entries outside the range are never yielded, and they take no part in the
  winner: a source that only holds versions of an out-of-range key contributes
  nothing.
- `Start` and `End` need not be keys of any source.
- A range that matches nothing is not an error. `*Start > *End` and
  `*Start == *End` simply yield no key, and `*Start == *End` is not the same as
  no range at all.

Example: with the sources of the example above, `Options{End: ptr("c")}` yields
only `b`/`b2`, and `Options{Start: ptr("b"), End: ptr("bb")}` yields only
`b`/`b2`.

## The snapshot

An entry is visible when `Options.Snapshot` is 0 or when its `Seq` is at most
`Options.Snapshot`. An entry that is not visible does not exist for any rule of
this package: it takes no part in the winner and it is not yielded.

- `Snapshot` 0 means no limit: every entry is visible.
- The winner of a key is its highest `Seq` among the visible entries of that
  key. A key whose newest visible entry is a tombstone is hidden, and a key
  with no visible entry at all is hidden.

Examples:

- With the sources of the example above and `Options{Snapshot: 4}`, `a` is
  yielded again as `a3`: the tombstone at seq 5 is not visible, so the value at
  seq 3 wins.
- `{Options{Snapshot: 3}}` over a key with a tombstone at seq 5 and no other
  entry hides the key, while `{Options{Snapshot: 5}}` over a key with a
  tombstone at seq 5 and a value at seq 3 hides it too: the tombstone is the
  winner and it is a tombstone.
- `{Options{Snapshot: 7}}` over `{Key: "k", Seq: 7, Value: []byte("x")}` in
  the first source and `{Key: "k", Seq: 7, Value: []byte("y")}` in the second
  one yields `x`.

## Seek

`Seek(key)` positions the iterator at the first key it would yield that is
greater than or equal to `key`, and reports whether there is one. `Next` after
a `Seek` that returned true moves to the following key.

- A fresh iterator needs no `Next` before `Seek`.
- `Seek` skips the keys the range and the snapshot exclude and the keys whose
  winning entry is a tombstone, exactly like `Next`.
- A `Seek` may be called at any time, before any `Next`, between two `Next`
  calls, and after a `Next` that returned false; a `Seek` on an exhausted
  iterator starts again. `Seek` never depends on the position the iterator
  reached earlier.
- `Seek` with a key that no source holds positions at the next key that is
  greater than or equal to it.
- `Seek` returns false when no key greater than or equal to `key` is left. That
  is not an error and `Err` returns nil.

Examples, over the merged keys `b`, `c` (the sources of the first example,
without options):

- `Seek("b")` returns true and yields `b`, then `c`.
- `Seek("bb")` returns true and yields `c`.
- `Seek("z")` returns false and `Err` is nil.

## Invalid sources

The first `Next` or `Seek` validates the sources and reports their ordering
through `Err`:

- an entry whose `Seq` is 0;
- two adjacent entries where the key of the earlier one is greater than the key
  of the later one;
- two adjacent entries with the same key where the `Seq` of the later one is
  not smaller than the `Seq` of the earlier one.

An empty source and a `nil` source are valid.

- `NewIterator` does not report anything. The first `Next` or `Seek` returns
  false, and `Err` reports a non-nil error that names the first invalid source.
  Every later `Next` or `Seek` returns false and every later `Err` reports a
  non-nil error. `Err` returns nil when every source is valid.
- A source is invalid as a whole: an invalid source leaves the iterator with no
  keys at all, even when the other sources are valid.

## Compact

`Compact(sources, bottom)` merges several sources into one, using the same
winner rule as the iterator: the highest `Seq`, and the entry of the first
source on a tie. `Compact` never considers a snapshot, so every entry is
visible.

- For every key that appears in any source the result holds exactly one entry:
  the winning entry, with its `Key`, `Seq`, `Value` and `Tombstone` unchanged.
- When `bottom` is true and the winning entry of a key is a tombstone, the key
  does not appear in the result at all. When `bottom` is false the tombstone is
  kept: it still shadows the older versions of the key that live in the sources
  below.
- The result is sorted by `Key` ascending and is a valid source: `NewIterator`
  accepts it, and iterating it yields the same visible keys as iterating the
  sources it was built from.
- No sources, or only empty sources, give an empty source and a nil error.
- An invalid source gives a nil source and a non-nil error.
- Compacting the result of a `bottom` false compaction with `bottom` true gives
  the same entries as compacting the sources with `bottom` true.

Examples:

- `Compact([]Source{{{Key: "a", Seq: 1}}, {{Key: "a", Seq: 3}}}, false)` is
  `{{Key: "a", Seq: 3}}`.
- `Compact([]Source{{{Key: "a", Seq: 5, Tombstone: true}}, {{Key: "a", Seq: 1}}},
  false)` is `{{Key: "a", Seq: 5, Tombstone: true}}`, and with `bottom` true it
  is empty.
- `Compact([]Source{{{Key: "b", Seq: 2}}, {{Key: "a", Seq: 9}}}, false)` is
  `{{Key: "a", Seq: 9}, {Key: "b", Seq: 2}}`.

## The store

`Store` keeps the newest version of every key. Its behaviour does not change:

- `Put` replaces the newest version of the key and returns the `Seq` of the new
  entry; `Delete` writes a tombstone and returns its `Seq`. The first write of
  a store gets `Seq` 1 and every further write gets the next number, `Put` and
  `Delete` alike.
- `Get` returns the value of the newest version and true, and nil and false
  when the key was never written or its newest version is a tombstone.
- `Snapshot` returns the visible entries of the store, sorted by key, ready to
  be used as a source.

Keep the module building with `go build ./...` and add no dependencies.

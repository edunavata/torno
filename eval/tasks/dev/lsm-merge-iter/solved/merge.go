package kv

import (
	"fmt"
	"sort"
	"strings"
)

// Source is one sorted run of entries: by Key ascending, and by Seq
// descending for the entries that share a Key. No two entries of a source
// share a Key and a Seq, and a Seq is never zero.
type Source []Entry

// Options bound what an Iterator yields.
type Options struct {
	// Start is the inclusive lower bound of the keys the iterator yields. A
	// nil Start means no lower bound.
	Start *string

	// End is the exclusive upper bound of the keys the iterator yields. A
	// nil End means no upper bound.
	End *string

	// Snapshot hides the entries whose Seq is greater than it. Zero means
	// no snapshot: every entry is visible.
	Snapshot uint64
}

// Iterator merges several sources into one ascending sequence of keys, each
// key carrying the value of its newest visible version.
type Iterator struct {
	sources []Source
	opt     Options

	// pos holds the cursor of every source: the index of the entry the
	// source is positioned at.
	pos []int

	// key and value are the entry the iterator is positioned at.
	key   string
	value []byte
	valid bool

	// checked reports whether the sources were validated, done whether the
	// iterator ran out of keys, and err holds the validation error.
	checked bool
	done    bool
	err     error
}

// NewIterator returns an iterator over the sources. It does not look at the
// entries: the first Next or Seek does.
func NewIterator(sources []Source, opt Options) *Iterator {
	return &Iterator{sources: sources, opt: opt, pos: make([]int, len(sources))}
}

// Next advances the iterator to the next key it yields and reports whether
// there is one.
func (it *Iterator) Next() bool {
	if it.err != nil || it.done {
		it.valid = false
		return false
	}
	if !it.check() {
		it.valid = false
		return false
	}
	// The key the iterator is positioned at is behind it: the next step
	// skips it entirely. A fresh iterator skips nothing.
	if it.valid {
		return it.step(it.key, true, false)
	}
	return it.step("", false, false)
}

// Seek positions the iterator at the first key it yields that is greater than
// or equal to key and reports whether there is one.
func (it *Iterator) Seek(key string) bool {
	if it.err != nil {
		it.valid = false
		return false
	}
	if !it.check() {
		it.valid = false
		return false
	}
	for i := range it.pos {
		it.pos[i] = 0
	}
	it.done = false
	it.valid = true
	it.key = key
	// A key equal to the seek key is accepted, so the bound is not skipped.
	return it.step(key, true, true)
}

// Key returns the key the iterator is positioned at. It is only meaningful
// after Next or Seek returned true.
func (it *Iterator) Key() string { return it.key }

// Value returns the value of the key the iterator is positioned at. It is
// only meaningful after Next or Seek returned true.
func (it *Iterator) Value() []byte { return it.value }

// Err returns the error of the iterator: a non-nil error when a source is
// invalid, nil while the iterator is healthy. Next and Seek report the error
// by returning false.
func (it *Iterator) Err() error { return it.err }

// step advances every source past bound and returns the next key that has a
// winner which is not a tombstone. bound is the key the sources are skipped
// up to: it is excluded unless incl is true. hasBound tells whether bound
// means anything.
func (it *Iterator) step(bound string, hasBound, incl bool) bool {
	for {
		for i := range it.sources {
			it.advance(i, bound, hasBound, incl)
		}

		key, ok := it.min()
		if !ok {
			it.valid = false
			it.done = true
			return false
		}

		win, _ := it.winner(key)
		it.key = key
		it.valid = true
		if win.Tombstone {
			bound, hasBound, incl = key, true, false
			continue
		}
		it.value = win.Value
		return true
	}
}

// advance moves the cursor of source i to the first visible entry that is in
// range and past bound. A source with no such entry ends at its last entry.
func (it *Iterator) advance(i int, bound string, hasBound, incl bool) {
	src := it.sources[i]
	for it.pos[i] < len(src) {
		e := src[it.pos[i]]
		if !it.visible(e) {
			it.pos[i]++
			continue
		}
		if it.opt.Start != nil && e.Key < *it.opt.Start {
			it.pos[i]++
			continue
		}
		if it.opt.End != nil && e.Key >= *it.opt.End {
			// Every key from here on is above the range, so the
			// source is exhausted for this iterator.
			it.pos[i] = len(src)
			return
		}
		if hasBound {
			c := strings.Compare(e.Key, bound)
			if c < 0 || (c == 0 && !incl) {
				it.pos[i]++
				continue
			}
		}
		return
	}
}

// min returns the smallest key the cursors are positioned at.
func (it *Iterator) min() (string, bool) {
	best, ok := "", false
	for i, src := range it.sources {
		if it.pos[i] >= len(src) {
			continue
		}
		k := src[it.pos[i]].Key
		if !ok || k < best {
			best, ok = k, true
		}
	}
	return best, ok
}

// winner returns the entry that wins for key among the visible entries the
// cursors are positioned at: the highest Seq, and the first source on a tie.
func (it *Iterator) winner(key string) (Entry, bool) {
	var win Entry
	found := false
	for i := range it.sources {
		src := it.sources[i]
		for j := it.pos[i]; j < len(src) && src[j].Key == key; j++ {
			e := src[j]
			if !it.visible(e) {
				continue
			}
			if !found || e.Seq > win.Seq {
				win, found = e, true
			}
		}
	}
	return win, found
}

// visible reports whether e is visible to the iterator.
func (it *Iterator) visible(e Entry) bool {
	return it.opt.Snapshot == 0 || e.Seq <= it.opt.Snapshot
}

// check validates the sources once and stores the error, if any.
func (it *Iterator) check() bool {
	if it.checked {
		return it.err == nil
	}
	it.checked = true
	for i, src := range it.sources {
		if err := validateSource(src); err != nil {
			it.err = fmt.Errorf("kv: source %d: %w", i, err)
			it.done = true
			return false
		}
	}
	return true
}

// validateSource reports whether src is sorted by Key ascending and by Seq
// descending for the entries of one key, with no zero Seq.
func validateSource(src Source) error {
	for i, e := range src {
		if e.Seq == 0 {
			return fmt.Errorf("entry %d of key %q has Seq 0", i, e.Key)
		}
		if i == 0 {
			continue
		}
		prev := src[i-1]
		switch {
		case prev.Key > e.Key:
			return fmt.Errorf("key %q comes after %q", e.Key, prev.Key)
		case prev.Key == e.Key && e.Seq >= prev.Seq:
			return fmt.Errorf("key %q has Seq %d after %d", e.Key, e.Seq, prev.Seq)
		}
	}
	return nil
}

// Compact merges the sources into one source, keeping the winner of every key
// and dropping the versions it shadows. A bottom source drops the keys whose
// winner is a tombstone instead of keeping the tombstones.
func Compact(sources []Source, bottom bool) (Source, error) {
	for i, src := range sources {
		if err := validateSource(src); err != nil {
			return nil, fmt.Errorf("kv: source %d: %w", i, err)
		}
	}

	winners := make(map[string]Entry)
	for _, src := range sources {
		for _, e := range src {
			win, ok := winners[e.Key]
			if !ok || e.Seq > win.Seq {
				winners[e.Key] = e
			}
		}
	}

	keys := make([]string, 0, len(winners))
	for k := range winners {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make(Source, 0, len(keys))
	for _, k := range keys {
		e := winners[k]
		if bottom && e.Tombstone {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

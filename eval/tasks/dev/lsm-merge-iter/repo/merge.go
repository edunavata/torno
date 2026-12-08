package kv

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
	// TODO(T223): the state of the iterator is missing. Nothing is merged
	// and nothing is yielded yet.
	sources []Source
	opt     Options
}

// NewIterator returns an iterator over the sources. It does not look at the
// entries: the first Next or Seek does.
func NewIterator(sources []Source, opt Options) *Iterator {
	// TODO(T223): the sources are not merged yet.
	return &Iterator{sources: sources, opt: opt}
}

// Next advances the iterator to the next key it yields and reports whether
// there is one.
func (it *Iterator) Next() bool {
	// TODO(T223): no key is yielded yet.
	return false
}

// Seek positions the iterator at the first key it yields that is greater than
// or equal to key and reports whether there is one.
func (it *Iterator) Seek(key string) bool {
	// TODO(T223): no key is yielded yet.
	return false
}

// Key returns the key the iterator is positioned at. It is only meaningful
// after Next or Seek returned true.
func (it *Iterator) Key() string {
	// TODO(T223): no key is yielded yet.
	return ""
}

// Value returns the value of the key the iterator is positioned at. It is
// only meaningful after Next or Seek returned true.
func (it *Iterator) Value() []byte {
	// TODO(T223): no value is yielded yet.
	return nil
}

// Err returns the error of the iterator: a non-nil error when a source is
// invalid, nil while the iterator is healthy. Next and Seek report the error
// by returning false.
func (it *Iterator) Err() error {
	// TODO(T223): the sources are not validated yet.
	return nil
}

// Compact merges the sources into one source, keeping the winner of every key
// and dropping the versions it shadows. A bottom source drops the keys whose
// winner is a tombstone instead of keeping the tombstones.
func Compact(sources []Source, bottom bool) (Source, error) {
	// TODO(T223): no key is compacted yet.
	return nil, nil
}

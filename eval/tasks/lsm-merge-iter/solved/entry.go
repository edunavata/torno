// Package kv is a small versioned in-memory key/value store with a merge
// iterator and compaction over sorted runs.
package kv

// Entry is one version of one key.
type Entry struct {
	// Key is the key of the entry. Keys are compared like Go strings.
	Key string

	// Seq is the sequence number of the version. It is at least 1.
	Seq uint64

	// Value is the value of the version. It is nil for a tombstone and may
	// be empty for a regular entry.
	Value []byte

	// Tombstone reports whether the version deletes the key.
	Tombstone bool
}

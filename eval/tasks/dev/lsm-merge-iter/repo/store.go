package kv

import (
	"sort"
	"sync"
)

// Store is an in-memory key/value store that keeps the newest version of every
// key it was written.
type Store struct {
	mu      sync.Mutex
	seq     uint64
	entries map[string]Entry
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{entries: make(map[string]Entry)}
}

// Put replaces the newest version of key with value and returns the Seq of the
// new entry.
func (s *Store) Put(key string, value []byte) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.seq++
	s.entries[key] = Entry{Key: key, Seq: s.seq, Value: value}
	return s.seq
}

// Delete writes a tombstone for key and returns the Seq of the tombstone.
func (s *Store) Delete(key string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.seq++
	s.entries[key] = Entry{Key: key, Seq: s.seq, Tombstone: true}
	return s.seq
}

// Get returns the value of the newest version of key and whether the key is
// visible.
func (s *Store) Get(key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	e, ok := s.entries[key]
	if !ok || e.Tombstone {
		return nil, false
	}
	return e.Value, true
}

// Snapshot returns the visible entries of the store as a source, sorted by
// key.
func (s *Store) Snapshot() Source {
	s.mu.Lock()
	defer s.mu.Unlock()

	src := make(Source, 0, len(s.entries))
	for _, e := range s.entries {
		if e.Tombstone {
			continue
		}
		src = append(src, e)
	}
	sort.Slice(src, func(i, j int) bool { return src[i].Key < src[j].Key })
	return src
}

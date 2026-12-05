package store

import (
	"errors"
	"fmt"
)

// Errors reported by the store. Check them with errors.Is.
var (
	// ErrNotFound is returned when a key is unknown.
	ErrNotFound = errors.New("not found")
	// ErrClosed is returned when the store is already closed.
	ErrClosed = errors.New("closed")
)

// Store is a map of named files held in memory.
type Store struct {
	dir    string
	files  map[string][]byte
	closed bool
}

// Open returns an empty store. dir is the directory the store was opened for;
// it appears in error messages and must not be empty.
func Open(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("open store: dir is empty")
	}
	return &Store{dir: dir, files: make(map[string][]byte)}, nil
}

// Dir returns the directory the store was opened for.
func (s *Store) Dir() string { return s.dir }

// Put stores a copy of data under name.
func (s *Store) Put(name string, data []byte) error {
	if s.closed {
		return fmt.Errorf("put %q: %w", name, ErrClosed)
	}
	s.files[name] = append([]byte(nil), data...)
	return nil
}

// Get returns the data stored under name.
func (s *Store) Get(name string) ([]byte, error) {
	if s.closed {
		return nil, fmt.Errorf("get %q: %w", name, ErrClosed)
	}
	data, ok := s.files[name]
	if !ok {
		return nil, fmt.Errorf("get %q: %w", name, ErrNotFound)
	}
	return append([]byte(nil), data...), nil
}

// Close marks the store as closed. It is idempotent.
func (s *Store) Close() error {
	s.closed = true
	return nil
}

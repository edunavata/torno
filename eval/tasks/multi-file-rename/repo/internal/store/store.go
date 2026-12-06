// Package store persists records on the backend.
package store

import "example.com/rename/internal/config"

// Store talks to the record backend.
type Store struct {
	opts config.ClientOptions
}

// Open returns a Store configured with opts.
func Open(opts config.ClientOptions) *Store {
	return &Store{opts: opts}
}

// Timeout returns the configured per-request timeout in seconds.
func (s *Store) Timeout() int {
	return s.opts.Timeout
}

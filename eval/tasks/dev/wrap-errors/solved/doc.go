// Package store keeps a small in-memory map of files.
//
// Error convention: a sentinel error is never returned bare. Every failure is
// wrapped with fmt.Errorf("...: %w", err) so the caller can still test it with
// errors.Is, and the message names the operation and the subject it failed on.
package store

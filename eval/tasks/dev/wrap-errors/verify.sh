#!/usr/bin/env bash
# Hidden checks for the wrap-errors scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > store_hidden_test.go <<'EOF'
package store

import (
	"errors"
	"strings"
	"testing"
)

func TestHiddenOpenAndRoundtrip(t *testing.T) {
	s, err := Open("work")
	if err != nil {
		t.Fatalf("Open(work) = %v", err)
	}
	if s == nil {
		t.Fatal("Open(work) returned a nil store")
	}
	if s.Dir() != "work" {
		t.Fatalf("Dir() = %q, want %q", s.Dir(), "work")
	}
	if err := s.Put("a.txt", []byte("hello")); err != nil {
		t.Fatalf("Put = %v", err)
	}
	data, err := s.Get("a.txt")
	if err != nil {
		t.Fatalf("Get = %v", err)
	}
	if string(data) != "hello" {
		t.Fatalf("Get = %q, want %q", data, "hello")
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close = %v, want nil", err)
	}
}

func TestHiddenWrappedErrors(t *testing.T) {
	open, err := Open("work")
	if err != nil {
		t.Fatalf("Open(work) = %v", err)
	}
	if err := open.Put("a.txt", []byte("hello")); err != nil {
		t.Fatalf("Put = %v", err)
	}

	closed, err := Open("work")
	if err != nil {
		t.Fatalf("Open(work) = %v", err)
	}
	if err := closed.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}

	getErr := func(s *Store, name string) error {
		_, err := s.Get(name)
		return err
	}
	putErr := func(s *Store, name string) error { return s.Put(name, []byte("later")) }

	tests := []struct {
		name     string
		err      error
		sentinel error
		subject  string
	}{
		{"get unknown key", getErr(open, "missing.txt"), ErrNotFound, "missing.txt"},
		{"get on a closed store", getErr(closed, "a.txt"), ErrClosed, "get"},
		{"put on a closed store", putErr(closed, "a.txt"), ErrClosed, "put"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err == nil {
				t.Fatal("got a nil error")
			}
			if !errors.Is(tt.err, tt.sentinel) {
				t.Fatalf("errors.Is(%v, %v) = false", tt.err, tt.sentinel)
			}
			if tt.err.Error() == tt.sentinel.Error() {
				t.Fatalf("error %q is the bare sentinel, want it wrapped with context", tt.err)
			}
			if !strings.Contains(tt.err.Error(), tt.subject) {
				t.Fatalf("error %q does not name %q", tt.err, tt.subject)
			}
		})
	}
}

func TestHiddenOpenEmptyDir(t *testing.T) {
	s, err := Open("")
	if err == nil {
		t.Fatal("Open(\"\") returned no error")
	}
	if s != nil {
		t.Fatalf("Open(\"\") returned a store: %v", s)
	}
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrClosed) {
		t.Fatalf("error %q wraps a sentinel", err)
	}
	if !strings.Contains(err.Error(), "dir") || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("error %q does not describe the empty directory", err)
	}
}
EOF

go test ./...

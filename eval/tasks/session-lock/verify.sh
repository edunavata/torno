#!/usr/bin/env bash
# Hidden checks for the session-lock scenario (from the test of torno T24).
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > lock_hidden_test.go <<'EOF'
//go:build unix

package session

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestHiddenLockSecondOpenFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sid.jsonl")
	w, err := Create(dir, "sid", `{"type":"meta"}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(path); !errors.Is(err, ErrInUse) {
		t.Fatalf("Open while Create's writer is open: got %v, want ErrInUse", err)
	}
	w.Close()
	w2, lines, err := Open(path)
	if err != nil {
		t.Fatalf("Open after Close: %v", err)
	}
	if len(lines) != 1 || lines[0] != `{"type":"meta"}` {
		t.Errorf("lines = %q, want the header", lines)
	}
	if _, _, err := Open(path); !errors.Is(err, ErrInUse) {
		t.Fatalf("Open while Open's writer is open: got %v, want ErrInUse", err)
	}
	w2.Close()
}

func TestHiddenLockedOpenKeepsPartialLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sid.jsonl")
	w, err := Create(dir, "sid", `{"type":"meta"}`)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"type":"mes`)
	f.Close()
	before, _ := os.ReadFile(path)
	if _, _, err := Open(path); !errors.Is(err, ErrInUse) {
		t.Fatalf("got %v, want ErrInUse", err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatalf("a failed Open changed the file: %q -> %q", before, after)
	}
}
EOF

GOOS=windows go build ./...
go test -race ./...

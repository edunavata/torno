//go:build unix

package session

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sid.jsonl")
	w, err := Create(dir, "sid", Meta{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(path); !errors.Is(err, ErrInUse) {
		t.Fatalf("second Open: got %v, want ErrInUse", err)
	}
	w.Close()
	w2, _, err := Open(path)
	if err != nil {
		t.Fatalf("Open after Close: %v", err)
	}
	if _, _, err := Open(path); !errors.Is(err, ErrInUse) {
		t.Fatalf("Open while held: got %v, want ErrInUse", err)
	}
	w2.Close()
}

func TestLockedOpenKeepsPartialLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sid.jsonl")
	w, err := Create(dir, "sid", Meta{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"v":1,"ty`)
	f.Close()
	before, _ := os.ReadFile(path)
	if _, _, err := Open(path); !errors.Is(err, ErrInUse) {
		t.Fatalf("got %v, want ErrInUse", err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatalf("file changed: %q -> %q", before, after)
	}
}

package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/edunavata/torno/internal/checkpoint"
)

func readStr(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		return "<absent>"
	}
	return string(b)
}

func writeStr(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreTo(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a.txt"), filepath.Join(root, "b.txt")
	writeStr(t, a, "a0")
	s, err := NewSnapshots(filepath.Join(root, "bk"))
	if err != nil {
		t.Fatal(err)
	}
	// Turn u1: edit a twice (only the first snapshot counts) and create b.
	for _, p := range []string{a, b, a} {
		if err := s.Snapshot(p, "u1"); err != nil {
			t.Fatal(err)
		}
		writeStr(t, p, "u1-"+filepath.Base(p))
	}
	// Turn u2: edit a and b again.
	for _, p := range []string{a, b} {
		if err := s.Snapshot(p, "u2"); err != nil {
			t.Fatal(err)
		}
		writeStr(t, p, "u2-"+filepath.Base(p))
	}

	tests := []struct {
		name, cp, wantA, wantB string
	}{
		{"back to start of turn 2", "u2", "u1-a.txt", "u1-b.txt"},
		{"back to start of turn 1", "u1", "a0", "<absent>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Reopen from disk: the index must survive a resume.
			s, err := NewSnapshots(filepath.Join(root, "bk"))
			if err != nil {
				t.Fatal(err)
			}
			if err := s.RestoreTo(tt.cp); err != nil {
				t.Fatal(err)
			}
			if got := readStr(t, a); got != tt.wantA {
				t.Errorf("a = %q, want %q", got, tt.wantA)
			}
			if got := readStr(t, b); got != tt.wantB {
				t.Errorf("b = %q, want %q", got, tt.wantB)
			}
		})
	}
}

func TestRestoreToKeepsMode(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "x.sh")
	if err := os.WriteFile(p, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	s, _ := NewSnapshots(filepath.Join(root, "bk"))
	if err := s.Snapshot(p, "u1"); err != nil {
		t.Fatal(err)
	}
	writeStr(t, p, "new")
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreTo("u1"); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(p); info.Mode().Perm() != 0o755 || readStr(t, p) != "old" {
		t.Errorf("mode %v content %q", info.Mode().Perm(), readStr(t, p))
	}
}

func TestRestoreToErrors(t *testing.T) {
	root := t.TempDir()
	s, _ := NewSnapshots(filepath.Join(root, "bk"))
	if err := s.RestoreTo("nope"); !errors.Is(err, ErrNoCheckpoint) {
		t.Errorf("unknown checkpoint: %v", err)
	}
	// Snapshot of an unreadable path fails and records nothing.
	dir := filepath.Join(root, "d")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.Snapshot(dir, "u1"); err == nil {
		t.Error("snapshot of a directory should fail")
	}
	// The checkpoint is known (marker) but holds no file entry.
	if err := s.RestoreTo("u1"); err != nil {
		t.Errorf("restore after failed snapshot: %v", err)
	}
	if n := len(s.entries); n != 1 || s.entries[0].Path != "" {
		t.Errorf("failed snapshot left a file entry: %+v", s.entries)
	}
}

func TestRestoreToEmptyCheckpointAndTool(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a.txt")
	writeStr(t, a, "a0")
	s, _ := NewSnapshots(filepath.Join(root, "bk"))
	snap := s.Tool()

	// Without a checkpoint in ctx the snapshot is refused.
	if err := snap.Snapshot(context.Background(), a); err == nil {
		t.Fatal("expected error without checkpoint")
	}
	if err := s.Begin("u1"); err != nil { // turn touching nothing
		t.Fatal(err)
	}
	if err := s.Begin("u1"); err != nil { // idempotent
		t.Fatal(err)
	}
	if err := s.Begin("u2"); err != nil {
		t.Fatal(err)
	}
	if err := snap.Snapshot(checkpoint.WithID(context.Background(), "u2"), a); err != nil {
		t.Fatal(err)
	}
	writeStr(t, a, "a1")

	s, _ = NewSnapshots(filepath.Join(root, "bk"))
	if err := s.RestoreTo("u1"); err != nil { // u1 touched nothing; u2 did
		t.Fatal(err)
	}
	if got := readStr(t, a); got != "a0" {
		t.Errorf("a = %q, want a0", got)
	}
}

func TestSnapshotIndexRepairsTailAndRejectsMiddleCorruption(t *testing.T) {
	t.Run("truncates partial and corrupt final line", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "bk")
		s, err := NewSnapshots(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Begin("good"); err != nil {
			t.Fatal(err)
		}
		index := filepath.Join(dir, "index.jsonl")
		valid, err := os.ReadFile(index)
		if err != nil {
			t.Fatal(err)
		}
		for _, tail := range []string{"partial", "{bad}\n"} {
			if err := os.WriteFile(index, append(append([]byte(nil), valid...), tail...), 0o600); err != nil {
				t.Fatal(err)
			}
			reopened, err := NewSnapshots(dir)
			if err != nil {
				t.Fatalf("open with tail %q: %v", tail, err)
			}
			if len(reopened.entries) != 1 {
				t.Fatalf("entries = %v", reopened.entries)
			}
			got, err := os.ReadFile(index)
			if err != nil || string(got) != string(valid) {
				t.Fatalf("index after repair = %q, err %v", got, err)
			}
		}
	})
	t.Run("rejects corruption before final line", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "bk")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "index.jsonl"), []byte("{bad}\n{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := NewSnapshots(dir); err == nil {
			t.Fatal("expected corrupt middle line error")
		}
	})
}

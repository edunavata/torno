package session

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/edunavata/torno/internal/llm"
)

func TestRoundtrip(t *testing.T) {
	dir := t.TempDir()
	m := Meta{Torno: "dev", Model: "m", CWD: "/p", Branch: "main"}
	w, err := Create(dir, "sid", m)
	if err != nil {
		t.Fatal(err)
	}
	msgs := []llm.Message{{Role: llm.RoleUser, Content: "hi"}, {Role: llm.RoleAssistant, Content: "yo"}}
	for _, msg := range msgs {
		if _, err := w.Append(TypeMessage, msg); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()

	w, lines, err := Open(filepath.Join(dir, "sid.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if len(lines) != 3 || lines[0].Type != TypeMeta || lines[0].ParentID != "" {
		t.Fatalf("bad lines: %+v", lines)
	}
	for i := 1; i < len(lines); i++ {
		if lines[i].ParentID != lines[i-1].ID || lines[i].V != Version {
			t.Errorf("line %d not chained: %+v", i, lines[i])
		}
	}
	// Appending after reopen continues the chain.
	l, err := w.Append(TypeMessage, msgs[0])
	if err != nil || l.ParentID != lines[2].ID {
		t.Fatalf("append after open: %+v, %v", l, err)
	}
}

func TestCreateExisting(t *testing.T) {
	dir := t.TempDir()
	w, err := Create(dir, "sid", Meta{})
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	if _, err := Create(dir, "sid", Meta{}); err == nil {
		t.Fatal("want error on existing id")
	}
}

func TestReadTolerance(t *testing.T) {
	const ok = `{"v":1,"type":"message","id":"a","time":"2026-01-01T00:00:00Z"}` + "\n"
	tests := []struct {
		name    string
		content string
		want    int
		wantErr bool
	}{
		{"future version skipped", ok + `{"v":2,"type":"x","id":"b","new":true}` + "\n" + ok, 2, false},
		{"unknown type kept", `{"v":1,"type":"zzz","id":"a"}` + "\n", 1, false},
		{"truncated last line", ok + `{"v":1,"typ`, 1, false},
		{"corrupt middle line", ok + "garbage\n" + ok, 0, true},
		{"blank lines", ok + "\n" + ok, 2, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "s.jsonl")
			if err := os.WriteFile(p, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			lines, err := Read(p)
			if (err != nil) != tt.wantErr || len(lines) != tt.want {
				t.Fatalf("got %d lines, err %v", len(lines), err)
			}
		})
	}
}

func TestOpenCutsPartialLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(p, []byte(`{"v":1,"type":"meta","id":"a"}`+"\n"+`{"v":1,"ty`), 0o600); err != nil {
		t.Fatal(err)
	}
	w, _, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Append(TypeMessage, "x"); err != nil {
		t.Fatal(err)
	}
	w.Close()
	if lines, err := Read(p); err != nil || len(lines) != 2 {
		t.Fatalf("got %d lines, err %v", len(lines), err)
	}
}

func TestConcurrentAppend(t *testing.T) {
	dir := t.TempDir()
	w, err := Create(dir, "sid", Meta{})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = w.Append(TypeMessage, "x") }()
	}
	wg.Wait()
	w.Close()
	lines, err := Read(filepath.Join(dir, "sid.jsonl"))
	if err != nil || len(lines) != 21 {
		t.Fatalf("got %d lines, err %v", len(lines), err)
	}
	seen := map[string]bool{}
	for _, l := range lines {
		if seen[l.ParentID] && l.ParentID != "" {
			t.Fatalf("parent %s used twice: chain broken", l.ParentID)
		}
		seen[l.ParentID] = true
	}
}

func TestDir(t *testing.T) {
	got := Dir("/r", "/home/u/proj")
	if want := "/r/-home-u-proj"; got != want || strings.Contains(filepath.Base(got), "/") {
		t.Fatalf("got %q want %q", got, want)
	}
}

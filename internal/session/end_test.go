package session

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/edunavata/torno/internal/llm"
)

// TestEndLineRoundTrip: an end line says why a Run stopped and after how many
// model calls. It round-trips, carries no conversation and bills nothing.
func TestEndLineRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	w, err := Create(dir, "s", Meta{CWD: "/p"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Append(TypeMessage, llm.Message{Role: llm.RoleUser, Content: "go"}); err != nil {
		t.Fatal(err)
	}
	end := End{Reason: "max_turns", Turns: 7}
	if _, err := w.Append(TypeEnd, end); err != nil {
		t.Fatal(err)
	}
	w.Close()

	lines, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	last := lines[len(lines)-1]
	if last.Type != TypeEnd {
		t.Fatalf("last line type = %q, want %q", last.Type, TypeEnd)
	}
	var got End
	if err := json.Unmarshal(last.Data, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, end) {
		t.Errorf("end line = %+v, want %+v", got, end)
	}
	if TypeEnd != "end" {
		t.Errorf("TypeEnd = %q, want %q", TypeEnd, "end")
	}

	// The end line is not a usage line: the totals are zero and decode cleanly.
	tot, err := TotalUsage(lines)
	if err != nil {
		t.Fatalf("TotalUsage: %v", err)
	}
	if tot != (Totals{}) {
		t.Errorf("totals = %+v, want zero", tot)
	}
}

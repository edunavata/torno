package tool

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/llm"
)

type fake string

func (f fake) Spec() llm.ToolSpec                                 { return llm.ToolSpec{Name: string(f)} }
func (fake) ReadOnly() bool                                       { return true }
func (fake) PermissionKey(json.RawMessage) string                 { return "" }
func (fake) Run(context.Context, json.RawMessage) (Result, error) { return Result{}, nil }

func TestRegistry(t *testing.T) {
	r := NewRegistry()
	for _, n := range []string{"b", "a"} {
		if err := r.Register(fake(n)); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Register(fake("a")); err == nil {
		t.Error("duplicate register: want error")
	}
	if _, ok := r.Get("a"); !ok {
		t.Error("Get(a) missing")
	}
	if _, ok := r.Get("z"); ok {
		t.Error("Get(z) found")
	}
	s := r.Specs()
	if len(s) != 2 || s[0].Name != "a" || s[1].Name != "b" {
		t.Errorf("Specs = %v", s)
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		name, in string
		max      int
		want     string
	}{
		{"short", "a\nb", 10, "a\nb"},
		{"cut at line", "aa\nbb\ncc\ndd", 7, "aa\nbb\n" + Marker(2, 4)},
		{"no newline utf8", "ééééé", 3, "é\n" + Marker(1, 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Truncate(tt.in, tt.max); got != tt.want {
				t.Errorf("got %q want %q", got, tt.want)
			}
		})
	}
	if !strings.Contains(Marker(1, 2), "offset/limit") {
		t.Error("marker not actionable")
	}
}

package eval

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/llm"
)

// results is a report fixture: two models, one of them with two runs.
func results() []Result {
	return []Result{
		{
			Scenario: "fix-off-by-one", Model: "gemma-free", Pass: true,
			Turns: 2, Compactions: 1, Usage: llm.Usage{InputTokens: 10, OutputTokens: 5, CachedTokens: 3, CostUSD: 0.001},
			Duration: 2 * time.Second, SessionPath: "/tmp/a.jsonl",
		},
		{
			Scenario: "dedupe-slice", Model: "gemma-free", Pass: false,
			Turns: 4, Usage: llm.Usage{InputTokens: 20, OutputTokens: 8, CostUSD: 0.002},
			Error: "cost budget exceeded",
		},
		{
			Scenario: "fix-off-by-one", Model: "coder", Pass: true,
			Turns: 3, Compactions: 2, Usage: llm.Usage{InputTokens: 30, OutputTokens: 9, CostUSD: 0.01},
		},
	}
}

// TestWriteJSONL checks one JSON line per run with the fields of the report.
func TestWriteJSONL(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteJSONL(&buf, results()); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("WriteJSONL wrote %d lines, want 3", len(lines))
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"scenario": "fix-off-by-one", "model": "gemma-free", "pass": true,
		"turns": float64(2), "compactions": float64(1),
		"input_tokens": float64(10), "output_tokens": float64(5), "cached_tokens": float64(3),
		"cost_usd": 0.001, "duration_ms": float64(2000), "session_path": "/tmp/a.jsonl",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	if _, ok := got["error"]; ok {
		t.Error("a passing run carries an error field")
	}
	if err := json.Unmarshal([]byte(lines[1]), &got); err != nil {
		t.Fatal(err)
	}
	if got["error"] != "cost budget exceeded" {
		t.Errorf("error = %v, want the failure of the run", got["error"])
	}
}

// TestReporterQueueOrder checks that results added from concurrent runs, out
// of order, are written in queue order and kept for the summary table.
func TestReporterQueueOrder(t *testing.T) {
	rs := results() // three results: places 0, 1 and 2

	var buf bytes.Buffer
	rep := NewReporter(&buf)

	var wg sync.WaitGroup
	for _, place := range []int{2, 0, 1} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rep.Add(place, rs[place])
		}()
	}
	wg.Wait()

	if err := rep.Err(); err != nil {
		t.Fatal(err)
	}
	if got := rep.Results(); !slices.Equal(got, rs) {
		t.Errorf("Results = %+v, want the queue order %+v", got, rs)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != len(rs) {
		t.Fatalf("the report has %d lines, want %d:\n%s", len(lines), len(rs), buf.String())
	}
	for i, line := range lines {
		var got struct {
			Scenario string `json:"scenario"`
			Model    string `json:"model"`
		}
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatalf("line %d: %v", i, err)
		}
		if got.Scenario != rs[i].Scenario || got.Model != rs[i].Model {
			t.Errorf("line %d = %s/%s, want %s/%s",
				i, got.Scenario, got.Model, rs[i].Scenario, rs[i].Model)
		}
	}
}

// TestWriteTable checks the per-model totals of the summary table.
func TestWriteTable(t *testing.T) {
	var buf bytes.Buffer
	WriteTable(&buf, results(), false)
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("WriteTable wrote %d lines, want a header and two models:\n%s", len(lines), buf.String())
	}
	tests := []struct {
		line int
		want []string
	}{
		{1, []string{"gemma-free", "2", "1", "3.0", "1", "$0.0030"}},
		{2, []string{"coder", "1", "1", "3.0", "2", "$0.0100"}},
	}
	for _, tt := range tests {
		if got := strings.Fields(lines[tt.line]); !slices.Equal(got, tt.want) {
			t.Errorf("row %d = %q, want %q", tt.line, got, tt.want)
		}
	}

	// The colored header is the plain one wrapped in bold, so the escapes do
	// not reach the column widths.
	var colored bytes.Buffer
	WriteTable(&colored, results(), true)
	got := strings.Split(strings.TrimSpace(colored.String()), "\n")
	if len(got) != len(lines) {
		t.Fatalf("colored table has %d lines, want %d", len(got), len(lines))
	}
	if !strings.HasPrefix(got[0], "\x1b[1m") || !strings.Contains(got[0], "\x1b[0m") {
		t.Errorf("colored header = %q, want it in bold", got[0])
	}
	if plain := strings.NewReplacer("\x1b[1m", "", "\x1b[0m", "").Replace(got[0]); plain != lines[0] {
		t.Errorf("colored header = %q, want the plain header %q", plain, lines[0])
	}
	for i := 1; i < len(got); i++ {
		if got[i] != lines[i] {
			t.Errorf("colored row %d = %q, want %q", i, got[i], lines[i])
		}
	}
}

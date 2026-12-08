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
			Turns: 2, TurnsAfterGreen: 3, Compactions: 1, Usage: llm.Usage{InputTokens: 10, OutputTokens: 5, CachedTokens: 3, CostUSD: 0.001},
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
		"turns": float64(2), "turns_after_green": float64(3), "compactions": float64(1),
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

// TestWriteJSONLRowFields checks the fields a row gained in R1: the arm, the
// repetition, the seed of the batch, the run metrics of the result object and
// the fail reason. A run that reported no metrics carries zero values for them,
// never nothing.
func TestWriteJSONLRowFields(t *testing.T) {
	rs := []Result{
		{
			Scenario: "s", Model: "m", Arm: "cheap", Rep: 2, Seed: 42, Pass: true,
			Metrics: Metrics{
				ModelMS: 3800, ToolMS: 410, NumToolCalls: 4, NumToolErrors: 1,
				NumRetries: 1, ModelFallback: "backup-free", BudgetNote: true,
			},
		},
		{Scenario: "s", Model: "m", Rep: 1, Seed: 42, FailReason: failVerifyFailed, Error: "verify.sh: boom"},
		{Scenario: "s", Model: "m", Rep: 3, Seed: 42, Cancelled: true},
	}
	var buf bytes.Buffer
	if err := WriteJSONL(&buf, rs); err != nil {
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
		"arm": "cheap", "rep": float64(2), "seed": float64(42), "fail_reason": "",
		"model_ms": float64(3800), "tool_ms": float64(410), "num_tool_calls": float64(4),
		"num_tool_errors": float64(1), "num_retries": float64(1),
		"model_fallback": "backup-free", "budget_note": true,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}

	// A failed run names its fail reason; a cancelled one is not a failure and
	// states none, and both carry the metrics as zero values.
	if err := json.Unmarshal([]byte(lines[1]), &got); err != nil {
		t.Fatal(err)
	}
	if got["fail_reason"] != failVerifyFailed {
		t.Errorf("fail_reason = %v, want %s", got["fail_reason"], failVerifyFailed)
	}
	if err := json.Unmarshal([]byte(lines[2]), &got); err != nil {
		t.Fatal(err)
	}
	if got["fail_reason"] != "" || got["cancelled"] != true {
		t.Errorf("row = %v, want a cancelled run without a fail reason", got)
	}
	for _, field := range []string{
		"model_ms", "tool_ms", "num_tool_calls", "num_tool_errors",
		"num_retries", "model_fallback", "budget_note",
	} {
		if _, ok := got[field]; !ok {
			t.Errorf("a row without metrics has no %q field", field)
		}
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
	if len(lines) != 4 {
		t.Fatalf("WriteTable wrote %d lines, want a header, two models and the total:\n%s", len(lines), buf.String())
	}
	tests := []struct {
		line int
		want []string
	}{
		{0, []string{"MODEL", "PASS", "AVG", "TURNS", "COST", "TIME"}},
		{1, []string{"gemma-free", "1/2", "3.0", "$0.0030", "2s"}},
		{2, []string{"coder", "1/1", "3.0", "$0.0100", "0s"}},
		{3, []string{"total", "cost:", "$0.0130", "(3", "runs,", "2", "passed)"}},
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
	if got[3] != lines[3] {
		t.Errorf("colored total line = %q, want the plain %q", got[3], lines[3])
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

// TestWriteTableCancelled checks that a run the harness interrupted is out of
// the PASS denominator and the average, that its cost and time are kept, and
// that the table says how many runs were not completed.
func TestWriteTableCancelled(t *testing.T) {
	run := func(model string, cancelled, pass bool, turns int, cost float64, d time.Duration) Result {
		return Result{
			Scenario: "s", Model: model, Cancelled: cancelled, Pass: pass, Turns: turns,
			Usage: llm.Usage{CostUSD: cost}, Duration: d,
		}
	}
	rs := []Result{
		run("gemma-free", false, true, 2, 0.001, 2*time.Second),
		run("gemma-free", true, false, 4, 0.002, time.Second),
		run("coder", false, true, 3, 0.01, 3*time.Second),
		run("flaky", true, false, 5, 0.004, 4*time.Second),
	}
	var buf bytes.Buffer
	WriteTable(&buf, rs, false)
	want := []string{
		"MODEL      PASS  AVG TURNS  COST     TIME",
		"gemma-free 1/1   2.0        $0.0030  3s",
		"coder      1/1   3.0        $0.0100  3s",
		"flaky      0/0   -          $0.0040  4s",
		"total cost: $0.0170 (2 runs, 2 passed)",
		"cancelled: 2 runs not completed",
	}
	got := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(got) != len(want) {
		t.Fatalf("table =\n%s\nwant %d lines", buf.String(), len(want))
	}
	for i := range want {
		if strings.Join(strings.Fields(got[i]), " ") != strings.Join(strings.Fields(want[i]), " ") {
			t.Errorf("line %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestWriteTableCancelledOnlyModel checks the average placeholder of a model
// whose only run was interrupted.
func TestWriteTableCancelledOnlyModel(t *testing.T) {
	var buf bytes.Buffer
	WriteTable(&buf, []Result{
		{Scenario: "s", Model: "a", Cancelled: true, Turns: 7, Usage: llm.Usage{CostUSD: 0.5}},
	}, false)
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("table =\n%s\nwant a header, a row, the total and the cancelled line", buf.String())
	}
	if got, want := strings.Fields(lines[1]), []string{"a", "0/0", "-", "$0.5000", "0s"}; !slices.Equal(got, want) {
		t.Errorf("row = %q, want %q", got, want)
	}
	if !strings.Contains(buf.String(), "cancelled: 1 run not completed") {
		t.Errorf("table =\n%s\nwant the cancelled line", buf.String())
	}
}

// TestWriteTableSingular checks that the summary of a single run says "1 run",
// not "1 runs" (T126).
func TestWriteTableSingular(t *testing.T) {
	var buf bytes.Buffer
	WriteTable(&buf, []Result{{Scenario: "s", Model: "a", Pass: true, Turns: 1}}, false)
	if got := buf.String(); !strings.Contains(got, "total cost: $0.0000 (1 run, 1 passed)") {
		t.Errorf("table =\n%s\nwant the total cost line to say \"1 run\"", got)
	}
}

// TestPlural checks the noun of a count, singular only for one (T126).
func TestPlural(t *testing.T) {
	tests := []struct {
		n    int
		want string
	}{
		{0, "0 runs"},
		{1, "1 run"},
		{2, "2 runs"},
	}
	for _, tt := range tests {
		if got := plural(tt.n, "run"); got != tt.want {
			t.Errorf("plural(%d, \"run\") = %q, want %q", tt.n, got, tt.want)
		}
	}
}

// TestReporterFlush checks that a result held back by a place that never ran is
// written by Flush, in queue order, so a cancelled harness does not lose the
// runs it started.
func TestReporterFlush(t *testing.T) {
	var buf bytes.Buffer
	rep := NewReporter(&buf)
	rep.Add(0, Result{Scenario: "one", Model: "a", Cancelled: true})
	rep.Add(2, Result{Scenario: "three", Model: "a", Cancelled: true}) // place 1 never ran
	if rep.Err() != nil {
		t.Fatal(rep.Err())
	}
	// The result of place 2 is held: place 1 was never added.
	if n := strings.Count(buf.String(), "\n"); n != 1 {
		t.Fatalf("reporter wrote %d lines before Flush, want 1:\n%s", n, buf.String())
	}
	rep.Flush()
	if rep.Err() != nil {
		t.Fatal(rep.Err())
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("Flush left %d lines, want 2:\n%s", len(lines), buf.String())
	}
	var got []string
	for _, line := range lines {
		var r struct {
			Scenario  string `json:"scenario"`
			Cancelled bool   `json:"cancelled"`
		}
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		if !r.Cancelled {
			t.Errorf("line %q is not marked cancelled", line)
		}
		got = append(got, r.Scenario)
	}
	if !slices.Equal(got, []string{"one", "three"}) {
		t.Errorf("scenarios = %q, want the queue order [one three]", got)
	}
}

// TestWriteTableOrder checks that the rows are sorted by passes (most first),
// then by cost (cheapest first), and keep the order of the results on a tie.
func TestWriteTableOrder(t *testing.T) {
	run := func(model string, pass bool, cost float64, d time.Duration) Result {
		return Result{Scenario: "s", Model: model, Pass: pass, Turns: 2, Usage: llm.Usage{CostUSD: cost}, Duration: d}
	}
	rs := []Result{
		run("none", false, 0.001, time.Second),
		run("pricey", true, 0.5, 90*time.Second),
		run("pricey", true, 0.5, 90*time.Second),
		run("cheap", true, 0.01, time.Second),
		run("cheap", true, 0.01, time.Second),
		run("tie-a", true, 0.2, time.Second),
		run("tie-a", false, 0, time.Second),
		run("tie-b", true, 0.2, time.Second),
		run("tie-b", false, 0, time.Second),
		run("", true, 0.2, time.Second),
	}
	var buf bytes.Buffer
	WriteTable(&buf, rs, false)
	want := []string{
		"MODEL   PASS  AVG TURNS  COST     TIME",
		"cheap   2/2   2.0        $0.0200  2s",
		"pricey  2/2   2.0        $1.0000  3m0s",
		"tie-a   1/2   2.0        $0.2000  2s",
		"tie-b   1/2   2.0        $0.2000  2s",
		"default 1/1   2.0        $0.2000  1s",
		"none    0/1   2.0        $0.0010  1s",
		"total cost: $1.6210 (10 runs, 7 passed)",
	}
	got := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(got) != len(want) {
		t.Fatalf("table =\n%s\nwant %d lines", buf.String(), len(want))
	}
	for i := range want {
		if strings.Join(strings.Fields(got[i]), " ") != strings.Join(strings.Fields(want[i]), " ") {
			t.Errorf("line %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestFormatDuration checks the rendering of a run duration.
func TestFormatDuration(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		{0, "0s"},
		{1234 * time.Millisecond, "1.2s"},
		{9949 * time.Millisecond, "9.9s"},
		{45600 * time.Millisecond, "46s"},
		{150 * time.Second, "2m30s"},
	}
	for _, tt := range tests {
		if got := FormatDuration(tt.d); got != tt.want {
			t.Errorf("FormatDuration(%v) = %q, want %q", tt.d, got, tt.want)
		}
	}
}

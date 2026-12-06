package eval

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
)

// ANSI SGR sequences of the summary table. They are used only when the table
// goes to a terminal.
const (
	colorBold  = "\x1b[1m"
	colorReset = "\x1b[0m"
)

// jsonResult is one line of the JSONL report.
type jsonResult struct {
	Scenario     string  `json:"scenario"`
	Model        string  `json:"model"`
	Pass         bool    `json:"pass"`
	Turns        int     `json:"turns"`
	Compactions  int     `json:"compactions"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CachedTokens int     `json:"cached_tokens"`
	CostUSD      float64 `json:"cost_usd"`
	DurationMS   int64   `json:"duration_ms"`
	SessionPath  string  `json:"session_path"`
	Error        string  `json:"error,omitempty"`
}

// WriteJSONL writes one line per run with pass or fail, turns, tokens, cached
// tokens, cost, duration, session path and compactions.
func WriteJSONL(w io.Writer, rs []Result) error {
	enc := json.NewEncoder(w)
	for _, r := range rs {
		line := jsonResult{
			Scenario: r.Scenario, Model: r.Model, Pass: r.Pass,
			Turns: r.Turns, Compactions: r.Compactions,
			InputTokens: r.Usage.InputTokens, OutputTokens: r.Usage.OutputTokens,
			CachedTokens: r.Usage.CachedTokens, CostUSD: r.Usage.CostUSD,
			DurationMS: r.Duration.Milliseconds(), SessionPath: r.SessionPath,
			Error: r.Error,
		}
		if err := enc.Encode(line); err != nil {
			return fmt.Errorf("write jsonl: %w", err)
		}
	}
	return nil
}

// WriteTable writes a summary table with one row per model: runs, passes,
// average turns, compactions and total cost. Models keep the order of rs. The
// header is bold when color is set.
func WriteTable(w io.Writer, rs []Result, color bool) {
	type totals struct {
		runs, passes, turns, compactions int
		cost                             float64
	}
	var order []string
	sums := make(map[string]*totals)
	for _, r := range rs {
		t := sums[r.Model]
		if t == nil {
			t = &totals{}
			sums[r.Model] = t
			order = append(order, r.Model)
		}
		t.runs++
		if r.Pass {
			t.passes++
		}
		t.turns += r.Turns
		t.compactions += r.Compactions
		t.cost += r.Usage.CostUSD
	}

	// The table is built in a buffer so the header can be wrapped in its color
	// after tabwriter computed the column widths: escapes inside a cell would
	// count towards its width and break the alignment.
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "MODEL\tRUNS\tPASSES\tAVG TURNS\tCOMPACTIONS\tCOST")
	for _, model := range order {
		t := sums[model]
		fmt.Fprintf(tw, "%s\t%d\t%d\t%.1f\t%d\t$%.4f\n",
			model, t.runs, t.passes, float64(t.turns)/float64(t.runs), t.compactions, t.cost)
	}
	tw.Flush()

	out := buf.String()
	if color {
		if i := strings.IndexByte(out, '\n'); i >= 0 {
			out = colorBold + out[:i] + colorReset + out[i:]
		}
	}
	io.WriteString(w, out)
}

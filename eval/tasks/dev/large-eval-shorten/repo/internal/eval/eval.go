// Package eval holds what cmd/torno-eval reads: the scenarios and the results
// of a harness run. This copy keeps only the API the command uses.
package eval

import (
	"context"
	"io"
	"time"
)

// Scenario is one evaluation task: a directory with the starting code, the
// prompt and the hidden check.
type Scenario struct {
	Name string
	Dir  string
}

// Load returns the scenario name under root.
func Load(root, name string) (Scenario, error) {
	return Scenario{Name: name, Dir: root + "/" + name}, nil
}

// Options configure a run.
type Options struct {
	Torno      string
	TornoArgs  []string
	Models     []string
	MaxTurns   int
	MaxCostUSD float64
	Timeout    time.Duration
	Verbose    bool
	OnStderr   func(line string)
}

// Usage is the token accounting of one run.
type Usage struct {
	CostUSD float64
}

// Result is the outcome of one scenario against one model.
type Result struct {
	Scenario     string
	Model        string
	Pass         bool
	Cancelled    bool
	Turns        int
	Duration     time.Duration
	TornoVersion string
	Error        string
	Reason       string
	Usage        Usage
}

// Run runs sc against every model in opt, one after another.
func Run(ctx context.Context, sc Scenario, opt Options) []Result {
	models := opt.Models
	if len(models) == 0 {
		models = []string{""}
	}
	rs := make([]Result, 0, len(models))
	for _, m := range models {
		rs = append(rs, Result{Scenario: sc.Name, Model: m, Pass: true})
	}
	return rs
}

// FormatDuration renders a run duration for a human.
func FormatDuration(d time.Duration) string {
	return d.Round(time.Second).String()
}

// Reporter collects the results of the runs of one harness and writes the
// JSONL report.
type Reporter struct {
	w       io.Writer
	results []Result
}

// NewReporter returns a Reporter writing its report to w.
func NewReporter(w io.Writer) *Reporter { return &Reporter{w: w} }

// Add records the result of the run at place i of the queue.
func (r *Reporter) Add(i int, res Result) { r.results = append(r.results, res) }

// Flush writes the report.
func (r *Reporter) Flush() {}

// Err reports a write failure of the report.
func (r *Reporter) Err() error { return nil }

// Results returns the results in queue order.
func (r *Reporter) Results() []Result { return r.results }

// WriteTable writes the summary table of the results to w.
func WriteTable(w io.Writer, results []Result, color bool) {}

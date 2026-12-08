package eval

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
	"time"
)

// ANSI SGR sequences of the summary table. They are used only when the table
// goes to a terminal.
const (
	colorBold  = "\x1b[1m"
	colorReset = "\x1b[0m"
)

// jsonResult is one line of the JSONL report.
type jsonResult struct {
	Scenario string `json:"scenario"`
	Model    string `json:"model"`
	// Arm is the free-text label of the batch (--arm), "" when it has none.
	Arm string `json:"arm"`
	// Rep is the 1-based repetition inside the batch (--reps) and Seed the
	// seed the run order was shuffled with (--seed).
	Rep       int   `json:"rep"`
	Seed      int64 `json:"seed"`
	Pass      bool  `json:"pass"`
	Cancelled bool  `json:"cancelled,omitempty"`
	Turns     int   `json:"turns"`
	// TurnsAfterGreen is -1 when the run made no green check (D-046).
	TurnsAfterGreen int     `json:"turns_after_green"`
	Compactions     int     `json:"compactions"`
	InputTokens     int     `json:"input_tokens"`
	OutputTokens    int     `json:"output_tokens"`
	CachedTokens    int     `json:"cached_tokens"`
	CostUSD         float64 `json:"cost_usd"`
	DurationMS      int64   `json:"duration_ms"`
	// Metrics is embedded, so the run metrics of the result object (T196) are
	// fields of the row itself; they are zero when the run reported none.
	Metrics
	SessionPath  string `json:"session_path"`
	TornoVersion string `json:"torno_version"`
	// FailReason is "" on a pass and the machine-readable cause of the failure
	// otherwise.
	FailReason string `json:"fail_reason"`
	Error      string `json:"error,omitempty"`
}

// WriteJSONL writes one line per run: pass or fail, arm, repetition and seed of
// the batch, turns, turns after the first green check, tokens, cached tokens,
// cost, duration, the run metrics of the result object, session path,
// compactions, the torno version of the binary that ran it and, on a failure,
// its fail_reason. A run the harness interrupted carries "cancelled": true
// instead of a failure.
func WriteJSONL(w io.Writer, rs []Result) error {
	enc := json.NewEncoder(w)
	for _, r := range rs {
		line := jsonResult{
			Scenario: r.Scenario, Model: r.Model, Arm: r.Arm, Rep: r.Rep, Seed: r.Seed,
			Pass: r.Pass, Cancelled: r.Cancelled,
			Turns: r.Turns, TurnsAfterGreen: r.TurnsAfterGreen, Compactions: r.Compactions,
			InputTokens: r.Usage.InputTokens, OutputTokens: r.Usage.OutputTokens,
			CachedTokens: r.Usage.CachedTokens, CostUSD: r.Usage.CostUSD,
			DurationMS: r.Duration.Milliseconds(), Metrics: r.Metrics,
			SessionPath:  r.SessionPath,
			TornoVersion: r.TornoVersion, FailReason: r.FailReason, Error: r.Error,
		}
		if err := enc.Encode(line); err != nil {
			return fmt.Errorf("write jsonl: %w", err)
		}
	}
	return nil
}

// Reporter writes the results of one harness invocation to a JSONL report.
// Runs are added by their place in the queue and their lines are written in
// that order, whatever order the runs finish in, so the report of a parallel
// run is the report of a sequential one. It is safe for concurrent use and it
// keeps the results for the summary table.
type Reporter struct {
	mu   sync.Mutex
	w    io.Writer
	held map[int]Result // finished, still waiting for the runs before them
	next int            // place of the next line to write
	rs   []Result       // the written runs, in queue order
	err  error          // first write error
}

// NewReporter returns a Reporter that writes its lines to w. The places passed
// to Add are 0-based positions in the queue of runs.
func NewReporter(w io.Writer) *Reporter {
	return &Reporter{w: w, held: make(map[int]Result)}
}

// Add records the result of the run at place and writes every held result
// whose place is next, so the report keeps the queue order. The first write
// error is kept and later results are only collected.
func (r *Reporter) Add(place int, res Result) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.held[place] = res
	var batch []Result
	for {
		got, ok := r.held[r.next]
		if !ok {
			break
		}
		delete(r.held, r.next)
		r.next++
		r.rs = append(r.rs, got)
		batch = append(batch, got)
	}
	if len(batch) == 0 || r.err != nil {
		return
	}
	if err := WriteJSONL(r.w, batch); err != nil {
		r.err = err
	}
}

// Flush writes the results still waiting for a run before them, in queue
// order. A cancelled harness leaves a hole in the queue — a run that never
// started is not in the report — and every run that did start must still be
// written, so the harness calls Flush once no worker can add a result. It is a
// no-op when every place before them was written, and after it the report holds
// exactly the runs that ran, in queue order.
func (r *Reporter) Flush() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.held) == 0 || r.err != nil {
		return
	}
	places := make([]int, 0, len(r.held))
	for p := range r.held {
		places = append(places, p)
	}
	slices.Sort(places)

	batch := make([]Result, 0, len(places))
	for _, p := range places {
		res := r.held[p]
		delete(r.held, p)
		r.next = p + 1
		r.rs = append(r.rs, res)
		batch = append(batch, res)
	}
	if err := WriteJSONL(r.w, batch); err != nil {
		r.err = err
	}
}

// Results returns the collected runs in queue order.
func (r *Reporter) Results() []Result {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.rs)
}

// Err returns the first JSONL write error, if any.
func (r *Reporter) Err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

// FormatDuration renders a run duration for a human: 1.2s, 45s, 2m30s, 1h2m0s.
func FormatDuration(d time.Duration) string {
	if d < 10*time.Second {
		return d.Round(100 * time.Millisecond).String()
	}
	return d.Round(time.Second).String()
}

// WriteTable writes the summary of a harness run: a table with one row per
// model — passes out of runs, average turns, total cost and total run time —
// sorted by passes (most first), then by cost (cheapest first), then in the
// order the models appear in rs. A run the harness interrupted is not a run: it
// is out of the PASS denominator and out of the average turns, while its cost
// and its time are kept, because they were really spent; when there is one, a
// last line says how many runs were not completed. The header is bold when color
// is set.
func WriteTable(w io.Writer, rs []Result, color bool) {
	type totals struct {
		model        string
		runs, passes int
		cancelled    int
		turns        int
		cost         float64
		time         time.Duration
	}
	var rows []*totals
	byModel := make(map[string]*totals)
	var all totals
	for _, r := range rs {
		t := byModel[r.Model]
		if t == nil {
			t = &totals{model: r.Model}
			byModel[r.Model] = t
			rows = append(rows, t)
		}
		for _, s := range []*totals{t, &all} {
			if r.Cancelled {
				s.cancelled++
			} else {
				s.runs++
				if r.Pass {
					s.passes++
				}
				s.turns += r.Turns
			}
			s.cost += r.Usage.CostUSD
			s.time += r.Duration
		}
	}
	slices.SortStableFunc(rows, func(a, b *totals) int {
		if c := cmp.Compare(b.passes, a.passes); c != 0 {
			return c
		}
		return cmp.Compare(a.cost, b.cost)
	})

	// The table is built in a buffer so the header can be wrapped in its color
	// after tabwriter computed the column widths: escapes inside a cell would
	// count towards its width and break the alignment.
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "MODEL\tPASS\tAVG TURNS\tCOST\tTIME")
	for _, t := range rows {
		model := t.model
		if model == "" {
			model = "default"
		}
		avg := "-" // no completed run: nothing to average
		if t.runs > 0 {
			avg = fmt.Sprintf("%.1f", float64(t.turns)/float64(t.runs))
		}
		fmt.Fprintf(tw, "%s\t%d/%d\t%s\t$%.4f\t%s\n",
			model, t.passes, t.runs, avg, t.cost, FormatDuration(t.time))
	}
	tw.Flush()

	out := buf.String()
	if color {
		if i := strings.IndexByte(out, '\n'); i >= 0 {
			out = colorBold + out[:i] + colorReset + out[i:]
		}
	}
	io.WriteString(w, out)
	fmt.Fprintf(w, "total cost: $%.4f (%s, %d passed)\n", all.cost, plural(all.runs, "run"), all.passes)
	if all.cancelled > 0 {
		fmt.Fprintf(w, "cancelled: %s not completed\n", plural(all.cancelled, "run"))
	}
}

// plural renders n and the noun, with an s when n is not 1.
func plural(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

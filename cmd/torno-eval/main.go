// Command torno-eval runs the evaluation scenarios of a tasks root against one
// or more models and writes the results.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/edunavata/torno/internal/eval"
)

// Command line defaults.
const (
	defaultTasks    = "eval/tasks"
	defaultMaxTurns = 30
	defaultMaxCost  = 1.00
	// defaultPerModel keeps one run per model in flight: the free models
	// rate-limit, so the same model is not asked to run twice at once.
	defaultPerModel = 1
)

// heartbeatInterval is how often a run that is still going reports its elapsed
// time.
const heartbeatInterval = 30 * time.Second

// resultsDir is the directory of the default --jsonl file, under the home
// directory.
const resultsDir = "torno-results"

// ANSI SGR sequences of the progress lines. They are used only when stderr is a
// terminal and NO_COLOR is unset.
const (
	colorBold  = "\x1b[1m"
	colorGreen = "\x1b[32m"
	colorRed   = "\x1b[31m"
	colorReset = "\x1b[0m"
)

// defaultTornoArgs are the arguments a run passes to torno when no --torno-arg
// was given: the harness is unattended, so a scenario must be allowed to edit
// its files and to run the Go toolchain without asking.
var defaultTornoArgs = []string{
	"--permission-mode", "acceptEdits",
	"--allow", "Bash(go *)",
	"--allow", "Bash(gofmt *)",
}

// options is the parsed command line of one harness run.
type options struct {
	Models    []string      // --models; empty means the model torno is configured with
	Tasks     string        // --tasks, the scenario root
	Torno     string        // --torno; empty means "torno" from PATH
	TornoArgs []string      // --torno-arg, repeatable; empty means defaultTornoArgs
	MaxTurns  int           // --max-turns
	MaxCost   float64       // --max-cost, the dollar budget per run
	Jobs      int           // -j, runs in flight; 0 is resolved to one per model
	PerModel  int           // --per-model, most runs of the same model at once
	JSONL     string        // --jsonl; empty means the default file, "-" means stdout
	Timeout   time.Duration // --timeout; 0 means none
	Verbose   bool          // -v; forward each run's stderr
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// job is one scenario against one model: the unit of work of a harness run.
type job struct {
	idx      int // 1-based place in the queue, the [i/N] of its label
	scenario eval.Scenario
	model    string // the model asked for; empty means the configured one
	label    string // "[i/N] scenario model", fixed when the queue is built
}

// run parses the command line, loads every scenario under the tasks root, runs
// every scenario against every model — up to -j runs in flight, and no more
// than --per-model runs of the same model — and writes the JSONL report and the
// summary table. A failed run belongs to the report: only a bad command line
// (exit 2) or a setup error (exit 1) fails the command.
func run(args []string, stdout, stderr io.Writer) int {
	opt, err := parse(args, stderr)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return 0
	case err != nil:
		return 2
	}
	scs, err := scenarios(opt.Tasks)
	if err != nil {
		fmt.Fprintf(stderr, "torno-eval: %v\n", err)
		return 1
	}
	path, err := reportPath(opt.JSONL, time.Now())
	if err != nil {
		fmt.Fprintf(stderr, "torno-eval: %v\n", err)
		return 1
	}
	out, closeOut, err := reportWriter(path, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "torno-eval: %v\n", err)
		return 1
	}
	st := styler{color: useColor(stderr)}
	// Several runs write to stderr at the same time; wrapping it keeps each
	// progress, heartbeat or forwarded line whole.
	errw := &syncWriter{w: stderr}
	if path != "" {
		fmt.Fprintln(errw, st.bold("torno-eval: writing results to "+path))
	}

	// After a signal every run in flight is cancelled; the runs already done
	// keep their results, and the runs still queued fail at once instead of
	// writing to the model.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	models := opt.Models
	if len(models) == 0 {
		models = []string{""}
	}
	// The queue fixes the place of every run — scenario first, then model —
	// so the labels and the report stay deterministic whatever the finish
	// order.
	total := len(scs) * len(models)
	queue := make([]job, 0, total)
	for _, sc := range scs {
		for _, model := range models {
			i := len(queue) + 1
			queue = append(queue, job{
				idx: i, scenario: sc, model: model,
				label: runLabel(i, total, sc.Name, model),
			})
		}
	}

	rep := eval.NewReporter(out)
	runJob := func(j job) {
		fmt.Fprintln(errw, st.bold(j.label+": running..."))

		o := eval.Options{
			Torno: opt.Torno, TornoArgs: opt.TornoArgs, Models: []string{j.model},
			MaxTurns: opt.MaxTurns, MaxCostUSD: opt.MaxCost, Timeout: opt.Timeout,
		}
		stopBeat := func() {}
		if opt.Verbose {
			o.OnStderr = prefixed(errw, verbosePrefix(j.idx, total, j.scenario.Name, j.model))
		} else {
			stopBeat = heartbeat(errw, j.label, time.Now(), heartbeatInterval)
		}

		got := eval.Run(ctx, j.scenario, o)
		stopBeat()
		for _, r := range got {
			progress(errw, st, j.label, r)
			rep.Add(j.idx-1, r)
		}
	}
	runQueue(queue, opt.Jobs, opt.PerModel, runJob)

	if err := rep.Err(); err != nil {
		fmt.Fprintf(errw, "torno-eval: %v\n", err)
		return 1
	}
	if err := closeOut(); err != nil {
		fmt.Fprintf(errw, "torno-eval: %v\n", err)
		return 1
	}
	if path != "" {
		fmt.Fprintln(errw, st.bold("torno-eval: results in "+path))
	}
	// The table is for a human, so it goes to stderr: stdout stays a clean
	// JSONL stream when no --jsonl file was given. The reporter holds the runs
	// in queue order, so the rows do not follow the finish order either.
	eval.WriteTable(errw, rep.Results(), st.color)
	return 0
}

// runQueue runs every job with at most inFlight of them going at once and at
// most perModel ones of the same model, calling do for each. It returns when
// every job has been run. A worker picks the first queued job whose model has a
// free slot, so a busy model never blocks the others; the place of a run in the
// queue is therefore not the order it starts in. A run whose context is already
// cancelled fails at once and keeps its line in the report.
func runQueue(jobs []job, inFlight, perModel int, do func(job)) {
	if inFlight > len(jobs) {
		inFlight = len(jobs)
	}
	if inFlight < 1 {
		inFlight = 1
	}
	if perModel < 1 {
		perModel = 1
	}
	var (
		mu      sync.Mutex
		cond    = sync.NewCond(&mu)
		pending = make([]int, len(jobs)) // queued job places, in queue order
		busy    = make(map[string]int)   // runs of a model in flight
	)
	for i := range pending {
		pending[i] = i
	}

	var wg sync.WaitGroup
	for range inFlight {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				pick := -1
				for k, i := range pending {
					if busy[jobs[i].model] < perModel {
						pick = k
						break
					}
				}
				if pick < 0 {
					if len(pending) == 0 {
						mu.Unlock()
						return
					}
					// Every queued job waits for a run of its model: wait
					// for one to finish, which broadcasts.
					cond.Wait()
					mu.Unlock()
					continue
				}
				j := jobs[pending[pick]]
				pending = append(pending[:pick], pending[pick+1:]...)
				busy[j.model]++
				mu.Unlock()

				do(j)

				mu.Lock()
				busy[j.model]--
				cond.Broadcast()
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
}

// syncWriter serialises the writes of the runs in flight, so two progress or
// forwarded lines cannot interleave inside one line.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// progress writes the one-line report of a finished run: its place in the
// queue, the scenario, the model, pass or fail, turns, cost, elapsed time,
// tokens and, on a failure, the first line of the reason. The label is the one
// the run was queued with, so interleaved lines stay readable. The table and
// the progress lines are for a human, so they go to stderr: stdout stays a
// clean JSONL stream when no --jsonl file was given.
func progress(w io.Writer, st styler, label string, r eval.Result) {
	verdict := st.fail("fail")
	if r.Pass {
		verdict = st.pass("pass")
	}
	line := fmt.Sprintf("%s: %s %d turns $%.4f %s in=%d out=%d cached=%d",
		label, verdict, r.Turns, r.Usage.CostUSD,
		elapsed(r.Duration), r.Usage.InputTokens, r.Usage.OutputTokens, r.Usage.CachedTokens)
	if !r.Pass {
		line += ": " + firstLine(r.Error)
	}
	fmt.Fprintln(w, line)
}

// runLabel is the "[i/N] scenario model" label of a run's lines.
func runLabel(i, total int, scenario, model string) string {
	return fmt.Sprintf("[%d/%d] %s %s", i, total, scenario, modelLabel(model))
}

// verbosePrefix is the "[i/N scenario model]" prefix of a forwarded stderr
// line.
func verbosePrefix(i, total int, scenario, model string) string {
	return fmt.Sprintf("[%d/%d %s %s]", i, total, scenario, modelLabel(model))
}

// modelLabel names the model of a run: the one --models asked for, or "default"
// when the model comes from the torno configuration.
func modelLabel(model string) string {
	if model == "" {
		return "default"
	}
	return model
}

// prefixed returns the func that forwards one line of a run's stderr to w,
// prefixed with the label of the run it came from.
func prefixed(w io.Writer, prefix string) func(string) {
	return func(line string) {
		fmt.Fprintf(w, "%s %s\n", prefix, line)
	}
}

// heartbeat writes a line every interval while a run is still going, with its
// elapsed time. The returned stop func stops it and waits for the goroutine, so
// the writer is never used after stop returns.
func heartbeat(w io.Writer, label string, start time.Time, interval time.Duration) (stop func()) {
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				fmt.Fprintf(w, "%s: still running (%s)\n", label, elapsed(time.Since(start)))
			}
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

// elapsed renders a run duration for a progress line: 1.2s, 2m30s, 1h0m0s.
func elapsed(d time.Duration) string {
	return d.Round(100 * time.Millisecond).String()
}

// firstLine returns the first line of s, trimmed.
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// styler wraps the human progress lines in ANSI colors when the output is a
// terminal.
type styler struct{ color bool }

// bold renders s as a heading.
func (s styler) bold(msg string) string { return s.paint(colorBold, msg) }

// pass renders s as a success.
func (s styler) pass(msg string) string { return s.paint(colorGreen, msg) }

// fail renders s as a failure.
func (s styler) fail(msg string) string { return s.paint(colorRed, msg) }

// paint wraps msg in color when colors are on.
func (s styler) paint(color, msg string) string {
	if !s.color {
		return msg
	}
	return color + msg + colorReset
}

// isTTY reports whether w is a terminal.
func isTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// useColor reports whether ANSI colors may be written to w: it must be a
// terminal and NO_COLOR must be unset.
func useColor(w io.Writer) bool {
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return false
	}
	return isTTY(w)
}

// parse reads the command line and writes the usage and the diagnostics of a
// bad command line to errw.
func parse(args []string, errw io.Writer) (options, error) {
	fs := flag.NewFlagSet("torno-eval", flag.ContinueOnError)
	fs.SetOutput(errw)
	fs.Usage = func() {
		fmt.Fprintln(errw, "usage: torno-eval [flags]")
		fmt.Fprintln(errw)
		fs.PrintDefaults()
	}
	var (
		models   = fs.String("models", "", "comma-separated `models` (default: the model torno is configured with)")
		tasks    = fs.String("tasks", defaultTasks, "scenario root `dir`")
		torno    = fs.String("torno", "", "`path` of the torno binary (default: torno from PATH)")
		maxTurns = fs.Int("max-turns", defaultMaxTurns, "model calls per run")
		maxCost  = fs.Float64("max-cost", defaultMaxCost, "dollar budget per run")
		jobs     = fs.Int("j", 0, "runs in flight (0: one per model)")
		perModel = fs.Int("per-model", defaultPerModel, "most runs of the same model at once")
		jsonl    = fs.String("jsonl", "", "results `file`, - for stdout (default: ~/"+resultsDir+"/eval-<timestamp>.jsonl)")
		timeout  = fs.Duration("timeout", 0, "limit for each torno run and verify.sh (0: none)")
		verbose  bool
		tornoArg stringList
	)
	fs.BoolVar(&verbose, "v", false, "forward each run's stderr, prefixed with its run label")
	fs.BoolVar(&verbose, "verbose", false, "alias of -v")
	fs.Var(&tornoArg, "torno-arg",
		"extra torno `argument`, repeatable (default: "+tornoArgsHelp()+")")
	if err := fs.Parse(args); err != nil {
		return options{}, err
	}
	if fs.NArg() > 0 {
		return options{}, badUsage(errw, "unexpected argument %q", fs.Arg(0))
	}
	switch {
	case *maxTurns < 0:
		return options{}, badUsage(errw, "--max-turns must not be negative")
	case *maxCost < 0:
		return options{}, badUsage(errw, "--max-cost must not be negative")
	case *timeout < 0:
		return options{}, badUsage(errw, "--timeout must not be negative")
	case *tasks == "":
		return options{}, badUsage(errw, "--tasks must not be empty")
	case *jobs < 0:
		return options{}, badUsage(errw, "-j must not be negative")
	case *perModel < 1:
		return options{}, badUsage(errw, "--per-model must be at least 1")
	}
	// Without --torno-arg the run gets the permissions a scenario needs.
	if len(tornoArg) == 0 {
		tornoArg = defaultTornoArgs
	}
	// Without -j every model runs one at a time, and the models run side by
	// side, so the default is one run per model in flight.
	ms := splitList(*models)
	if *jobs == 0 {
		*jobs = max(1, len(ms))
	}
	return options{
		Models: ms, Tasks: *tasks, Torno: *torno, TornoArgs: tornoArg,
		MaxTurns: *maxTurns, MaxCost: *maxCost, Jobs: *jobs, PerModel: *perModel,
		JSONL: *jsonl, Timeout: *timeout, Verbose: verbose,
	}, nil
}

// tornoArgsHelp renders defaultTornoArgs for the help of --torno-arg, quoting
// the values a shell would have to quote.
func tornoArgsHelp() string {
	parts := make([]string, 0, len(defaultTornoArgs))
	for _, a := range defaultTornoArgs {
		if strings.ContainsAny(a, " \t") {
			a = "'" + a + "'"
		}
		parts = append(parts, a)
	}
	return strings.Join(parts, " ")
}

// stringList is a repeatable string flag.
type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

// badUsage reports a value the flag package cannot check and returns it as the
// error of parse.
func badUsage(errw io.Writer, format string, args ...any) error {
	err := fmt.Errorf(format, args...)
	fmt.Fprintf(errw, "torno-eval: %v\n", err)
	fmt.Fprintln(errw, "run 'torno-eval -h' for usage")
	return err
}

// splitList splits a comma-separated flag value, dropping empty entries.
func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// scenarios loads every scenario directory under root, in name order. A
// directory that is not a scenario is an error: the root is the list of
// scenarios to run.
func scenarios(root string) ([]eval.Scenario, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("read tasks root: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil, fmt.Errorf("no scenarios under %s", root)
	}
	scs := make([]eval.Scenario, 0, len(names))
	for _, name := range names {
		sc, err := eval.Load(root, name)
		if err != nil {
			return nil, err
		}
		scs = append(scs, sc)
	}
	return scs, nil
}

// reportPath resolves --jsonl: "-" is stdout, an empty value is the default
// file under ~/torno-results, anything else is the given path.
func reportPath(flag string, now time.Time) (string, error) {
	switch flag {
	case "-":
		return "", nil
	case "":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("home directory: %w", err)
		}
		return defaultJSONLPath(home, now), nil
	}
	return flag, nil
}

// defaultJSONLPath is the results file of a run that was not given --jsonl:
// ~/torno-results/eval-YYYYMMDD-HHMMSS.jsonl.
func defaultJSONLPath(home string, now time.Time) string {
	return filepath.Join(home, resultsDir, "eval-"+now.Format("20060102-150405")+".jsonl")
}

// reportWriter returns the writer of the JSONL report and the func that closes
// it. An empty path means stdout; the parent directory of a path is created.
func reportWriter(path string, stdout io.Writer) (io.Writer, func() error, error) {
	if path == "" {
		return stdout, func() error { return nil }, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, nil, fmt.Errorf("results dir %s: %w", filepath.Dir(path), err)
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, nil, fmt.Errorf("results file %s: %w", path, err)
	}
	return f, f.Close, nil
}

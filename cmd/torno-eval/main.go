// Command torno-eval runs the evaluation scenarios of a tasks root against one
// or more models and writes the results.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/edunavata/torno/eval/tasks"
	"github.com/edunavata/torno/internal/eval"
)

// Command line defaults.
const (
	defaultTasks    = "eval/tasks/dev"
	defaultMaxTurns = 30
	defaultMaxCost  = 1.00
	// defaultReps runs every scenario and model once.
	defaultReps = 1
	// defaultPerModel keeps one run per model in flight: the free models
	// rate-limit, so the same model is not asked to run twice at once.
	defaultPerModel = 1
)

// exitUsage is the exit code of a bad command line (EX_USAGE), the one torno
// uses.
const exitUsage = 64

// exitCancelled is the exit code of a harness a signal stopped (SIGINT), the
// one torno uses.
const exitCancelled = 130

// Tiers of a harness run: which of the scenarios under --tasks to run. The
// smoke tier is the list eval/tasks marks as contaminated or easy, and the
// discriminating tier is every other scenario (R5).
const (
	// TierAll runs every scenario of the tasks root.
	TierAll = "all"
	// TierSmoke runs the smoke and regression scenarios only.
	TierSmoke = "smoke"
	// TierDiscriminating runs every scenario outside the smoke tier.
	TierDiscriminating = "discriminating"
)

// tiers lists the accepted --tier values, for the usage error and the help.
var tiers = []string{TierSmoke, TierDiscriminating, TierAll}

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
// was given: the harness is unattended, so a scenario must be able to edit its
// files and to run the Go toolchain without asking. The edit profile allows
// edits inside the working directory and, with the sandbox on, bash as well; no
// --allow rule is needed (D-030, supersedes D-029).
var defaultTornoArgs = []string{
	"--permission-mode", "edit",
}

// options is the parsed command line of one harness run.
type options struct {
	Models    []string      // --models; empty means the model torno is configured with
	Tasks     string        // --tasks, the scenario root
	Tier      string        // --tier: which scenarios of the root to run
	Torno     string        // --torno; empty means "torno" from PATH
	TornoArgs []string      // --torno-arg, repeatable; empty means defaultTornoArgs
	MaxTurns  int           // --max-turns
	MaxCost   float64       // --max-cost, the dollar budget per run
	Reps      int           // --reps, repetitions of every scenario and model
	Seed      int64         // --seed, the seed of the run order; 0 means from the time
	Arm       string        // --arm, free-text label of the batch, copied to every row
	Jobs      int           // -j, runs in flight; 0 is resolved to one per model
	PerModel  int           // --per-model, most runs of the same model at once
	JSONL     string        // --jsonl; empty means the default file, "-" means stdout
	Timeout   time.Duration // --timeout; 0 means none
	Verbose   bool          // -v; forward each run's stderr
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// subCompare is the subcommand that compares two result files.
const subCompare = "compare"

// compareOptions is the parsed command line of the compare subcommand.
type compareOptions struct {
	A, B string              // the two result files
	Opt  eval.CompareOptions // metric, bootstrap resamples and seed
	JSON bool                // --json: one object instead of the table
}

// runCompare parses the command line of the compare subcommand, loads the two
// result files and writes the analysis. A bad command line is a usage error
// (exit 64) and a result file that cannot be read is a setup error (exit 1).
func runCompare(args []string, stdout, stderr io.Writer) int {
	opt, err := parseCompare(args, stderr)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(stdout, compareHelpText)
		return 0
	case err != nil:
		return exitUsage
	}
	c, err := eval.CompareReports(opt.A, opt.B, opt.Opt)
	if err != nil {
		fmt.Fprintf(stderr, "torno-eval: %v\n", err)
		return 1
	}
	write := eval.WriteCompare
	if opt.JSON {
		write = eval.WriteCompareJSON
	}
	if err := write(stdout, c); err != nil {
		fmt.Fprintf(stderr, "torno-eval: %v\n", err)
		return 1
	}
	return 0
}

// parseCompare reads the command line of the compare subcommand. A bad command
// line is reported on errw — one error line and the hint to -h, as torno does —
// and -h is flag.ErrHelp.
func parseCompare(args []string, errw io.Writer) (compareOptions, error) {
	fs := flag.NewFlagSet("torno-eval compare", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var (
		metric = fs.String("metric", eval.MetricPass, "")
		boot   = fs.Int("boot", eval.DefaultCompareBoot, "")
		seed   = fs.Int64("seed", eval.DefaultCompareSeed, "")
		asJSON = fs.Bool("json", false, "")
	)
	// The usage puts the two files first and the flags after them, which the
	// flag package does not permute: the positional arguments are taken off the
	// front and what follows them is parsed again.
	var files []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return compareOptions{}, err
			}
			return compareOptions{}, badUsage(errw, parseError(err, args))
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		files = append(files, rest[0])
		args = rest[1:]
	}
	if len(files) != 2 {
		return compareOptions{}, badUsage(errw,
			fmt.Errorf("compare needs two result files, got %d", len(files)))
	}
	switch {
	case *metric != eval.MetricPass && *metric != eval.MetricCost:
		return compareOptions{}, badUsage(errw,
			fmt.Errorf("invalid --metric %q: must be %s or %s", *metric, eval.MetricPass, eval.MetricCost))
	case *boot < 1:
		return compareOptions{}, badUsage(errw, fmt.Errorf("invalid --boot %d: must be >= 1", *boot))
	case *seed < 0:
		return compareOptions{}, badUsage(errw, fmt.Errorf("invalid --seed %d: must be >= 0", *seed))
	}
	return compareOptions{
		A: files[0], B: files[1],
		Opt:  eval.CompareOptions{Metric: *metric, Boot: *boot, Seed: *seed},
		JSON: *asJSON,
	}, nil
}

// job is one scenario against one model: the unit of work of a harness run.
type job struct {
	idx      int // 1-based place in the queue, the [i/N] of its label
	scenario eval.Scenario
	model    string // the model asked for; empty means the configured one
	rep      int    // 1-based repetition inside the batch (--reps)
	label    string // "[i/N] scenario model", fixed when the queue is built
}

// buildQueue returns the runs of a batch: every (scenario, model, rep) triple,
// shuffled with seed, each with the place and the label its lines carry. The
// shuffle keeps provider drift and rate limits from lining up with an arm, and
// the same seed reproduces the same order (R2).
func buildQueue(scs []eval.Scenario, models []string, reps int, seed int64) []job {
	total := len(scs) * len(models) * reps
	queue := make([]job, 0, total)
	for _, sc := range scs {
		for _, model := range models {
			for rep := 1; rep <= reps; rep++ {
				queue = append(queue, job{scenario: sc, model: model, rep: rep})
			}
		}
	}
	r := rand.New(rand.NewPCG(uint64(seed), 0))
	r.Shuffle(len(queue), func(i, j int) { queue[i], queue[j] = queue[j], queue[i] })
	for i := range queue {
		queue[i].idx = i + 1
		queue[i].label = runLabel(i+1, total, queue[i].scenario.Name, queue[i].model)
	}
	return queue
}

// run parses the command line, loads every scenario under the tasks root, runs
// every scenario against every model — up to -j runs in flight, and no more
// than --per-model runs of the same model — and writes the JSONL report and the
// summary table. A failed run belongs to the report: only a bad command line
// (exit 64) or a setup error (exit 1) fails the command. A signal stops the
// harness: the runs in flight are cancelled and reported as such, the queued
// ones never start, and the command exits 130.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == subCompare {
		return runCompare(args[1:], stdout, stderr)
	}
	opt, err := parse(args, stderr)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(stdout, helpText)
		return 0
	case errors.Is(err, errVersion):
		info, ok := debug.ReadBuildInfo()
		fmt.Fprintln(stdout, versionLine(info, ok))
		return 0
	case err != nil:
		return exitUsage
	}
	scs, err := scenarios(opt.Tasks)
	if err != nil {
		fmt.Fprintf(stderr, "torno-eval: %v\n", err)
		return 1
	}
	scs = filterTier(scs, opt.Tier)
	if len(scs) == 0 {
		fmt.Fprintf(stderr, "torno-eval: no %s scenarios under %s\n", opt.Tier, opt.Tasks)
		return 1
	}
	// A missing torno binary is one setup error, not one failed run per
	// scenario.
	if _, err := exec.LookPath(tornoCommand(opt.Torno)); err != nil {
		fmt.Fprintf(stderr, "torno-eval: torno binary: %v\n", err)
		return 1
	}
	// The version of the binary the runs go to is printed in the banner and
	// recorded in every JSONL row, so a result can never come from a stale
	// torno (D-037).
	version, err := tornoVersion(context.Background(), tornoCommand(opt.Torno))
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

	// After a signal every run in flight is cancelled; the runs already done
	// keep their results, and the runs still queued fail at once instead of
	// writing to the model.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	models := opt.Models
	if len(models) == 0 {
		models = []string{""}
	}
	// A batch without --seed gets one from the clock, printed below and stored
	// in every row, so the order can be reproduced (R2).
	seed := opt.Seed
	if seed == 0 {
		seed = time.Now().UnixNano()
	}
	// The queue fixes the place of every run — the shuffled (scenario, model,
	// rep) triples — so the labels and the report stay deterministic whatever
	// the finish order.
	queue := buildQueue(scs, models, opt.Reps, seed)
	total := len(queue)
	fmt.Fprintln(errw, st.bold(startLine(len(scs), len(models), opt.Reps, min(opt.Jobs, total), version, path)))
	fmt.Fprintln(errw, st.bold(orderLine(seed)))

	rep := eval.NewReporter(out)
	runJob := func(j job) {
		// An interrupted harness starts no new run: this one is not printed and
		// not in the report.
		if ctx.Err() != nil {
			return
		}
		o := eval.Options{
			Torno: opt.Torno, TornoArgs: opt.TornoArgs, Models: []string{j.model},
			MaxTurns: opt.MaxTurns, MaxCostUSD: opt.MaxCost, Timeout: opt.Timeout,
			Verbose: opt.Verbose,
		}
		stopBeat := func() {}
		if opt.Verbose {
			// Quiet by default: a run says nothing until it ends.
			fmt.Fprintln(errw, st.bold(j.label+": running..."))
			o.OnStderr = prefixed(errw, verbosePrefix(j.idx, total, j.scenario.Name, j.model))
		} else {
			stopBeat = heartbeat(errw, j.label, time.Now(), heartbeatInterval)
		}

		got := eval.Run(ctx, j.scenario, o)
		stopBeat()
		for _, r := range got {
			r.TornoVersion = version
			r.Arm, r.Rep, r.Seed = opt.Arm, j.rep, seed
			progress(errw, st, j.label, r)
			rep.Add(j.idx-1, r)
		}
	}
	runQueue(ctx, queue, opt.Jobs, opt.PerModel, runJob)
	// A cancelled harness leaves a hole in the queue: the runs that were in
	// flight are still waiting for the runs before them, and the runs that
	// never started will never fill their place.
	rep.Flush()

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
	fmt.Fprintln(errw)
	// The table is for a human, so it goes to stderr: stdout stays a clean
	// JSONL stream when no --jsonl file was given. The reporter holds the runs
	// in queue order, so the rows do not follow the finish order either.
	eval.WriteTable(errw, rep.Results(), st.color)
	if ctx.Err() != nil {
		// The harness was interrupted: the runs that were in flight are in the
		// report as cancelled, the queued ones never started, and the exit code
		// is the one of a cancelled command.
		return exitCancelled
	}
	return 0
}

// runQueue runs every job with at most inFlight of them going at once and at
// most perModel ones of the same model, calling do for each. It returns when
// every job has been run. A worker picks the first queued job whose model has a
// free slot, so a busy model never blocks the others; the place of a run in the
// queue is therefore not the order it starts in. After a signal no worker starts
// a job: the jobs still queued are dropped, unprinted and out of the report.
func runQueue(ctx context.Context, jobs []job, inFlight, perModel int, do func(job)) {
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
				if ctx.Err() != nil {
					// Interrupted: the jobs still queued never start, so they
					// are neither printed nor in the report.
					mu.Unlock()
					return
				}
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

// maxReason is the most runes of a failure reason a progress line shows; the
// whole error stays in the JSONL report.
const maxReason = 100

// progress writes the one-line report of a finished run: its place in the
// queue, the scenario, the model, PASS, FAIL or cancelled, turns, cost, elapsed
// time and, on a failure, the short reason. A cancelled run is one a signal
// interrupted: it shows what it had already spent and carries no reason. The
// label is the one the run was queued with, so interleaved lines stay readable.
// The table and the progress lines are for a human, so they go to stderr: stdout
// stays a clean JSONL stream when no --jsonl file was given.
func progress(w io.Writer, st styler, label string, r eval.Result) {
	verdict := st.fail("FAIL")
	switch {
	case r.Cancelled:
		verdict = st.fail("cancelled")
	case r.Pass:
		verdict = st.pass("PASS")
	}
	line := fmt.Sprintf("%s: %s %d turns $%.4f %s",
		label, verdict, r.Turns, r.Usage.CostUSD, eval.FormatDuration(r.Duration))
	if !r.Pass && !r.Cancelled {
		line += " - " + shorten(failureReason(r), maxReason)
	}
	fmt.Fprintln(w, line)
}

// failureReason is the reason shown for a failed run: its Reason, or the first
// line of its Error when the run has none.
func failureReason(r eval.Result) string {
	if r.Reason != "" {
		return r.Reason
	}
	if line := firstLine(r.Error); line != "" {
		return line
	}
	return "failed"
}

// shorten cuts s to at most n runes, marking the cut with an ellipsis.
func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// startLine is the one line a run opens with: what is about to run, and which
// torno build produces the results (D-037). The version is the output of
// "<torno> --version". One repetition of every scenario and model is the
// default and is not spelled out.
func startLine(scenarios, models, reps, inFlight int, version, path string) string {
	what := fmt.Sprintf("%s x %s", plural(scenarios, "scenario"), plural(models, "model"))
	if reps > 1 {
		what += " x " + plural(reps, "rep")
	}
	line := fmt.Sprintf("torno-eval: %s = %s, %d in flight, %s",
		what, plural(scenarios*models*reps, "run"), inFlight, version)
	if path != "" {
		line += ", results to " + path
	}
	return line
}

// orderLine is the line that follows the start line: the seed of the run order
// of the batch, so the same order can be replayed (R2).
func orderLine(seed int64) string {
	return fmt.Sprintf("torno-eval: order seed %d (rerun with --seed %d)", seed, seed)
}

// tornoVersion is the one-line output of "<torno> --version" for the binary a
// run starts, so the banner and every JSONL row name the build that produced
// the results (D-037).
func tornoVersion(ctx context.Context, command string) (string, error) {
	out, err := exec.CommandContext(ctx, command, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("%s --version: %w", command, err)
	}
	line := firstLine(string(out))
	if line == "" {
		return "", fmt.Errorf("%s --version: no output", command)
	}
	return line, nil
}

// plural renders n and the noun, with an s when n is not 1.
func plural(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// tornoCommand is the torno binary a run starts: the one --torno names, or
// "torno" from PATH.
func tornoCommand(torno string) string {
	if torno == "" {
		return "torno"
	}
	return torno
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
				fmt.Fprintf(w, "%s: still running (%s)\n", label, eval.FormatDuration(time.Since(start)))
			}
		}
	}()
	return func() {
		close(done)
		<-finished
	}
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

// errVersion is the error of parse when --version asked for the version.
var errVersion = errors.New("version requested")

// helpText is the usage of torno-eval, laid out like the help of torno.
var helpText = fmt.Sprintf(`torno-eval: run the evaluation scenarios against one or more models.

usage:
  torno-eval [flags]
  torno-eval compare A.jsonl B.jsonl [flags]
  torno-eval --version

What to run:
  --tasks DIR          scenario root: one directory per scenario (default: %s)
  --tier NAME          which scenarios of the root to run: smoke (the
                       contaminated and easy tier of eval/tasks/dev, R5),
                       discriminating (every other scenario) or all
                       (default: %s)
  --models LIST        comma-separated models, aliases or raw ids
                       (default: the model torno is configured with)
  --torno PATH         torno binary (default: torno from PATH)
  --torno-arg ARG      extra torno argument (repeatable)
                       (default: %s)

Budget:
  --max-turns N        model calls per run (default: %d)
  --max-cost USD       dollar budget per run (default: %g)
  --timeout DURATION   limit for each torno run and verify.sh, e.g. 10m (default: none)

Repetitions:
  --reps K             run every scenario and model K times (default: %d)
  --seed N             seed of the run order, printed on stderr and stored in
                       every row: the same seed replays the same order
                       (default: derived from the time)
  --arm NAME           free-text label of the batch, copied to every row, for
                       a batch an A/B shares (default: none)

Parallelism:
  -j N                 runs in flight (default: one per model)
  --per-model N        most runs of the same model at once (default: %d)

Output:
  --jsonl FILE         results file, - for stdout
                       (default: ~/%s/eval-<timestamp>.jsonl)
  -v, --verbose        print a start line per run and its live output, as
                       it comes: each torno run gets -v
  -V, --version        print the version and exit
  -h, --help           show this help

Compare:
  torno-eval compare A.jsonl B.jsonl
                       paired analysis of the result files of two arms run on
                       the same scenarios: per arm the pass rate, pass^k, cost
                       per passed run and median turns, the paired difference
                       with a clustered bootstrap interval, the cost ratio B/A,
                       the sign test and a verdict line
                       (see 'torno-eval compare -h')

Quiet by default: stderr gets the start line, the seed of the run order, one
line per finished run (PASS, FAIL or cancelled, with turns, cost, time and, on
a failure, the reason) and a summary table with the total cost. stdout only
carries the JSONL report, with --jsonl -.

Exit codes:
  0    the harness ran (failed runs are in the report)
  1    setup error
  64   usage error
  130  cancelled (SIGINT, SIGTERM): runs in flight are cancelled, runs still
       queued are dropped and the summary counts them out
`, defaultTasks, TierAll, tornoArgsHelp(), defaultMaxTurns, defaultMaxCost, defaultReps, defaultPerModel, resultsDir)

// compareHelpText is the usage of the compare subcommand.
var compareHelpText = fmt.Sprintf(`torno-eval compare: paired analysis of the result files of two arms.

usage:
  torno-eval compare A.jsonl B.jsonl [flags]

A and B are the JSONL result files of two arms run on the same scenarios (two
torno-eval batches, split by --arm, --reps and --seed). The scenarios present in
both files are compared pairwise; the scenarios present in one file only are
listed and left out. The effect is the mean of the per-scenario differences
B - A, with a 95%% interval from a clustered bootstrap — the scenarios are
resampled with replacement and then the repetitions within each chosen
scenario — seeded so that the same seed prints the same interval.

Flags:
  --metric M           metric of the paired effect and the verdict: %s (pass
                       rate) or %s (cost per passed run) (default: %s)
  --boot N             bootstrap resamples (default: %d)
  --seed N             seed of the bootstrap, printed (default: %d)
  --json               print one JSON object with every number instead of the
                       table
  -h, --help           show this help

The verdict is 'difference detected' when the effect interval excludes 0 and
'no difference detected (CI includes 0)' when it includes 0. Two cases leave the
comparison inconclusive: 'inconclusive: no paired scenarios' when the two files
share no scenario, and 'inconclusive: CI undefined' when the paired scenarios
define no effect interval.

Exit codes:
  0    the analysis ran
  1    a result file could not be read
  64   usage error
`, eval.MetricPass, eval.MetricCost, eval.MetricPass, eval.DefaultCompareBoot, eval.DefaultCompareSeed)

// versionLine returns the one-line output of --version: the module version
// ("devel" when unknown) and the short vcs revision, marked dirty when the
// tree had local changes.
func versionLine(info *debug.BuildInfo, ok bool) string {
	version := "devel"
	var rev string
	var dirty bool
	if ok && info != nil {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			version = v
		}
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	switch {
	case rev == "":
		return "torno-eval " + version
	case dirty:
		return fmt.Sprintf("torno-eval %s (%s, dirty)", version, rev)
	}
	return fmt.Sprintf("torno-eval %s (%s)", version, rev)
}

// parseError rewrites the flag package's errors the way torno does: it echoes
// the token as typed (--bogus, not -bogus) and says "value" instead of
// "argument".
func parseError(err error, args []string) error {
	msg := err.Error()
	if name, ok := strings.CutPrefix(msg, "flag provided but not defined: -"); ok {
		return fmt.Errorf("unknown flag: %s", flagToken(args, name, false))
	}
	if name, ok := strings.CutPrefix(msg, "flag needs an argument: -"); ok {
		return fmt.Errorf("flag needs a value: %s", flagToken(args, name, true))
	}
	return err
}

// flagToken finds in args the flag token the user typed for name, without any
// "=value". An unknown flag is the first match; a flag missing its value is the
// last argument, so the last match. It falls back to the single-dash form.
func flagToken(args []string, name string, last bool) string {
	found := ""
	for _, a := range args {
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") {
			continue
		}
		tok, _, _ := strings.Cut(a, "=")
		if strings.TrimLeft(tok, "-") == name {
			found = tok
			if !last {
				break
			}
		}
	}
	if found == "" {
		return "-" + name
	}
	return found
}

// parse reads the command line. A bad command line is reported on errw — one
// error line and the hint to -h, as torno does — and returned as the error;
// -h is flag.ErrHelp and --version is errVersion, with nothing written.
func parse(args []string, errw io.Writer) (options, error) {
	fs := flag.NewFlagSet("torno-eval", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var (
		models   = fs.String("models", "", "")
		tasks    = fs.String("tasks", defaultTasks, "")
		tier     = fs.String("tier", TierAll, "")
		torno    = fs.String("torno", "", "")
		maxTurns = fs.Int("max-turns", defaultMaxTurns, "")
		maxCost  = fs.Float64("max-cost", defaultMaxCost, "")
		reps     = fs.Int("reps", defaultReps, "")
		seed     = fs.Int64("seed", 0, "")
		arm      = fs.String("arm", "", "")
		jobs     = fs.Int("j", 0, "")
		perModel = fs.Int("per-model", defaultPerModel, "")
		jsonl    = fs.String("jsonl", "", "")
		timeout  = fs.Duration("timeout", 0, "")
		version  = fs.Bool("version", false, "")
		verbose  bool
		tornoArg stringList
	)
	fs.BoolVar(&verbose, "v", false, "")
	fs.BoolVar(&verbose, "verbose", false, "")
	fs.BoolVar(version, "V", false, "")
	fs.Var(&tornoArg, "torno-arg", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return options{}, err
		}
		return options{}, badUsage(errw, parseError(err, args))
	}
	if *version {
		return options{}, errVersion
	}
	if fs.NArg() > 0 {
		return options{}, badUsage(errw, fmt.Errorf("unexpected argument %q", fs.Arg(0)))
	}
	switch {
	case *maxTurns < 0:
		return options{}, badUsage(errw, fmt.Errorf("invalid --max-turns %d: must be >= 0", *maxTurns))
	case *maxCost < 0:
		return options{}, badUsage(errw, fmt.Errorf("invalid --max-cost %v: must be >= 0", *maxCost))
	case *reps < 1:
		return options{}, badUsage(errw, fmt.Errorf("invalid --reps %d: must be >= 1", *reps))
	case *seed < 0:
		return options{}, badUsage(errw, fmt.Errorf("invalid --seed %d: must be >= 0", *seed))
	case *timeout < 0:
		return options{}, badUsage(errw, fmt.Errorf("invalid --timeout %v: must be >= 0", *timeout))
	case *tasks == "":
		return options{}, badUsage(errw, errors.New("invalid --tasks: must not be empty"))
	case !slices.Contains(tiers, *tier):
		return options{}, badUsage(errw,
			fmt.Errorf("invalid --tier %q: must be %s", *tier, strings.Join(tiers, ", ")))
	case *jobs < 0:
		return options{}, badUsage(errw, fmt.Errorf("invalid -j %d: must be >= 0", *jobs))
	case *perModel < 1:
		return options{}, badUsage(errw, fmt.Errorf("invalid --per-model %d: must be >= 1", *perModel))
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
		Models: ms, Tasks: *tasks, Tier: *tier, Torno: *torno, TornoArgs: tornoArg,
		MaxTurns: *maxTurns, MaxCost: *maxCost, Reps: *reps, Seed: *seed, Arm: *arm,
		Jobs: *jobs, PerModel: *perModel,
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

// badUsage reports a bad command line on errw and returns err as the error of
// parse.
func badUsage(errw io.Writer, err error) error {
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

// filterTier keeps the scenarios of a tier: smoke is the list eval/tasks/dev
// marks as contaminated or easy, discriminating is every scenario that is not
// in it, and all keeps every scenario of the root (R5).
func filterTier(scs []eval.Scenario, tier string) []eval.Scenario {
	if tier == TierAll {
		return scs
	}
	out := make([]eval.Scenario, 0, len(scs))
	for _, sc := range scs {
		if slices.Contains(tasks.Smoke, sc.Name) == (tier == TierSmoke) {
			out = append(out, sc)
		}
	}
	return out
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

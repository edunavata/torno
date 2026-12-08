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
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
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

// exitUsage is the exit code of a bad command line (EX_USAGE), the one torno
// uses.
const exitUsage = 64

// exitCancelled is the exit code of a harness a signal stopped (SIGINT), the
// one torno uses.
const exitCancelled = 130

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
// its files and to run the Go toolchain without asking. The stdin-prompt
// scenario checks its fix to ask.sh by running it, so the eval defaults also
// allow that one script, and nothing wider (D-029).
var defaultTornoArgs = []string{
	"--permission-mode", "acceptEdits",
	"--allow", "Bash(go *)",
	"--allow", "Bash(gofmt *)",
	"--allow", "Bash(bash ask.sh *)",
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
// (exit 64) or a setup error (exit 1) fails the command. A signal stops the
// harness: the runs in flight are cancelled and reported as such, the queued
// ones never start, and the command exits 130.
func run(args []string, stdout, stderr io.Writer) int {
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
	// The queue fixes the place of every run — scenario first, then model —
	// so the labels and the report stay deterministic whatever the finish
	// order.
	total := len(scs) * len(models)
	fmt.Fprintln(errw, st.bold(startLine(len(scs), len(models), min(opt.Jobs, total), version, path)))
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
// "<torno> --version".
func startLine(scenarios, models, inFlight int, version, path string) string {
	line := fmt.Sprintf("torno-eval: %s x %s = %s, %d in flight, %s",
		plural(scenarios, "scenario"), plural(models, "model"), plural(scenarios*models, "run"), inFlight, version)
	if path != "" {
		line += ", results to " + path
	}
	return line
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
  torno-eval --version

What to run:
  --tasks DIR          scenario root: one directory per scenario (default: %s)
  --models LIST        comma-separated models, aliases or raw ids
                       (default: the model torno is configured with)
  --torno PATH         torno binary (default: torno from PATH)
  --torno-arg ARG      extra torno argument (repeatable)
                       (default: %s)

Budget:
  --max-turns N        model calls per run (default: %d)
  --max-cost USD       dollar budget per run (default: %g)
  --timeout DURATION   limit for each torno run and verify.sh, e.g. 10m (default: none)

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

Quiet by default: stderr gets one line per finished run (PASS, FAIL or
cancelled, with turns, cost, time and, on a failure, the reason) and a summary
table with the total cost. stdout only carries the JSONL report, with --jsonl -.

Exit codes:
  0    the harness ran (failed runs are in the report)
  1    setup error
  64   usage error
  130  cancelled (SIGINT, SIGTERM): runs in flight are cancelled, runs still
       queued are dropped and the summary counts them out
`, defaultTasks, tornoArgsHelp(), defaultMaxTurns, defaultMaxCost, defaultPerModel, resultsDir)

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
		torno    = fs.String("torno", "", "")
		maxTurns = fs.Int("max-turns", defaultMaxTurns, "")
		maxCost  = fs.Float64("max-cost", defaultMaxCost, "")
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
	case *timeout < 0:
		return options{}, badUsage(errw, fmt.Errorf("invalid --timeout %v: must be >= 0", *timeout))
	case *tasks == "":
		return options{}, badUsage(errw, errors.New("invalid --tasks: must not be empty"))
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

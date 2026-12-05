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
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/edunavata/torno/internal/eval"
)

// Command line defaults.
const (
	defaultTasks    = "eval/tasks"
	defaultMaxTurns = 30
	defaultMaxCost  = 1.00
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
	JSONL     string        // --jsonl; empty means stdout
	Timeout   time.Duration // --timeout; 0 means none
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// run parses the command line, loads every scenario under the tasks root, runs
// them one after another and writes the JSONL report and the summary table. A
// failed run belongs to the report: only a bad command line (exit 2) or a setup
// error (exit 1) fails the command.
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
	out, closeOut, err := reportWriter(opt.JSONL, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "torno-eval: %v\n", err)
		return 1
	}

	// After a signal the run in flight is cancelled; the scenarios already done
	// keep their results.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	o := eval.Options{
		Torno: opt.Torno, TornoArgs: opt.TornoArgs, Models: opt.Models, MaxTurns: opt.MaxTurns,
		MaxCostUSD: opt.MaxCost, Timeout: opt.Timeout,
	}
	var rs []eval.Result
	total := len(scs) * runsPerScenario(opt.Models)
	done := 0
	for _, sc := range scs {
		got := eval.Run(ctx, sc, o)
		rs = append(rs, got...)
		for _, r := range got {
			done++
			progress(stderr, done, total, r)
		}
		if err := eval.WriteJSONL(out, got); err != nil {
			fmt.Fprintf(stderr, "torno-eval: %v\n", err)
			return 1
		}
	}
	if err := closeOut(); err != nil {
		fmt.Fprintf(stderr, "torno-eval: %v\n", err)
		return 1
	}
	// The table is for a human, so it goes to stderr: stdout stays a clean
	// JSONL stream when no --jsonl file was given.
	eval.WriteTable(stderr, rs)
	return 0
}

// progress writes the one-line report of a finished run: its place in the
// queue, the scenario, the model, pass or fail, turns and cost. The table and
// the progress lines are for a human, so they go to stderr: stdout stays a
// clean JSONL stream when no --jsonl file was given.
func progress(w io.Writer, i, total int, r eval.Result) {
	verdict := "fail"
	if r.Pass {
		verdict = "pass"
	}
	fmt.Fprintf(w, "[%d/%d] %s %s: %s %d turns $%.4f\n",
		i, total, r.Scenario, r.Model, verdict, r.Turns, r.Usage.CostUSD)
}

// runsPerScenario is how many results one scenario produces: one per --models
// entry, or one when the flag was empty and the model comes from the config.
func runsPerScenario(models []string) int {
	if len(models) == 0 {
		return 1
	}
	return len(models)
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
		jsonl    = fs.String("jsonl", "", "results `file` (default: stdout)")
		timeout  = fs.Duration("timeout", 0, "limit for each torno run and verify.sh (0: none)")
		tornoArg stringList
	)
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
	}
	// Without --torno-arg the run gets the permissions a scenario needs.
	if len(tornoArg) == 0 {
		tornoArg = defaultTornoArgs
	}
	return options{
		Models: splitList(*models), Tasks: *tasks, Torno: *torno, TornoArgs: tornoArg,
		MaxTurns: *maxTurns, MaxCost: *maxCost, JSONL: *jsonl, Timeout: *timeout,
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

// reportWriter returns the writer of the JSONL report and the func that closes
// it. An empty path means stdout.
func reportWriter(path string, stdout io.Writer) (io.Writer, func() error, error) {
	if path == "" {
		return stdout, func() error { return nil }, nil
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, nil, fmt.Errorf("results file %s: %w", path, err)
	}
	return f, f.Close, nil
}

// Package eval loads evaluation scenarios and runs torno against them in a
// temporary copy of the scenario repository.
package eval

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/shell"
)

// Scenario is one evaluation task: a directory with the starting code, the
// prompt and the hidden check.
type Scenario struct {
	Name string
	Dir  string
}

// Load returns the scenario name under root. Its directory must hold repo/ (the
// starting code), prompt.md (the prompt) and verify.sh (the hidden check).
func Load(root, name string) (Scenario, error) {
	if name == "" || name != filepath.Base(name) {
		return Scenario{}, fmt.Errorf("scenario name %q is not a plain directory name", name)
	}
	sc := Scenario{Name: name, Dir: filepath.Join(root, name)}
	for _, entry := range []string{"repo", "prompt.md", "verify.sh"} {
		if _, err := os.Stat(filepath.Join(sc.Dir, entry)); err != nil {
			return Scenario{}, fmt.Errorf("scenario %s: %w", name, err)
		}
	}
	return sc, nil
}

// Options configure a run.
type Options struct {
	Torno      string        // torno binary; empty means "torno" from PATH
	TornoArgs  []string      // extra torno arguments, appended to the command line
	Models     []string      // models to run; empty means the model torno is configured with
	MaxTurns   int           // --max-turns; 0 means the configured default
	MaxCostUSD float64       // dollar budget per run; 0 means no budget
	Timeout    time.Duration // limit for the torno run and for verify.sh; 0 means none

	// Verbose makes the run pass -v to torno, so the run reports one line per
	// agent event on its stderr and OnStderr forwards them while it goes on.
	Verbose bool

	// OnStderr, when set, receives each line of the run's stderr as it is
	// written, without its line ending.
	OnStderr func(line string)
}

// Result is the outcome of one scenario against one model.
type Result struct {
	Scenario string
	Model    string
	// Arm is the free-text label of the arm this run belongs to (--arm), empty
	// when the batch has none. The harness stamps it on the result, like
	// TornoVersion, so a batch can be split into arms after the fact (R1).
	Arm string
	// Rep is the 1-based repetition of the run inside its batch (--reps) and
	// Seed the seed the batch's run order was shuffled with (--seed). Both are
	// stamped by the harness.
	Rep       int
	Seed      int64
	Pass      bool
	Cancelled bool // the harness interrupted the run; neither a pass nor a failure
	Turns     int
	// TurnsAfterGreen is how many assistant messages the run spent after the
	// work was already verified: the first bash call running "make check" or
	// "go test" that did not fail, and the assistant messages after its result.
	// It is -1 when the run made no such call, or when its session could not be
	// read (D-046).
	TurnsAfterGreen int
	Compactions     int
	Usage           llm.Usage
	Duration        time.Duration // how long torno ran
	// Metrics are the run metrics of the result line (T196): the wall time
	// spent on the model and on the tools, what the tools did and how often
	// they failed, the provider retries, the model fallen back to and whether
	// the budget note rode on a tool result. They are the zero value on a run
	// that reported no result line.
	Metrics     Metrics
	SessionPath string
	// TornoVersion is the one-line output of "<torno> --version" for the
	// binary this run used, stamped by the harness so every JSONL row records
	// which build produced it (D-037). It is empty on a run that never started.
	TornoVersion string
	Error        string
	// Reason is the one-line cause of a failure for a human: the failed hidden
	// tests, the exit code of torno, the turn limit. It is empty on a pass and
	// is not part of the JSONL report.
	Reason string
	// FailReason is the machine-readable cause of a failure, one of the
	// fail* constants: verify_failed, max_turns, max_cost, timeout,
	// torno_error or setup_failed. A pass states no reason, and a cancelled
	// run is not a failure: both carry "".
	FailReason string
}

// Metrics are the run metrics torno reports in the result object (T196). The
// zero value means the run reported none.
type Metrics struct {
	ModelMS       int64  `json:"model_ms"`
	ToolMS        int64  `json:"tool_ms"`
	NumToolCalls  int    `json:"num_tool_calls"`
	NumToolErrors int    `json:"num_tool_errors"`
	NumRetries    int    `json:"num_retries"`
	ModelFallback string `json:"model_fallback"`
	BudgetNote    bool   `json:"budget_note"`
}

// Fail reasons of the JSONL report: the machine-readable cause of a failed run.
// A pass states no reason, and a cancelled run is not a failure: both carry "".
const (
	// failVerifyFailed is a run that ended and whose verify.sh failed.
	failVerifyFailed = "verify_failed"
	// failMaxTurns is a run that reached --max-turns (error_max_turns).
	failMaxTurns = "max_turns"
	// failMaxCost is a run that reached a cost budget, the harness's own or
	// torno's (error_max_cost).
	failMaxCost = "max_cost"
	// failTimeout is a run, or a verify.sh, that reached --timeout.
	failTimeout = "timeout"
	// failTornoError is a run that ended in an error: torno reported one
	// (error_during_execution, error_loop_detected, error_denied_streak), or
	// its stream ended without a usable result line.
	failTornoError = "torno_error"
	// failSetupFailed is a run the harness never started: the temp copy, the
	// git repository, the prompt or the torno binary failed.
	failSetupFailed = "setup_failed"
)

// ErrCostBudget is the Error of a run the dollar budget stopped.
const ErrCostBudget = "cost budget exceeded"

// ErrCancelled is the Error of a run the harness interrupted before it ended.
const ErrCancelled = "cancelled"

// Run runs sc against every model in opt, one after another, and returns one
// Result per model. A scenario that fails never stops the others. Every result
// also carries the turns the run spent after its first green check, measured
// from its session file (D-046).
func Run(ctx context.Context, sc Scenario, opt Options) []Result {
	models := opt.Models
	if len(models) == 0 {
		models = []string{""}
	}
	rs := make([]Result, 0, len(models))
	for _, m := range models {
		res := runOne(ctx, sc, opt, m)
		// How much of the run was spent after the work was already verified is
		// measured from the session file, which never fails the run (D-046).
		res.TurnsAfterGreen = turnsAfterGreen(res.SessionPath)
		rs = append(rs, res)
	}
	return rs
}

// runOne copies the scenario repository to a temp directory, makes it a clean
// git repository, runs torno on the prompt there and then verify.sh.
func runOne(ctx context.Context, sc Scenario, opt Options, model string) Result {
	res := Result{Scenario: sc.Name, Model: model}
	// An interrupted harness starts no new run: this one is cancelled before it
	// touched anything and spent nothing.
	if ctx.Err() != nil {
		return cancelled(res, outcome{})
	}
	dir, err := os.MkdirTemp("", "torno-eval-")
	if err != nil {
		return setupFailed(res, fmt.Errorf("temp dir: %w", err))
	}
	defer os.RemoveAll(dir)
	if err := copyTree(filepath.Join(sc.Dir, "repo"), dir); err != nil {
		return setupFailed(res, fmt.Errorf("copy repo: %w", err))
	}
	if err := gitInit(ctx, dir); err != nil {
		if ctx.Err() != nil {
			return cancelled(res, outcome{})
		}
		return setupFailed(res, err)
	}
	prompt, err := os.ReadFile(filepath.Join(sc.Dir, "prompt.md"))
	if err != nil {
		return setupFailed(res, fmt.Errorf("read prompt: %w", err))
	}

	// The sandbox verify.sh needs is checked before the run is paid for: with
	// none, the run is a setup error and torno never starts.
	vsh, err := verifyShell(ctx, dir, dir+".final")
	if err != nil {
		if ctx.Err() != nil {
			return cancelled(res, outcome{})
		}
		return setupFailed(res, err)
	}

	runCtx, stopRun := withTimeout(ctx, opt.Timeout)
	start := time.Now()
	out, over, err := runTorno(runCtx, dir, opt, tornoArgs(strings.TrimSpace(string(prompt)), model, opt))
	res.Duration = time.Since(start)
	stopRun()
	switch {
	case over:
		res.Error = ErrCostBudget
		res.Reason = ErrCostBudget
		res.FailReason = failMaxCost
		if opt.MaxCostUSD > 0 {
			res.Reason = fmt.Sprintf("%s ($%.2f)", ErrCostBudget, opt.MaxCostUSD)
		}
		return res
	case err != nil:
		// The signal stopped the run underneath it: that is a cancellation, not
		// a failure of the run.
		if ctx.Err() != nil {
			return cancelled(res, out)
		}
		res = failed(res, err)
		res.Reason = errorReason(err, "torno")
		res.FailReason = failReasonOnError(err)
		return res
	}

	// Turns, usage, compactions, metrics and the session path come from the
	// final result line, not from counting events.
	res.Turns, res.Compactions = out.NumTurns, out.NumCompactions
	res.Usage, res.SessionPath = out.Usage, out.SessionPath
	res.Metrics = out.Metrics
	if res.Model == "" {
		res.Model = out.Model
	}
	if !out.ok() {
		// The harness was interrupted, or torno itself stopped cancelled: the
		// turns and the cost it spent are the ones the run reported.
		if ctx.Err() != nil || out.Subtype == subCancelled {
			return cancelled(res, out)
		}
		res.Error = out.Error
		if res.Error == "" {
			res.Error = "torno reported an error"
		}
		res.Reason = tornoReason(out, res.Error)
		res.FailReason = failReasonOnSubtype(out.Subtype)
		return res
	}

	verifyCtx, stopVerify := withTimeout(ctx, opt.Timeout)
	reason, err := runVerify(verifyCtx, sc, dir, out.final, vsh)
	verifyErr := verifyCtx.Err()
	stopVerify()
	if err != nil {
		if ctx.Err() != nil {
			return cancelled(res, out)
		}
		res.Error = err.Error()
		res.Reason = cleanReason(reason)
		res.FailReason = failVerifyFailed
		switch {
		case errors.Is(verifyErr, context.DeadlineExceeded):
			res.Reason = "verify.sh timed out"
			res.FailReason = failTimeout
		case verifyErr != nil:
			// The harness stopped verify.sh under the run: neither a pass nor
			// a failure of the run.
			res.Reason = ErrCancelled
			res.FailReason = ""
		}
		return res
	}
	res.Pass = true
	return res
}

// cancelled is res as the result of a run the harness interrupted: neither a
// pass nor a failure, keeping the turns and the cost the run had already spent.
// out carries what the stream reported before the run stopped: its result line
// when it wrote one, else nothing, and then the usage of the events it had
// already emitted.
func cancelled(res Result, out outcome) Result {
	res.Pass = false
	res.Cancelled = true
	res.Error = ErrCancelled
	res.Reason = ErrCancelled
	res.FailReason = ""
	if out.Model != "" && res.Model == "" {
		res.Model = out.Model
	}
	if out.found {
		res.Turns, res.Compactions = out.NumTurns, out.NumCompactions
		res.Usage, res.SessionPath = out.Usage, out.SessionPath
		res.Metrics = out.Metrics
		return res
	}
	res.Turns = out.turns
	res.Usage.CostUSD = out.spent
	return res
}

// failed marks res as failed with err.
func failed(res Result, err error) Result {
	res.Error = err.Error()
	res.Reason = cleanReason(firstLine(res.Error))
	return res
}

// setupFailed marks res as a failure of the harness itself: the run never
// started, so the temp copy, the git repository, the prompt or the torno
// binary was the problem.
func setupFailed(res Result, err error) Result {
	res = failed(res, err)
	res.FailReason = failSetupFailed
	return res
}

// failReasonOnError is the fail reason of a run that ended in err: the harness
// timeout, or a failure of the run itself.
func failReasonOnError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return failTimeout
	}
	return failTornoError
}

// failReasonOnSubtype is the fail reason of a run torno reported as failed: the
// turn limit, the cost budget, or any other error.
func failReasonOnSubtype(subtype string) string {
	switch subtype {
	case subMaxTurns:
		return failMaxTurns
	case subMaxCost:
		return failMaxCost
	}
	return failTornoError
}

// errorReason is the Reason of a run that ended in err: a timeout and a
// cancellation are named as such, anything else is the first line of err. who
// names the process that was running.
func errorReason(err error, who string) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return who + " timed out"
	case errors.Is(err, context.Canceled):
		return ErrCancelled
	}
	return cleanReason(firstLine(err.Error()))
}

// tornoReason is the Reason of a run torno itself reported as failed: the turn
// limit by its message, anything else with the exit code of torno.
func tornoReason(out outcome, msg string) string {
	msg = firstLine(msg)
	switch {
	case out.Subtype == subMaxTurns:
		if out.Error == "" {
			return "max turns reached"
		}
		return cleanReason(msg)
	case out.exit > 0:
		return cleanReason(fmt.Sprintf("torno exit %d: %s", out.exit, msg))
	}
	return cleanReason(msg)
}

// cleanReason makes a short reason readable: a prefix repeated by nested error
// wrapping ("git init: git init: ...") is collapsed, and a trailing separator is
// dropped, so a reason never reads "step: step: cause" nor ends in a colon.
func cleanReason(s string) string {
	s = strings.TrimSpace(s)
	parts := strings.Split(s, ": ")
	kept := parts[:1]
	for _, p := range parts[1:] {
		if p != kept[len(kept)-1] {
			kept = append(kept, p)
		}
	}
	return strings.TrimRight(strings.Join(kept, ": "), ":")
}

// firstLine returns the first line of s, trimmed.
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// withTimeout bounds ctx with d, or returns a cancellable ctx when d is 0.
func withTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, d)
}

// outcome is what a stream-json run reported: its final result line, when one
// arrived, and the usage of the events it emitted before that.
type outcome struct {
	event
	found bool
	final string  // final assistant message of the result line; "" when none
	exit  int     // exit code of the process; 0 when it did not exit with a code
	spent float64 // cost of the usage_update lines seen
	turns int     // usage_update lines seen: one per model call
}

// resultText decodes the "result" field of the final result line. Only that line
// carries a string there; a tool_result line has an object, so a shape that does
// not decode to a string leaves the text empty and is ignored.
func resultText(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

// ok reports whether the run finished without an error. is_error is what the
// harness reads today and the subtype is what the exit codes follow, so both
// are checked.
func (o outcome) ok() bool {
	return o.found && !o.IsError && o.Subtype != subMaxTurns
}

// Result subtypes of the headless runner.
const (
	subMaxTurns  = "error_max_turns"
	subMaxCost   = "error_max_cost"
	subCancelled = "cancelled"
)

// event is the part of a stream-json line the runner reads. Unknown fields are
// ignored, so the format can grow without breaking the harness.
type event struct {
	Type           string          `json:"type"`
	Subtype        string          `json:"subtype"`
	IsError        bool            `json:"is_error"`
	Error          string          `json:"error"`
	Result         json.RawMessage `json:"result"` // string on the result line, object on tool_result lines
	NumTurns       int             `json:"num_turns"`
	NumCompactions int             `json:"num_compactions"`
	CostUSD        float64         `json:"total_cost_usd"`
	Usage          llm.Usage       `json:"usage"`
	Model          string          `json:"model"`
	SessionPath    string          `json:"session_path"`
	Metrics
}

// maxLine is the longest stream-json line accepted. The result line carries the
// final answer, so it can be long.
const maxLine = 1 << 20

// runTorno starts torno in dir and reads its stream-json events. The second
// return value reports that the cost budget stopped the run. The stream is
// cancelled as soon as the streamed cost passes maxCost.
func runTorno(ctx context.Context, dir string, opt Options, args []string) (outcome, bool, error) {
	bin := tornoBin(opt)
	var out outcome
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := exec.CommandContext(rctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = envWithoutGit()
	// A grandchild that outlives the killed process must not hold the pipes
	// open and hang Wait (the harness cancels the run, it cannot reap the
	// whole process tree).
	cmd.WaitDelay = 2 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return out, false, fmt.Errorf("%s: stdout pipe: %w", bin, err)
	}
	var stderr capped
	stderrW := io.Writer(&stderr)
	var fwd *lineWriter
	if opt.OnStderr != nil {
		fwd = &lineWriter{line: opt.OnStderr}
		stderrW = io.MultiWriter(&stderr, fwd)
	}
	cmd.Stderr = stderrW
	if err := cmd.Start(); err != nil {
		return out, false, fmt.Errorf("start %s: %w", bin, err)
	}

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64<<10), maxLine)
	var (
		over     bool
		parseErr error
	)
	for line := 1; sc.Scan(); line++ {
		b := bytes.TrimSpace(sc.Bytes())
		if len(b) == 0 {
			continue
		}
		var ev event
		if err := json.Unmarshal(b, &ev); err != nil {
			parseErr = fmt.Errorf("%s: parse stream line %d: %w", bin, line, err)
			cancel()
			break
		}
		switch ev.Type {
		case "usage_update":
			// A run killed before its result line still recorded what it spent:
			// every usage_update is one model call.
			out.turns++
			out.spent += ev.Usage.CostUSD
		case "result":
			out.event, out.found = ev, true
			out.final = resultText(ev.Result)
			// The result line carries the total; keep the larger of the two, so a
			// total that only counts the last call cannot hide the spent budget.
			out.spent = max(out.spent, ev.CostUSD)
			out.turns = max(out.turns, ev.NumTurns)
		}
		if opt.MaxCostUSD > 0 && out.spent > opt.MaxCostUSD {
			over = true
			cancel() // stop the run now, not after the next model call
			break
		}
	}
	scanErr := sc.Err()
	waitErr := cmd.Wait()
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		out.exit = exitErr.ExitCode()
	}
	if fwd != nil {
		fwd.flush()
	}

	switch {
	case parseErr != nil:
		return out, false, parseErr
	case over:
		return out, true, nil
	case scanErr != nil && !out.found && ctx.Err() != nil:
		// The run was cancelled or timed out; the read error is only the
		// pipe closing under the scanner.
		return out, false, fmt.Errorf("%s: %w", bin, ctx.Err())
	case scanErr != nil:
		return out, false, fmt.Errorf("%s: read stream: %w", bin, scanErr)
	case !out.found:
		if err := ctx.Err(); err != nil {
			return out, false, fmt.Errorf("%s: %w", bin, err)
		}
		return out, false, fmt.Errorf("%s: no result line in stream%s", bin, stderr.tail())
	case waitErr != nil && !out.IsError && !errors.Is(waitErr, exec.ErrWaitDelay):
		return out, false, fmt.Errorf("%s: %w%s", bin, waitErr, stderr.tail())
	}
	return out, false, nil
}

// tornoArgs builds the command line of one run: the arguments the runner owns
// first, then extra (Options.TornoArgs) last, so they can override them.
func tornoArgs(prompt, model string, opt Options) []string {
	args := []string{"-p", prompt, "--output-format", "stream-json"}
	if opt.MaxTurns > 0 {
		args = append(args, "--max-turns", strconv.Itoa(opt.MaxTurns))
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	if opt.Verbose {
		// -v is what makes torno print one line per agent event on its stderr,
		// which the harness forwards while the run goes on.
		args = append(args, "-v")
	}
	return append(args, opt.TornoArgs...)
}

// tornoBin returns the binary to run. A relative path is made absolute, because
// the command runs with the scenario copy as its working directory.
func tornoBin(opt Options) string {
	if opt.Torno == "" {
		return "torno"
	}
	if strings.ContainsRune(opt.Torno, filepath.Separator) {
		if abs, err := filepath.Abs(opt.Torno); err == nil {
			return abs
		}
	}
	return opt.Torno
}

// runVerify runs the scenario's verify.sh in the copy through sh, which exits 0
// when the task is done properly. final is the run's final assistant message:
// it is written to a file next to dir, outside the copy the model edited, and
// the path is passed in TORNO_FINAL. On a failure it returns the error and the
// short reason for a human.
//
// shortcut: the script travels as the argument of bash -c, so it must fit in
// one argument (128 KiB on Linux); move it to a file in the sandbox if one grows
// past that.
func runVerify(ctx context.Context, sc Scenario, dir, final string, sh shell.Shell) (string, error) {
	script, err := os.ReadFile(filepath.Join(sc.Dir, "verify.sh"))
	if err != nil {
		return "verify.sh: " + err.Error(), fmt.Errorf("verify.sh: %w", err)
	}
	finalPath := dir + ".final"
	if err := os.WriteFile(finalPath, []byte(final), 0o600); err != nil {
		return "verify.sh: " + err.Error(), fmt.Errorf("verify.sh: write final message: %w", err)
	}
	defer os.Remove(finalPath)
	// GOPROXY=off and GOFLAGS=-mod=mod: a scenario builds from its copy and
	// downloads nothing.
	var out bytes.Buffer
	res, err := sh.Run(ctx, shell.Cmd{
		Command: string(script),
		Dir:     dir,
		Env:     []string{"GOFLAGS=-mod=mod", "GOPROXY=off", "TORNO_FINAL=" + finalPath},
		Stream:  &out,
	})
	if err != nil {
		return "verify.sh: " + err.Error(), fmt.Errorf("verify.sh: %w", err)
	}
	if res.ExitCode != 0 {
		reason := verifyReason(out.String(), res.ExitCode)
		err := fmt.Errorf("verify.sh: exit status %d", res.ExitCode)
		if msg := strings.TrimSpace(out.String()); msg != "" {
			return reason, fmt.Errorf("%w: %s", err, msg)
		}
		return reason, err
	}
	return "", nil
}

// failedTestRE matches the line go test prints for a failed top-level test.
var failedTestRE = regexp.MustCompile(`(?m)^--- FAIL: (\w+)`)

// goErrorRE matches a compiler diagnostic: file.go:line:col: message.
var goErrorRE = regexp.MustCompile(`(?m)^\S+\.go:\d+:\d+: .+$`)

// maxNamedTests is how many failed test names a reason lists.
const maxNamedTests = 3

// verifyReason is the short reason of a verify.sh that exited with a non-zero
// code and wrote output: the failed tests by name, else the first compiler
// error, else the exit code and the first line of the output.
func verifyReason(output string, exit int) string {
	var names []string
	for _, m := range failedTestRE.FindAllStringSubmatch(output, -1) {
		if !slices.Contains(names, m[1]) {
			names = append(names, m[1])
		}
	}
	if len(names) > 0 {
		hidden := true
		for _, n := range names {
			hidden = hidden && strings.HasPrefix(n, "TestHidden")
		}
		shown := names[:min(len(names), maxNamedTests)]
		list := strings.Join(shown, ", ")
		if extra := len(names) - len(shown); extra > 0 {
			list += fmt.Sprintf(", +%d more", extra)
		}
		kind := "test"
		if hidden {
			kind = "hidden test"
		}
		if len(names) > 1 {
			kind += "s"
		}
		return fmt.Sprintf("%s %s failed", kind, list)
	}
	if strings.Contains(output, "[build failed]") || strings.Contains(output, "[setup failed]") {
		if m := goErrorRE.FindString(output); m != "" {
			return "build failed: " + m
		}
		return "build failed"
	}

	reason := "verify.sh failed"
	if exit >= 0 {
		reason = fmt.Sprintf("verify.sh exit %d", exit)
	}
	if line := firstLine(output); line != "" {
		reason += ": " + line
	}
	return reason
}

// envWithoutGit is the current environment without the GIT_* variables, so a
// harness running inside a git hook does not redirect git to the outer
// repository.
func envWithoutGit() []string {
	env := make([]string, 0, len(os.Environ()))
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GIT_") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

// gitInit makes dir a git repository with every file committed, so torno
// always runs against a clean tree.
func gitInit(ctx context.Context, dir string) error {
	steps := []struct {
		name string
		args []string
	}{
		{"init", []string{"-c", "init.defaultBranch=main", "init", "-q"}},
		{"add", []string{"add", "-A"}},
		{"commit", []string{
			"-c", "user.name=torno-eval", "-c", "user.email=eval@torno.invalid",
			"-c", "commit.gpgsign=false", "commit", "-q", "-m", "initial",
		}},
	}
	for _, step := range steps {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, step.args...)...)
		cmd.Env = envWithoutGit()
		if out, err := cmd.CombinedOutput(); err != nil {
			// The step names the command, so the caller does not have to repeat
			// it, and "git init: git init: ..." cannot happen.
			if msg := strings.TrimSpace(string(out)); msg != "" {
				return fmt.Errorf("git %s: %w: %s", step.name, err, msg)
			}
			return fmt.Errorf("git %s: %w", step.name, err)
		}
	}
	return nil
}

// copyTree copies the files of src into dst, keeping their mode.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
}

// lineWriter forwards the complete lines written to it to a func, keeping the
// partial line for the next write.
type lineWriter struct {
	buf  []byte
	line func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.line(strings.TrimSuffix(string(w.buf[:i]), "\r"))
		w.buf = w.buf[i+1:]
	}
	return len(p), nil
}

// flush forwards the last line when it came without a line ending.
func (w *lineWriter) flush() {
	if len(w.buf) == 0 {
		return
	}
	w.line(strings.TrimSuffix(string(w.buf), "\r"))
	w.buf = nil
}

// maxStderr is how much of torno's stderr is kept for the error message.
const maxStderr = 8 << 10

// capped collects the first maxStderr bytes written to it.
type capped struct {
	buf   []byte
	total int
}

func (c *capped) Write(p []byte) (int, error) {
	c.total += len(p)
	if room := maxStderr - len(c.buf); room > 0 {
		c.buf = append(c.buf, p[:min(len(p), room)]...)
	}
	return len(p), nil
}

// tail is the collected output, prefixed for an error message, and marked when
// it was cut short.
func (c *capped) tail() string {
	s := strings.TrimSpace(string(c.buf))
	if s == "" {
		return ""
	}
	if c.total > len(c.buf) {
		s += " (truncated)"
	}
	return ": " + s
}

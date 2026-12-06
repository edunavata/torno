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
	"strconv"
	"strings"
	"time"

	"github.com/edunavata/torno/internal/llm"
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

	// OnStderr, when set, receives each line of the run's stderr as it is
	// written, without its line ending.
	OnStderr func(line string)
}

// Result is the outcome of one scenario against one model.
type Result struct {
	Scenario    string
	Model       string
	Pass        bool
	Turns       int
	Compactions int
	Usage       llm.Usage
	Duration    time.Duration // how long torno ran
	SessionPath string
	Error       string
}

// ErrCostBudget is the Error of a run the dollar budget stopped.
const ErrCostBudget = "cost budget exceeded"

// Run runs sc against every model in opt, one after another, and returns one
// Result per model. A scenario that fails never stops the others.
func Run(ctx context.Context, sc Scenario, opt Options) []Result {
	models := opt.Models
	if len(models) == 0 {
		models = []string{""}
	}
	rs := make([]Result, 0, len(models))
	for _, m := range models {
		rs = append(rs, runOne(ctx, sc, opt, m))
	}
	return rs
}

// runOne copies the scenario repository to a temp directory, makes it a clean
// git repository, runs torno on the prompt there and then verify.sh.
func runOne(ctx context.Context, sc Scenario, opt Options, model string) Result {
	res := Result{Scenario: sc.Name, Model: model}
	dir, err := os.MkdirTemp("", "torno-eval-")
	if err != nil {
		return failed(res, fmt.Errorf("temp dir: %w", err))
	}
	defer os.RemoveAll(dir)
	if err := copyTree(filepath.Join(sc.Dir, "repo"), dir); err != nil {
		return failed(res, fmt.Errorf("copy repo: %w", err))
	}
	if err := gitInit(ctx, dir); err != nil {
		return failed(res, fmt.Errorf("git init: %w", err))
	}
	prompt, err := os.ReadFile(filepath.Join(sc.Dir, "prompt.md"))
	if err != nil {
		return failed(res, fmt.Errorf("read prompt: %w", err))
	}

	runCtx, stopRun := withTimeout(ctx, opt.Timeout)
	start := time.Now()
	out, over, err := runTorno(runCtx, dir, opt, tornoArgs(strings.TrimSpace(string(prompt)), model, opt.MaxTurns, opt.TornoArgs))
	res.Duration = time.Since(start)
	stopRun()
	switch {
	case over:
		res.Error = ErrCostBudget
		return res
	case err != nil:
		return failed(res, err)
	}

	// Turns, usage, compactions and the session path come from the final result
	// line, not from counting events.
	res.Turns, res.Compactions = out.NumTurns, out.NumCompactions
	res.Usage, res.SessionPath = out.Usage, out.SessionPath
	if res.Model == "" {
		res.Model = out.Model
	}
	if !out.ok() {
		res.Error = out.Error
		if res.Error == "" {
			res.Error = "torno reported an error"
		}
		return res
	}

	verifyCtx, stopVerify := withTimeout(ctx, opt.Timeout)
	err = runVerify(verifyCtx, sc, dir)
	stopVerify()
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.Pass = true
	return res
}

// failed marks res as failed with err.
func failed(res Result, err error) Result {
	res.Error = err.Error()
	return res
}

// withTimeout bounds ctx with d, or returns a cancellable ctx when d is 0.
func withTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, d)
}

// outcome is the final result line of a stream-json run.
type outcome struct {
	event
	found bool
}

// ok reports whether the run finished without an error. is_error is what the
// harness reads today and the subtype is what the exit codes follow, so both
// are checked.
func (o outcome) ok() bool {
	return o.found && !o.IsError && o.Subtype != subMaxTurns
}

// Result subtypes of the headless runner.
const subMaxTurns = "error_max_turns"

// event is the part of a stream-json line the runner reads. Unknown fields are
// ignored, so the format can grow without breaking the harness.
type event struct {
	Type           string    `json:"type"`
	Subtype        string    `json:"subtype"`
	IsError        bool      `json:"is_error"`
	Error          string    `json:"error"`
	NumTurns       int       `json:"num_turns"`
	NumCompactions int       `json:"num_compactions"`
	CostUSD        float64   `json:"total_cost_usd"`
	Usage          llm.Usage `json:"usage"`
	Model          string    `json:"model"`
	SessionPath    string    `json:"session_path"`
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
		spent    float64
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
			spent += ev.Usage.CostUSD
		case "result":
			out.event, out.found = ev, true
			// The result line carries the total; keep the larger of the two, so a
			// total that only counts the last call cannot hide the spent budget.
			spent = max(spent, ev.CostUSD)
		}
		if opt.MaxCostUSD > 0 && spent > opt.MaxCostUSD {
			over = true
			cancel() // stop the run now, not after the next model call
			break
		}
	}
	scanErr := sc.Err()
	waitErr := cmd.Wait()
	if fwd != nil {
		fwd.flush()
	}

	switch {
	case parseErr != nil:
		return out, false, parseErr
	case over:
		return out, true, nil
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
func tornoArgs(prompt, model string, maxTurns int, extra []string) []string {
	args := []string{"-p", prompt, "--output-format", "stream-json"}
	if maxTurns > 0 {
		args = append(args, "--max-turns", strconv.Itoa(maxTurns))
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	return append(args, extra...)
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

// runVerify runs the scenario's verify.sh in the copy, which exits 0 when the
// task is done properly.
func runVerify(ctx context.Context, sc Scenario, dir string) error {
	script, err := filepath.Abs(filepath.Join(sc.Dir, "verify.sh"))
	if err != nil {
		return fmt.Errorf("verify.sh: %w", err)
	}
	cmd := exec.CommandContext(ctx, "bash", script)
	cmd.Dir = dir
	cmd.Env = verifyEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("verify.sh: %w: %s", err, msg)
		}
		return fmt.Errorf("verify.sh: %w", err)
	}
	return nil
}

// verifyEnv is the environment for verify.sh: the current one without the Go
// settings the harness owns, plus GOPROXY=off and GOFLAGS=-mod=mod, so a
// scenario builds from its copy and downloads nothing. No sandbox is assumed:
// the harness runs the script directly.
func verifyEnv() []string {
	env := make([]string, 0, len(os.Environ())+2)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GOFLAGS=") || strings.HasPrefix(kv, "GOPROXY=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "GOFLAGS=-mod=mod", "GOPROXY=off")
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
			return fmt.Errorf("git %s: %w: %s", step.name, err, strings.TrimSpace(string(out)))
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

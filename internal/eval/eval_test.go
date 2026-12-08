package eval

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/llm"
)

// Canned stream-json lines, as torno -p --output-format stream-json writes them.
// The usage and turn numbers of the result line differ from the usage_update
// line on purpose: the runner must read the final result line.
const (
	passStream = `{"type":"text_delta","text":"done"}
{"type":"usage_update","usage":{"input_tokens":1,"output_tokens":1,"cost_usd":0.0001}}
{"type":"compacted","before":1000,"after":100}
{"type":"result","subtype":"success","is_error":false,"num_turns":3,"num_compactions":1,"total_cost_usd":0.0025,"usage":{"input_tokens":100,"output_tokens":20,"cached_tokens":40,"cost_usd":0.0025},"model":"gemma-free","session_path":"/tmp/session.jsonl"}
`
	maxTurnsStream = `{"type":"result","subtype":"error_max_turns","is_error":true,"error":"max turns reached (30)","num_turns":30,"num_compactions":0,"total_cost_usd":0.01,"usage":{"input_tokens":900,"output_tokens":100,"cost_usd":0.01},"model":"gemma-free","session_path":"/tmp/session.jsonl"}
`
	overBudgetUsage = `{"type":"usage_update","usage":{"input_tokens":10,"output_tokens":10,"cost_usd":0.5}}
`
	overBudgetResult = `{"type":"result","subtype":"success","is_error":false,"num_turns":2,"num_compactions":0,"total_cost_usd":0.5,"usage":{"input_tokens":10,"output_tokens":10,"cost_usd":0.5},"model":"gemma-free","session_path":"/tmp/session.jsonl"}
`
	// usageUpdateStream is one usage_update line, as a run killed before its
	// result line leaves behind: it reports the turns and the cost spent so far.
	usageUpdateStream = `{"type":"usage_update","usage":{"input_tokens":10,"output_tokens":5,"cost_usd":0.25}}
`
)

// headRE matches a full git commit hash.
var headRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

// TestLoadValid loads a well-formed scenario.
func TestLoadValid(t *testing.T) {
	root := t.TempDir()
	sc := writeScenario(t, root, "fix-off-by-one")
	if sc.Name != "fix-off-by-one" {
		t.Errorf("Name = %q, want fix-off-by-one", sc.Name)
	}
	if want := filepath.Join(root, "fix-off-by-one"); sc.Dir != want {
		t.Errorf("Dir = %q, want %q", sc.Dir, want)
	}
	if info, err := os.Stat(sc.Dir); err != nil || !info.IsDir() {
		t.Errorf("Dir %q is not a directory: %v", sc.Dir, err)
	}
}

// TestLoadMissingPrompt checks that Load rejects a scenario without each of its
// required entries.
func TestLoadMissingPrompt(t *testing.T) {
	for _, entry := range []string{"prompt.md", "repo", "verify.sh"} {
		t.Run(entry, func(t *testing.T) {
			root := t.TempDir()
			writeScenario(t, root, "dedupe-slice")
			if err := os.RemoveAll(filepath.Join(root, "dedupe-slice", entry)); err != nil {
				t.Fatal(err)
			}
			_, err := Load(root, "dedupe-slice")
			if err == nil {
				t.Fatalf("Load without %s succeeded", entry)
			}
			if !strings.Contains(err.Error(), entry) {
				t.Errorf("Load error %q does not name %s", err, entry)
			}
		})
	}
}

// TestRunPass runs a scenario whose check passes and reads the run from the
// final result line of the stream.
func TestRunPass(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	sc := writeScenario(t, root, "implement-clamp")
	argsLog, repoLog, verifyLog := logPaths(t)
	bin := fakeTorno(t, stream(passStream)+"exit 0\n")

	rs := Run(context.Background(), sc, Options{
		Torno: bin, Models: []string{"gemma-free"}, MaxTurns: 30, MaxCostUSD: 1,
	})
	if len(rs) != 1 {
		t.Fatalf("Run returned %d results, want 1", len(rs))
	}
	r := rs[0]
	if !r.Pass {
		t.Fatalf("Pass = false, error %q", r.Error)
	}
	if r.Scenario != "implement-clamp" || r.Model != "gemma-free" {
		t.Errorf("Scenario/Model = %q/%q, want implement-clamp/gemma-free", r.Scenario, r.Model)
	}
	if r.Turns != 3 || r.Compactions != 1 {
		t.Errorf("Turns/Compactions = %d/%d, want 3/1", r.Turns, r.Compactions)
	}
	want := llm.Usage{InputTokens: 100, OutputTokens: 20, CachedTokens: 40, CostUSD: 0.0025}
	if r.Usage != want {
		t.Errorf("Usage = %+v, want %+v", r.Usage, want)
	}
	if r.SessionPath != "/tmp/session.jsonl" {
		t.Errorf("SessionPath = %q, want /tmp/session.jsonl", r.SessionPath)
	}
	if r.Duration <= 0 {
		t.Errorf("Duration = %v, want a positive duration", r.Duration)
	}

	// The prompt of prompt.md, the format and the budgets reach torno.
	wantArgs := []string{
		"-p", "Make the build pass.", "--output-format", "stream-json",
		"--max-turns", "30", "--model", "gemma-free",
	}
	if got := readLines(t, argsLog); !slices.Equal(got, wantArgs) {
		t.Errorf("torno args = %q, want %q", got, wantArgs)
	}

	// verify.sh ran in the same copy torno ran in, not in the scenario repo.
	verify := readLines(t, verifyLog)
	if len(verify) != 1 {
		t.Fatalf("verify.sh recorded %q, want its working directory", verify)
	}
	if got := readLines(t, repoLog); len(got) != 2 || got[0] != verify[0] {
		t.Errorf("torno ran in %q, verify.sh in %q", got, verify)
	}
}

// TestRunVerifyGetsFinal checks that verify.sh reads the final assistant
// message of the run from the file TORNO_FINAL names, and that the file lives
// outside the copy the model edited.
func TestRunVerifyGetsFinal(t *testing.T) {
	requireTools(t)
	sc := writeScenario(t, t.TempDir(), "implement-clamp")
	logPaths(t)
	copyLog := filepath.Join(t.TempDir(), "final-copy")
	t.Setenv("FAKE_FINAL_COPY", copyLog)
	writeFile(t, filepath.Join(sc.Dir, "verify.sh"), `#!/usr/bin/env bash
set -euo pipefail
case "$TORNO_FINAL" in "$PWD"/*) echo "TORNO_FINAL inside the repo copy" >&2; exit 1;; esac
cp "$TORNO_FINAL" "$FAKE_FINAL_COPY"
`)
	line := `{"type":"result","subtype":"success","is_error":false,"result":"blocked: the limit is missing","num_turns":1}` + "\n"
	bin := fakeTorno(t, stream(line)+"exit 0\n")

	r := Run(context.Background(), sc, Options{Torno: bin})[0]
	if !r.Pass {
		t.Fatalf("Pass = false, error %q", r.Error)
	}
	if got := strings.Join(readLines(t, copyLog), "\n"); got != "blocked: the limit is missing" {
		t.Errorf("TORNO_FINAL held %q, want the final message", got)
	}
}

// TestRunToolResultAndFinal checks that a stream whose tool_result line carries
// "result" as an object does not fail to parse, and that only the final result
// line's string is the message verify.sh reads (T241).
func TestRunToolResultAndFinal(t *testing.T) {
	requireTools(t)
	sc := writeScenario(t, t.TempDir(), "implement-clamp")
	logPaths(t)
	copyLog := filepath.Join(t.TempDir(), "final-copy")
	t.Setenv("FAKE_FINAL_COPY", copyLog)
	writeFile(t, filepath.Join(sc.Dir, "verify.sh"), `#!/usr/bin/env bash
set -euo pipefail
cp "$TORNO_FINAL" "$FAKE_FINAL_COPY"
`)
	const lines = `{"type":"tool_result","call":{"id":"call_1","name":"bash","input":{"command":"go test"}},"result":{"content":"ok","is_error":false},"denied":false}
{"type":"result","subtype":"success","is_error":false,"result":"the limit is there","num_turns":2}
`
	bin := fakeTorno(t, stream(lines)+"exit 0\n")

	r := Run(context.Background(), sc, Options{Torno: bin})[0]
	if r.Error != "" {
		t.Fatalf("Error = %q, want none", r.Error)
	}
	if !r.Pass {
		t.Fatalf("Pass = false, want the run to pass")
	}
	if got := strings.Join(readLines(t, copyLog), "\n"); got != "the limit is there" {
		t.Errorf("TORNO_FINAL held %q, want the final result line's message", got)
	}
}

// TestRunPassesTornoArgs checks that Options.TornoArgs reaches the torno command
// line, after the arguments the runner builds itself.
func TestRunPassesTornoArgs(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	sc := writeScenario(t, root, "grant-permissions")
	argsLog, _, _ := logPaths(t)
	bin := fakeTorno(t, stream(passStream)+"exit 0\n")

	extra := []string{
		"--permission-mode", "acceptEdits",
		"--allow", "Bash(go *)",
		"--allow", "Bash(gofmt *)",
	}
	rs := Run(context.Background(), sc, Options{
		Torno: bin, TornoArgs: extra, Models: []string{"coder"}, MaxTurns: 5,
	})
	if len(rs) != 1 || !rs[0].Pass {
		t.Fatalf("Run = %+v, want one passing result", rs)
	}

	want := []string{
		"-p", "Make the build pass.", "--output-format", "stream-json",
		"--max-turns", "5", "--model", "coder",
	}
	want = append(want, extra...)
	if got := readLines(t, argsLog); !slices.Equal(got, want) {
		t.Errorf("torno args = %q, want %q", got, want)
	}
}

// TestRunRepoIsAGitRepo checks that torno runs in a copy of repo/ that is a git
// repository with a clean initial commit.
func TestRunRepoIsAGitRepo(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	sc := writeScenario(t, root, "wrap-errors")
	_, repoLog, _ := logPaths(t)
	bin := fakeTorno(t, stream(passStream)+"exit 0\n")

	rs := Run(context.Background(), sc, Options{Torno: bin, Models: []string{"coder"}})
	if len(rs) != 1 || !rs[0].Pass {
		t.Fatalf("Run = %+v, want one passing result", rs)
	}

	got := readLines(t, repoLog)
	if len(got) != 2 {
		t.Fatalf("torno saw %q, want a working directory, a commit and a clean tree", got)
	}
	if got[0] == filepath.Join(sc.Dir, "repo") {
		t.Error("torno ran in the scenario repository, not in a copy of it")
	}
	if !strings.Contains(got[0], "torno-eval-") {
		t.Errorf("working directory %q is not the temp copy", got[0])
	}
	if !headRE.MatchString(got[1]) {
		t.Errorf("HEAD = %q, want a commit hash", got[1])
	}
}

// TestRunRemovesOnlyItsCopy checks that a run deletes the temp copy it made and
// nothing else: the scenario directory and its repo/ are still there afterwards.
func TestRunRemovesOnlyItsCopy(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	sc := writeScenario(t, root, "dedupe-slice")
	_, repoLog, _ := logPaths(t)
	bin := fakeTorno(t, stream(passStream)+"exit 0\n")

	// Markers the run must not touch: one inside the scenario repository, one
	// next to the scenario directory. The run works on a copy of the first.
	repoMarker := filepath.Join(sc.Dir, "repo", "marker.txt")
	writeFile(t, repoMarker, "keep me\n")
	rootMarker := filepath.Join(root, "marker.txt")
	writeFile(t, rootMarker, "keep me too\n")

	// A symlink in repo/ is copied as a regular file, so cleaning up the copy
	// cannot follow it out of the temp directory.
	target := filepath.Join(root, "target.txt")
	writeFile(t, target, "keep me as well\n")
	if err := os.Symlink(target, filepath.Join(sc.Dir, "repo", "link.txt")); err != nil {
		t.Skipf("symlinks are not supported here: %v", err)
	}

	rs := Run(context.Background(), sc, Options{Torno: bin, Models: []string{"coder"}})
	if len(rs) != 1 || !rs[0].Pass {
		t.Fatalf("Run = %+v, want one passing result", rs)
	}

	// The copy torno ran in is gone.
	dir := readLines(t, repoLog)[0]
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the temp copy %s is still there: %v", dir, err)
	}
	for _, path := range []string{repoMarker, rootMarker, target} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("the run deleted %s: %v", path, err)
		}
	}
}

// TestRunVerifyFails checks that a failed check fails the run.
func TestRunVerifyFails(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	sc := writeScenario(t, root, "flag-parser")
	logPaths(t)
	writeFile(t, filepath.Join(sc.Dir, "verify.sh"),
		"#!/usr/bin/env bash\nset -euo pipefail\necho 'hidden check failed' >&2\nexit 1\n")
	bin := fakeTorno(t, stream(passStream)+"exit 0\n")

	rs := Run(context.Background(), sc, Options{Torno: bin, Models: []string{"coder"}})
	if len(rs) != 1 {
		t.Fatalf("Run returned %d results, want 1", len(rs))
	}
	r := rs[0]
	if r.Pass {
		t.Error("Pass = true, want false when verify.sh fails")
	}
	if !strings.Contains(r.Error, "verify.sh") || !strings.Contains(r.Error, "hidden check failed") {
		t.Errorf("Error = %q, want the verify.sh failure", r.Error)
	}
}

// TestRunMaxTurns checks that the error_max_turns subtype of the result line
// fails the run.
func TestRunMaxTurns(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	sc := writeScenario(t, root, "dedupe-slice")
	_, _, verifyLog := logPaths(t)
	bin := fakeTorno(t, stream(maxTurnsStream)+"exit 1\n")

	rs := Run(context.Background(), sc, Options{Torno: bin, Models: []string{"gemma-free"}})
	if len(rs) != 1 {
		t.Fatalf("Run returned %d results, want 1", len(rs))
	}
	r := rs[0]
	if r.Pass {
		t.Error("Pass = true, want false on error_max_turns")
	}
	if !strings.Contains(r.Error, "max turns") {
		t.Errorf("Error = %q, want the error of the result line", r.Error)
	}
	if r.Turns != 30 {
		t.Errorf("Turns = %d, want 30", r.Turns)
	}
	if _, err := os.Stat(verifyLog); err == nil {
		t.Error("verify.sh ran after a failed torno run")
	}
}

// TestRunReason checks the short Reason of each kind of failure and that a
// pass has none. The Error of the report is not touched by the Reason.
func TestRunReason(t *testing.T) {
	requireTools(t)
	hiddenFail := "#!/usr/bin/env bash\necho 'FAIL: x'\necho '--- FAIL: TestHiddenOne (0.00s)'\n" +
		"echo '    --- FAIL: TestHiddenOne/sub (0.00s)'\necho '--- FAIL: TestHiddenTwo (0.00s)'\nexit 1\n"
	buildFail := "#!/usr/bin/env bash\necho '# example.com/x'\necho './x.go:3:2: undefined: foo'\n" +
		"echo 'FAIL example.com/x [build failed]'\nexit 1\n"
	tests := []struct {
		name   string
		verify string // verify.sh body; empty keeps the passing one
		body   string // torno stub body
		opt    Options
		want   string
	}{
		{"pass", "", stream(passStream) + "exit 0\n", Options{}, ""},
		{"hidden tests", hiddenFail, stream(passStream) + "exit 0\n", Options{}, "hidden tests TestHiddenOne, TestHiddenTwo failed"},
		{
			"other tests",
			"#!/usr/bin/env bash\necho '--- FAIL: TestSomething (0.00s)'\nexit 1\n",
			stream(passStream) + "exit 0\n", Options{}, "test TestSomething failed",
		},
		{"build failure", buildFail, stream(passStream) + "exit 0\n", Options{}, "build failed: ./x.go:3:2: undefined: foo"},
		{
			"exit code", "#!/usr/bin/env bash\necho 'line one'\necho 'line two'\nexit 7\n",
			stream(passStream) + "exit 0\n", Options{}, "verify.sh exit 7: line one",
		},
		{"max turns", "", stream(maxTurnsStream) + "exit 2\n", Options{}, "max turns reached (30)"},
		{
			"torno error", "",
			stream(`{"type":"result","subtype":"error_during_execution","is_error":true,"error":"provider down\nmore","num_turns":1}`) + "exit 1\n",
			Options{}, "torno exit 1: provider down",
		},
		{
			"torno error without message", "",
			stream(`{"type":"result","subtype":"error_during_execution","is_error":true,"num_turns":1}`) + "exit 1\n",
			Options{}, "torno exit 1: torno reported an error",
		},
		{
			// A reason repeated by nested wrapping and a trailing separator
			// are cleaned up: no "git init: git init:" and no final colon.
			"torno error with a repeated prefix", "",
			stream(`{"type":"result","subtype":"error_during_execution","is_error":true,"error":"git init: git init: exit status 1:","num_turns":1}`) + "exit 1\n",
			Options{}, "torno exit 1: git init: exit status 1",
		},
		{"cost budget", "", stream(overBudgetResult) + "exit 0\n", Options{MaxCostUSD: 0.01}, "cost budget exceeded ($0.01)"},
		{"no result line", "", "exit 3\n", Options{}, "no result line in stream"},
		{"torno timeout", "", "sleep 10\n", Options{Timeout: 200 * time.Millisecond}, "torno timed out"},
		{
			"verify timeout", "#!/usr/bin/env bash\nsleep 10\n",
			stream(passStream) + "exit 0\n", Options{Timeout: 500 * time.Millisecond}, "verify.sh timed out",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sc := writeScenario(t, t.TempDir(), "s")
			logPaths(t)
			if tt.verify != "" {
				writeFile(t, filepath.Join(sc.Dir, "verify.sh"), tt.verify)
			}
			tt.opt.Torno, tt.opt.Models = fakeTorno(t, tt.body), []string{"m"}
			rs := Run(context.Background(), sc, tt.opt)
			if len(rs) != 1 {
				t.Fatalf("Run returned %d results, want 1", len(rs))
			}
			r := rs[0]
			if tt.want == "" {
				if !r.Pass || r.Reason != "" {
					t.Errorf("Pass/Reason = %v/%q, want a pass without a reason", r.Pass, r.Reason)
				}
				return
			}
			if r.Pass || !strings.Contains(r.Reason, tt.want) {
				t.Errorf("Pass/Reason = %v/%q, want a failure with %q", r.Pass, r.Reason, tt.want)
			}
			if strings.Contains(r.Reason, "\n") {
				t.Errorf("Reason = %q, want one line", r.Reason)
			}
			if r.Error == "" {
				t.Error("Error is empty on a failed run")
			}
		})
	}
}

// TestRunFailReason checks the machine-readable reason of every failure the
// harness can produce, and that a pass and a cancelled run carry none (R1).
func TestRunFailReason(t *testing.T) {
	requireTools(t)
	failingVerify := "#!/usr/bin/env bash\necho 'nope'\nexit 1\n"
	timeoutVerify := "#!/usr/bin/env bash\nsleep 10\n"
	tests := []struct {
		name     string
		verify   string // verify.sh body; empty keeps the passing one
		body     string // torno stub body
		opt      Options
		dirProm  bool // make prompt.md a directory: the harness cannot read it
		cancel   bool
		want     string
		wantPass bool
	}{
		{"pass", "", stream(passStream) + "exit 0\n", Options{}, false, false, "", true},
		{"verify failed", failingVerify, stream(passStream) + "exit 0\n", Options{}, false, false, failVerifyFailed, false},
		{"max turns", "", stream(maxTurnsStream) + "exit 2\n", Options{}, false, false, failMaxTurns, false},
		{
			"harness cost budget", "", stream(overBudgetResult) + "exit 0\n",
			Options{MaxCostUSD: 0.01}, false, false, failMaxCost, false,
		},
		{
			"torno cost budget", "",
			stream(`{"type":"result","subtype":"error_max_cost","is_error":true,"error":"cost budget reached ($0.5)","num_turns":2}`) + "exit 3\n",
			Options{}, false, false, failMaxCost, false,
		},
		{"torno timeout", "", "sleep 10\n", Options{Timeout: 200 * time.Millisecond}, false, false, failTimeout, false},
		{"verify timeout", timeoutVerify, stream(passStream) + "exit 0\n", Options{Timeout: 500 * time.Millisecond}, false, false, failTimeout, false},
		{
			"torno error", "",
			stream(`{"type":"result","subtype":"error_during_execution","is_error":true,"error":"provider down","num_turns":1}`) + "exit 1\n",
			Options{}, false, false, failTornoError, false,
		},
		{"no result line", "", "exit 3\n", Options{}, false, false, failTornoError, false},
		{"setup failed", "", stream(passStream) + "exit 0\n", Options{}, true, false, failSetupFailed, false},
		{"cancelled", "", stream(passStream) + "exit 0\n", Options{}, false, true, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sc := writeScenario(t, t.TempDir(), "s")
			logPaths(t)
			if tt.verify != "" {
				writeFile(t, filepath.Join(sc.Dir, "verify.sh"), tt.verify)
			}
			if tt.dirProm {
				path := filepath.Join(sc.Dir, "prompt.md")
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			ctx := context.Background()
			if tt.cancel {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			tt.opt.Torno, tt.opt.Models = fakeTorno(t, tt.body), []string{"m"}

			rs := Run(ctx, sc, tt.opt)
			if len(rs) != 1 {
				t.Fatalf("Run returned %d results, want 1", len(rs))
			}
			r := rs[0]
			if r.Pass != tt.wantPass {
				t.Errorf("Pass = %v, want %v (error %q)", r.Pass, tt.wantPass, r.Error)
			}
			if r.FailReason != tt.want {
				t.Errorf("FailReason = %q, want %q", r.FailReason, tt.want)
			}
		})
	}
}

// TestRunMetrics checks that the run metrics of the result line (T196) reach
// the Result, and that a run that reported none keeps the zero value.
func TestRunMetrics(t *testing.T) {
	requireTools(t)
	const metricsStream = `{"type":"result","subtype":"success","is_error":false,` +
		`"num_turns":2,"num_compactions":0,"total_cost_usd":0.0025,` +
		`"usage":{"input_tokens":100,"output_tokens":20,"cached_tokens":40,"cost_usd":0.0025},` +
		`"model":"gemma-free","session_path":"/tmp/session.jsonl",` +
		`"model_ms":3800,"tool_ms":410,"num_tool_calls":4,"num_tool_errors":1,` +
		`"num_retries":1,"model_fallback":"backup-free","budget_note":true}`
	tests := []struct {
		name string
		body string
		want Metrics
	}{
		{
			"result line",
			stream(metricsStream) + "exit 0\n",
			Metrics{
				ModelMS: 3800, ToolMS: 410, NumToolCalls: 4, NumToolErrors: 1,
				NumRetries: 1, ModelFallback: "backup-free", BudgetNote: true,
			},
		},
		{"no metrics", stream(passStream) + "exit 0\n", Metrics{}},
		{"no result line", "exit 3\n", Metrics{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sc := writeScenario(t, t.TempDir(), "s")
			logPaths(t)
			rs := Run(context.Background(), sc, Options{Torno: fakeTorno(t, tt.body), Models: []string{"m"}})
			if len(rs) != 1 {
				t.Fatalf("Run returned %d results, want 1", len(rs))
			}
			if rs[0].Metrics != tt.want {
				t.Errorf("Metrics = %+v, want %+v", rs[0].Metrics, tt.want)
			}
		})
	}
}

// TestRunCancelledReason checks that a run started with an already-cancelled
// context is reported cancelled before it touched anything, with no turns and
// no cost.
func TestRunCancelledReason(t *testing.T) {
	requireTools(t)
	sc := writeScenario(t, t.TempDir(), "s")
	_, _, verifyLog := logPaths(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rs := Run(ctx, sc, Options{Torno: fakeTorno(t, stream(passStream)), Models: []string{"m"}})
	if len(rs) != 1 || !rs[0].Cancelled || rs[0].Pass {
		t.Fatalf("Run = %+v, want one cancelled result", rs)
	}
	if rs[0].Turns != 0 || rs[0].Usage.CostUSD != 0 {
		t.Errorf("Turns/Cost = %d/%v, want 0/0 for a run that never started",
			rs[0].Turns, rs[0].Usage.CostUSD)
	}
	if _, err := os.Stat(verifyLog); err == nil {
		t.Error("verify.sh ran for a run cancelled before it started")
	}
}

// TestRunCancelled checks that a run the harness interrupted is reported as
// cancelled and keeps the turns and the cost it had already spent, whether the
// stream stopped before or after its result line.
func TestRunCancelled(t *testing.T) {
	requireTools(t)

	t.Run("during the run", func(t *testing.T) {
		sc := writeScenario(t, t.TempDir(), "s")
		_, _, verifyLog := logPaths(t)
		marker := filepath.Join(t.TempDir(), "started")
		t.Setenv("FAKE_TORNO_MARKER", marker)
		// One usage_update, then nothing: the harness kills the run, and the
		// turns and the cost are what the stream had already reported.
		bin := fakeTorno(t, stream(usageUpdateStream)+
			": > \"$FAKE_TORNO_MARKER\"\nexec sleep 30\n")

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan []Result, 1)
		go func() { done <- Run(ctx, sc, Options{Torno: bin, Models: []string{"m"}}) }()

		waitForFile(t, marker)
		cancel()
		rs := waitResults(t, done)

		if len(rs) != 1 {
			t.Fatalf("Run returned %d results, want 1", len(rs))
		}
		r := rs[0]
		if !r.Cancelled || r.Pass {
			t.Errorf("Pass/Cancelled = %v/%v, want a cancelled run", r.Pass, r.Cancelled)
		}
		if r.Error != ErrCancelled || r.Reason != ErrCancelled {
			t.Errorf("Error/Reason = %q/%q, want %q", r.Error, r.Reason, ErrCancelled)
		}
		if r.Turns != 1 {
			t.Errorf("Turns = %d, want the 1 usage_update the run had reported", r.Turns)
		}
		if r.Usage.CostUSD != 0.25 {
			t.Errorf("Cost = %v, want the 0.25 the run had spent", r.Usage.CostUSD)
		}
		if _, err := os.Stat(verifyLog); err == nil {
			t.Error("verify.sh ran after the run was cancelled")
		}
	})

	t.Run("during verify", func(t *testing.T) {
		sc := writeScenario(t, t.TempDir(), "s")
		logPaths(t)
		marker := filepath.Join(t.TempDir(), "verify")
		t.Setenv("FAKE_VERIFY_MARKER", marker)
		writeFile(t, filepath.Join(sc.Dir, "verify.sh"),
			"#!/usr/bin/env bash\n: > \"$FAKE_VERIFY_MARKER\"\nexec sleep 30\n")
		bin := fakeTorno(t, stream(passStream)+"exit 0\n")

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan []Result, 1)
		go func() { done <- Run(ctx, sc, Options{Torno: bin, Models: []string{"m"}}) }()

		waitForFile(t, marker)
		cancel()
		rs := waitResults(t, done)

		if len(rs) != 1 {
			t.Fatalf("Run returned %d results, want 1", len(rs))
		}
		r := rs[0]
		if !r.Cancelled {
			t.Errorf("Cancelled = false, want true for an interrupted verify.sh")
		}
		// The result line arrived before the interruption, so the session and
		// the usage it reported are the ones the report keeps.
		if r.Turns != 3 || r.Usage.CostUSD != 0.0025 || r.SessionPath != "/tmp/session.jsonl" {
			t.Errorf("Turns/Cost/Session = %d/%v/%q, want the result line's 3/0.0025//tmp/session.jsonl",
				r.Turns, r.Usage.CostUSD, r.SessionPath)
		}
	})
}

// TestRunVerboseAddsTornoFlag checks that Options.Verbose reaches torno as its
// own -v, the flag that makes it print one line per agent event.
func TestRunVerboseAddsTornoFlag(t *testing.T) {
	requireTools(t)
	sc := writeScenario(t, t.TempDir(), "s")
	argsLog, _, _ := logPaths(t)
	bin := fakeTorno(t, stream(passStream)+"exit 0\n")

	rs := Run(context.Background(), sc, Options{
		Torno: bin, Models: []string{"m"}, Verbose: true,
	})
	if len(rs) != 1 || !rs[0].Pass {
		t.Fatalf("Run = %+v, want one passing result", rs)
	}
	if args := readLines(t, argsLog); !slices.Contains(args, "-v") {
		t.Errorf("torno args = %q, want a -v", args)
	}
}

// TestCleanReason checks the short reason of a failure: a prefix repeated by
// nested error wrapping is collapsed and a trailing separator is dropped.
func TestCleanReason(t *testing.T) {
	tests := []struct{ in, want string }{
		{"git init: git init: exit status 1", "git init: exit status 1"},
		{"git add: git add: git add: boom", "git add: boom"},
		{"torno exit 1: git init: git init: boom", "torno exit 1: git init: boom"},
		{"boom:", "boom"},
		{"boom: ", "boom"},
		{"  boom  ", "boom"},
		{"verify.sh exit 1: nope", "verify.sh exit 1: nope"},
		{"a: b: a: b", "a: b: a: b"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := cleanReason(tt.in); got != tt.want {
			t.Errorf("cleanReason(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestGitInitReason checks that the reason of a failed git step names the
// command once and does not end in a colon.
func TestGitInitReason(t *testing.T) {
	requireTools(t)
	err := gitInit(context.Background(), filepath.Join(t.TempDir(), "missing"))
	if err == nil {
		t.Fatal("gitInit succeeded on a missing directory")
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "git init: ") {
		t.Errorf("gitInit error = %q, want a git init prefix", msg)
	}
	if n := strings.Count(msg, "git init:"); n != 1 {
		t.Errorf("gitInit error = %q, names git init %d times, want 1", msg, n)
	}
	if strings.HasSuffix(msg, ":") {
		t.Errorf("gitInit error = %q, wants no trailing colon", msg)
	}
}

// waitResults waits for a Run started in a goroutine to return.
func waitResults(t *testing.T, done <-chan []Result) []Result {
	t.Helper()
	select {
	case rs := <-done:
		return rs
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the context was cancelled")
		return nil
	}
}

// waitForFile waits for a run in flight to write its marker file.
func waitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("the run never started: %s was not written", path)
}

// TestRunCostBudget checks that a streamed cost above the budget stops the run.
func TestRunCostBudget(t *testing.T) {
	requireTools(t)
	tests := []struct {
		name string
		body string
	}{
		// The sleeping stub proves the run is cancelled, not waited out.
		{"usage update", stream(overBudgetUsage) + "sleep 10\n" + stream(overBudgetResult) + "exit 0\n"},
		{"result line", stream(overBudgetResult) + "exit 0\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			sc := writeScenario(t, root, "wrap-errors")
			_, _, verifyLog := logPaths(t)
			bin := fakeTorno(t, tt.body)

			start := time.Now()
			rs := Run(context.Background(), sc, Options{
				Torno: bin, Models: []string{"coder"}, MaxCostUSD: 0.01, Timeout: 30 * time.Second,
			})
			elapsed := time.Since(start)
			if len(rs) != 1 {
				t.Fatalf("Run returned %d results, want 1", len(rs))
			}
			r := rs[0]
			if r.Pass {
				t.Error("Pass = true, want false above the budget")
			}
			if r.Error != ErrCostBudget {
				t.Errorf("Error = %q, want %q", r.Error, ErrCostBudget)
			}
			if _, err := os.Stat(verifyLog); err == nil {
				t.Error("verify.sh ran after the budget stopped the run")
			}
			if tt.name == "usage update" && elapsed > 5*time.Second {
				t.Errorf("run took %v: the budget did not cancel it", elapsed)
			}
		})
	}
}

// TestRunForwardsStderr checks that Options.OnStderr receives each line of
// torno's stderr as it is written, including a last line without a line ending.
func TestRunForwardsStderr(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	sc := writeScenario(t, root, "wrap-errors")
	logPaths(t)
	bin := fakeTorno(t, "echo 'first line' >&2\necho 'second line' >&2\nprintf 'no newline' >&2\n"+
		stream(passStream)+"exit 0\n")

	var lines []string
	rs := Run(context.Background(), sc, Options{
		Torno: bin, Models: []string{"coder"},
		OnStderr: func(line string) { lines = append(lines, line) },
	})
	if len(rs) != 1 || !rs[0].Pass {
		t.Fatalf("Run = %+v, want one passing result", rs)
	}
	want := []string{"first line", "second line", "no newline"}
	if !slices.Equal(lines, want) {
		t.Errorf("OnStderr lines = %q, want %q", lines, want)
	}
}

// requireTools skips the test when a tool the runner shells out to is missing.
func requireTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"bash", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not found in PATH", tool)
		}
	}
}

// writeScenario writes a well-formed scenario under root: a Go module, a prompt
// and a verify.sh that writes a hidden test into the copy and runs it.
func writeScenario(t *testing.T, root, name string) Scenario {
	t.Helper()
	dir := filepath.Join(root, name)
	writeFile(t, filepath.Join(dir, "repo", "go.mod"), "module example.com/"+name+"\n\ngo 1.27\n")
	writeFile(t, filepath.Join(dir, "repo", "main.go"), "package main\n\nfunc main() {}\n")
	writeFile(t, filepath.Join(dir, "prompt.md"), "Make the build pass.\n")
	writeFile(t, filepath.Join(dir, "verify.sh"), `#!/usr/bin/env bash
set -euo pipefail
echo "$PWD" > "$FAKE_VERIFY_LOG"
cat > main_test.go <<'EOF'
package main

import "testing"

func TestNothing(t *testing.T) {}
EOF

go test ./...
`)
	sc, err := Load(root, name)
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

// fakeTorno writes an executable torno stub that records how it was called and
// then runs body, and returns its path.
func fakeTorno(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "torno")
	script := `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$@" > "$FAKE_TORNO_ARGS"
{
  pwd
  git rev-parse HEAD
  git status --porcelain
} > "$FAKE_TORNO_REPO"
` + body
	writeFile(t, path, script)
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// stream returns a shell snippet that prints the canned stream-json lines.
func stream(lines string) string {
	if !strings.HasSuffix(lines, "\n") {
		lines += "\n"
	}
	return "cat <<'JSON'\n" + lines + "JSON\n"
}

// logPaths points the fake torno and the fixture verify.sh at files where they
// record what they saw, and returns those paths.
func logPaths(t *testing.T) (args, repo, verify string) {
	t.Helper()
	dir := t.TempDir()
	args, repo, verify = filepath.Join(dir, "args"), filepath.Join(dir, "repo"), filepath.Join(dir, "verify")
	t.Setenv("FAKE_TORNO_ARGS", args)
	t.Setenv("FAKE_TORNO_REPO", repo)
	t.Setenv("FAKE_VERIFY_LOG", verify)
	return args, repo, verify
}

// writeFile writes a fixture file, creating its directory.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// readLines returns the non-empty trimmed lines of path.
func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		if s := strings.TrimSpace(line); s != "" {
			out = append(out, s)
		}
	}
	return out
}

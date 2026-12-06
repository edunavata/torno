// Package scripts_test runs the shell scripts of this directory the way a
// human does: a temp git repo with a bare origin, a Makefile whose check target
// passes, and a fake TORNO_BIN that logs its arguments and prints a json
// result. The scripts run in their own session (Setsid), so /dev/tty is
// unavailable and `ask` falls back to the answers fed on stdin.
package scripts_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// fakeTorno is the TORNO_BIN the script runs: it counts its invocations, logs
// its arguments, optionally creates a file in the worktree, prints one headless
// json result and exits with the code the test asked for. FAKE_TORNO_EXITS
// lists one exit code per invocation; a missing entry means 0.
const fakeTorno = `#!/usr/bin/env bash
set -euo pipefail

count=1
if [ -n "${FAKE_TORNO_COUNT:-}" ]; then
	count=$(($(cat "$FAKE_TORNO_COUNT" 2>/dev/null || echo 0) + 1))
	echo "$count" >"$FAKE_TORNO_COUNT"
fi
if [ -n "${FAKE_TORNO_ARGS:-}" ]; then
	printf '%s\n' "$*" >>"$FAKE_TORNO_ARGS"
fi
if [ -n "${FAKE_TORNO_TOUCH:-}" ]; then
	printf 'one\ntwo\nthree\n' >"$FAKE_TORNO_TOUCH"
fi
code=0
if [ -n "${FAKE_TORNO_EXITS:-}" ]; then
	code=$(printf '%s\n' $FAKE_TORNO_EXITS | awk -v n="$count" \
		'$0 != "" { i++; if (i == n) { print; found=1 } } END { if (!found) print 0 }')
fi
printf '{"type":"result","subtype":"%s","num_turns":%s,"total_cost_usd":%s,"result":"%s","session_path":"%s"}\n' \
	"${FAKE_TORNO_SUBTYPE:-success}" "${FAKE_TORNO_TURNS:-2}" "${FAKE_TORNO_COST:-0.01}" \
	"${FAKE_TORNO_RESULT-done}" "$PWD/session.jsonl"
exit "$code"
`

// fixture is the temp world the scripts run in.
type fixture struct {
	base   string
	root   string // the main checkout the scripts run from
	bin    string // the fake torno
	spec   string // a spec with "paths: *" and a prompt
	args   string // log of the arguments the fake torno received
	count  string // number of fake torno invocations
	home   string
	cache  string
	state  string
	script string // the scripts directory of the repository under test
}

// newFixture builds the temp repository: a bare origin, a main checkout with a
// Makefile whose check target is true, a clip.sh stub and the fake torno.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	requireTools(t)
	base := t.TempDir()
	f := &fixture{
		base:  base,
		root:  filepath.Join(base, "repo"),
		bin:   filepath.Join(base, "bin", "torno"),
		spec:  filepath.Join(base, "spec.md"),
		args:  filepath.Join(base, "torno-args.txt"),
		count: filepath.Join(base, "torno-count.txt"),
		home:  filepath.Join(base, "home"),
		cache: filepath.Join(base, "cache"),
		state: filepath.Join(base, "state"),
	}
	for _, dir := range []string{f.home, f.cache, f.state, filepath.Dir(f.bin)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.script, _ = filepath.Abs(".")

	writeFile(t, f.bin, fakeTorno, 0o755)
	writeFile(t, f.spec, "paths: *\nDo the task.\n", 0o644)
	writeFile(t, filepath.Join(f.root, "Makefile"), "check:\n\ttrue\n", 0o644)
	writeFile(t, filepath.Join(f.root, "README.md"), "fixture\n", 0o644)
	writeFile(t, filepath.Join(f.root, "scripts", "clip.sh"),
		"#!/usr/bin/env bash\ncat >/dev/null\necho clip\n", 0o755)

	origin := filepath.Join(base, "origin.git")
	f.git(t, "", "init", "--bare", "-b", "main", origin)
	f.git(t, "", "init", "-b", "main", f.root)
	f.git(t, f.root, "add", "-A")
	f.git(t, f.root, "commit", "-q", "-m", "init")
	f.git(t, f.root, "remote", "add", "origin", origin)
	f.git(t, f.root, "push", "-q", "-u", "origin", "main")
	return f
}

// env is the environment of a script run: a temp HOME and cache, a git
// identity, and the fake torno. The extra entries come last, so a test can
// override any of them.
func (f *fixture) env(extra ...string) []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + f.home,
		"XDG_CACHE_HOME=" + f.cache,
		"XDG_STATE_HOME=" + f.state,
		"XDG_CONFIG_HOME=" + filepath.Join(f.home, ".config"),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + filepath.Join(f.home, "gitconfig"),
		"GIT_AUTHOR_NAME=torno test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=torno test",
		"GIT_COMMITTER_EMAIL=test@example.com",
		"NO_COLOR=1",
		"TORNO_BIN=" + f.bin,
		"FAKE_TORNO_ARGS=" + f.args,
		"FAKE_TORNO_COUNT=" + f.count,
	}
	return append(env, extra...)
}

// git runs one git command and returns its trimmed output.
func (f *fixture) git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = f.env()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// run runs one script of the repository from the main checkout, with stdin
// closed to the given answers, and returns stdout, stderr and the exit code.
func (f *fixture) run(t *testing.T, name string, args []string, stdin string, extra ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bashPath(t), append([]string{filepath.Join(f.script, name)}, args...)...)
	cmd.Dir = f.root
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = f.env(extra...)
	// No controlling terminal: ask falls back to stdin.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err := cmd.Run()
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("run %s: %v", name, err)
		}
		code = exit.ExitCode()
	}
	return stdout.String(), stderr.String(), code
}

// invocations returns how many times the fake torno ran.
func (f *fixture) invocations(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(f.count)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("count file %q: %v", data, err)
	}
	return n
}

// argLog returns every argument the fake torno received, prompts included.
func (f *fixture) argLog(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(f.args)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// runRequest is the fixed part of a run-task.sh command line of the tests.
type runRequest struct {
	task int
	slug string
	args []string
}

// runTask runs run-task.sh with the task number of the request and its extra
// arguments, returning stdout, stderr and the exit code.
func (f *fixture) runTask(t *testing.T, req runRequest, stdin string, extra ...string) (string, string, int) {
	t.Helper()
	args := append([]string{strconv.Itoa(req.task), req.slug, f.spec}, req.args...)
	return f.run(t, "run-task.sh", args, stdin, extra...)
}

func TestRunTaskGateRun(t *testing.T) {
	t.Run("both sessions on max turns fail the run gate", func(t *testing.T) {
		f := newFixture(t)
		// y answers the closing question: the failed gate does not refuse it.
		_, stderr, code := f.runTask(t, runRequest{task: 71, slug: "gate-run"}, "y\n",
			"FAKE_TORNO_EXITS=2 2")
		if code != 1 {
			t.Fatalf("exit = %d, want 1 (no commit message); stderr:\n%s", code, stderr)
		}
		if want := "run-task: gate run: FAIL (run 2 ended on max turns, exit 2)"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
		if strings.Contains(stderr, "gate: PASS") {
			t.Errorf("a failed run still printed a gate PASS:\n%s", stderr)
		}
		if want := "gate FAIL: run (run 2 ended on max turns, exit 2)"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
		// y still entered the closing path: the script asks for a commit message.
		if !strings.Contains(stderr, "commit message:") {
			t.Errorf("the answer y was not accepted:\n%s", stderr)
		}
	})

	t.Run("a clean second session passes the run gate", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runTask(t, runRequest{task: 72, slug: "gate-run"}, "", "FAKE_TORNO_EXITS=2 0")
		if code != 0 {
			t.Fatalf("exit = %d, want 0 (question answered with the default); stderr:\n%s", code, stderr)
		}
		if want := "run-task: gate run: PASS"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
		if !strings.Contains(stderr, "run-task: gate: PASS") {
			t.Errorf("stderr does not contain a passing verdict:\n%s", stderr)
		}
		if want := "run-task: run 2 (fresh session):"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
	})

	t.Run("an empty summary fails the run gate", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runTask(t, runRequest{task: 73, slug: "gate-run"}, "", "FAKE_TORNO_RESULT=")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if want := "run-task: gate run: FAIL (empty summary)"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
		if !strings.Contains(stderr, "run-task: gate: FAIL") {
			t.Errorf("stderr does not contain a failing verdict:\n%s", stderr)
		}
	})
}

func TestRunTaskEscalate(t *testing.T) {
	t.Run("escalating runs a third session with the given model", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runTask(t, runRequest{task: 74, slug: "escalate", args: []string{"--escalate-model", "escalate/model"}},
			"y\n", "FAKE_TORNO_EXITS=2 2 0")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if n := f.invocations(t); n != 3 {
			t.Fatalf("torno ran %d times, want 3:\n%s", n, f.argLog(t))
		}
		if n := strings.Count(f.argLog(t), "--model escalate/model"); n != 1 {
			t.Errorf("--model escalate/model appears %d times, want 1:\n%s", n, f.argLog(t))
		}
		if want := "run-task: run 3 (escalated): escalate/model"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
		if !strings.Contains(stderr, "Both sessions hit max turns. Escalate to escalate/model? [y/N]") {
			t.Errorf("stderr does not contain the escalation question:\n%s", stderr)
		}
	})

	t.Run("a no answer leaves the worktree after two sessions", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runTask(t, runRequest{task: 75, slug: "escalate", args: []string{"--escalate-model", "escalate/model"}},
			"n\n", "FAKE_TORNO_EXITS=2 2")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if n := f.invocations(t); n != 2 {
			t.Fatalf("torno ran %d times, want 2:\n%s", n, f.argLog(t))
		}
		if !strings.Contains(stderr, "run-task: left ") {
			t.Errorf("stderr does not contain the left line:\n%s", stderr)
		}
	})

	t.Run("without a model it hints at the flag", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runTask(t, runRequest{task: 76, slug: "escalate"}, "", "FAKE_TORNO_EXITS=2 2")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if n := f.invocations(t); n != 2 {
			t.Fatalf("torno ran %d times, want 2:\n%s", n, f.argLog(t))
		}
		if want := "run-task: both sessions hit max turns; --escalate-model M retries with another model"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
	})
}

func TestRunTaskUntracked(t *testing.T) {
	f := newFixture(t)
	_, stderr, code := f.runTask(t, runRequest{task: 77, slug: "untracked"}, "",
		"FAKE_TORNO_TOUCH=new.txt")
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if want := " new.txt (new, 3 lines)"; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not contain %q:\n%s", want, stderr)
	}
	if strings.Contains(stderr, "no files changed") {
		t.Errorf("a run that created a file looks unchanged:\n%s", stderr)
	}
	report, err := os.ReadFile(filepath.Join(f.cache, "run-task", "t77.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(report), "changes:\n new.txt (new, 3 lines)") {
		t.Errorf("report does not list the new file under changes: \n%s", report)
	}
}

func TestRunTaskUsage(t *testing.T) {
	f := newFixture(t)
	bad := []struct {
		name string
		args []string
		want string
	}{
		{"no arguments", nil, "missing arguments: need N SLUG SPEC_FILE"},
		{"two arguments", []string{"12", "slug"}, "missing arguments: need N SLUG SPEC_FILE"},
		{"task number", []string{"x", "slug", "spec.md"}, "N must be a number: x"},
		{"slug", []string{"12", "Bad Slug", "spec.md"}, "invalid SLUG: Bad Slug (lowercase letters, digits and -)"},
		{"model value", []string{"12", "slug", "spec.md", "--model"}, "--model needs a value"},
		{"max turns value", []string{"12", "slug", "spec.md", "--max-turns"}, "--max-turns needs a value"},
		{"max turns number", []string{"12", "slug", "spec.md", "--max-turns", "x"}, "--max-turns must be a positive integer: x"},
		{"max turns zero", []string{"12", "slug", "spec.md", "--max-turns", "0"}, "--max-turns must be a positive integer: 0"},
		{"escalate value", []string{"12", "slug", "spec.md", "--escalate-model"}, "--escalate-model needs a value"},
		{"unknown option", []string{"12", "slug", "spec.md", "--nope"}, "unknown option: --nope"},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, code := f.run(t, "run-task.sh", tt.args, "")
			if code != 2 {
				t.Fatalf("exit = %d, want 2; stderr:\n%s", code, stderr)
			}
			if want := "run-task: " + tt.want; !strings.Contains(stderr, want) {
				t.Errorf("stderr does not contain %q:\n%s", want, stderr)
			}
			if !strings.Contains(stderr, "usage: scripts/run-task.sh") {
				t.Errorf("stderr does not print the usage:\n%s", stderr)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want it empty on a bad command line", stdout)
			}
		})
	}

	t.Run("help", func(t *testing.T) {
		for _, args := range [][]string{{"-h"}, {"--help"}, {"12", "slug", "spec.md", "--help"}} {
			stdout, stderr, code := f.run(t, "run-task.sh", args, "")
			if code != 0 {
				t.Fatalf("%q: exit = %d, want 0; stderr:\n%s", args, code, stderr)
			}
			if !strings.Contains(stdout, "usage: scripts/run-task.sh") {
				t.Errorf("%q: help did not go to stdout:\n%s", args, stdout)
			}
			for _, want := range []string{"--escalate-model M", "--verbose", "TORNO_BIN",
				"TORNO_TASK_MODEL", "TORNO_TASK_ESCALATE_MODEL"} {
				if !strings.Contains(stdout, want) {
					t.Errorf("%q: help does not mention %q:\n%s", args, want, stdout)
				}
			}
			if stderr != "" {
				t.Errorf("%q: help wrote to stderr: %q", args, stderr)
			}
		}
	})
}

func TestRunTaskVerbose(t *testing.T) {
	for _, flag := range []string{"-v", "--verbose"} {
		t.Run(flag, func(t *testing.T) {
			f := newFixture(t)
			stdout, stderr, code := f.runTask(t, runRequest{task: 78, slug: "verbose", args: []string{flag}}, "")
			if code != 0 {
				t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
			}
			if n := f.invocations(t); n != 1 {
				t.Fatalf("torno ran %d times, want 1", n)
			}
			if !strings.Contains(f.argLog(t), " -v") {
				t.Errorf("torno did not receive -v:\n%s", f.argLog(t))
			}
			out := stdout + stderr
			if strings.Contains(out, "heartbeat") {
				t.Errorf("verbose mode printed a heartbeat:\n%s", out)
			}
			if strings.Contains(out, "torno-tail") {
				t.Errorf("verbose mode printed a torno-tail hint:\n%s", out)
			}
			if want := "run-task: run 1: deepseek/deepseek-v4.1-flash, max 100 turns, in "; !strings.Contains(out, want) {
				t.Errorf("output does not contain %q:\n%s", want, out)
			}
		})
	}
}

func TestCloseTaskErrors(t *testing.T) {
	f := newFixture(t)

	t.Run("missing arguments", func(t *testing.T) {
		stdout, stderr, code := f.run(t, "close-task.sh", nil, "")
		if code != 2 {
			t.Fatalf("exit = %d, want 2; stderr:\n%s", code, stderr)
		}
		if want := "close-task: usage: close-task.sh <branch> <worktree>"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
		if stdout != "" {
			t.Errorf("stdout = %q, want it empty", stdout)
		}
	})

	t.Run("help", func(t *testing.T) {
		stdout, stderr, code := f.run(t, "close-task.sh", []string{"-h"}, "")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if !strings.Contains(stdout, "usage: close-task.sh <branch> <worktree>") {
			t.Errorf("help did not go to stdout:\n%s", stdout)
		}
		if stderr != "" {
			t.Errorf("help wrote to stderr: %q", stderr)
		}
	})

	t.Run("not on main", func(t *testing.T) {
		f.git(t, f.root, "checkout", "-q", "-b", "t1-other")
		_, stderr, code := f.run(t, "close-task.sh", []string{"t1-other", filepath.Join(f.base, "torno-t1")}, "")
		if code != 1 {
			t.Fatalf("exit = %d, want 1; stderr:\n%s", code, stderr)
		}
		if want := "close-task: run from the main checkout (on main)"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
	})

	t.Run("local changes on main", func(t *testing.T) {
		f.git(t, f.root, "checkout", "-q", "main")
		writeFile(t, filepath.Join(f.root, "scratch.txt"), "x\n", 0o644)
		defer os.Remove(filepath.Join(f.root, "scratch.txt"))
		_, stderr, code := f.run(t, "close-task.sh", []string{"t1-other", filepath.Join(f.base, "torno-t1")}, "")
		if code != 1 {
			t.Fatalf("exit = %d, want 1; stderr:\n%s", code, stderr)
		}
		if want := "close-task: main has local changes: commit or stash them first"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
	})
}

// requireTools skips the test when a tool the scripts shell out to is missing.
func requireTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"bash", "git", "awk", "wc"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not found in PATH", tool)
		}
	}
	_, pyErr := exec.LookPath("python3")
	_, jqErr := exec.LookPath("jq")
	if pyErr != nil && jqErr != nil {
		t.Skip("neither python3 nor jq found in PATH")
	}
}

// bashPath returns the bash the scripts run with.
func bashPath(t *testing.T) string {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found in PATH")
	}
	return bash
}

// writeFile writes a fixture file, creating its directory.
func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

package scripts_test

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestRunTaskGateCodeStaysInSandbox checks D-044 for the whole gate: every step
// that runs code of the worktree (make check, the named tests of the gate, the
// builds of the eval smoke check and every binary they make) goes through
// "<torno> sandbox --". The fake go and make log any call that reaches them
// without the FAKE_IN_SANDBOX the fake sandbox sets, so a gate step that runs on
// the host fails here whatever command it runs.
func TestRunTaskGateCodeStaysInSandbox(t *testing.T) {
	t.Parallel()
	realMake, err := exec.LookPath("make")
	if err != nil {
		t.Skip("make not found in PATH")
	}
	f := newFixture(t)
	writeFakeSmokeGo(t, f)
	writeFile(t, filepath.Join(filepath.Dir(f.bin), "make"), fakeMake, 0o755)
	// A diff in the eval harness runs the smoke check, and tests: runs go test.
	writeFile(t, f.spec, "paths: *\ntests: TestOne\nDo the task.\n", 0o644)
	sandboxLog := filepath.Join(f.base, "sandbox-args.txt")
	hostLog := filepath.Join(f.base, "host-calls.txt")
	goLog := filepath.Join(f.base, "go-args.txt")

	_, stderr, code := f.runTask(t, runRequest{task: 280, slug: "gate-sandbox"}, "",
		"FAKE_TORNO_TOUCH=internal/eval/eval.go", "FAKE_TORNO_SANDBOX_LOG="+sandboxLog,
		"FAKE_HOST_LOG="+hostLog, "FAKE_GO_LOG="+goLog, "FAKE_REAL_MAKE="+realMake)
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if want := "run-task: gate eval smoke: PASS"; !strings.Contains(stderr, want) {
		t.Fatalf("the smoke check did not run, so the test proves nothing; stderr does not contain %q:\n%s", want, stderr)
	}

	if host := readLines(t, hostLog); len(host) != 0 {
		t.Errorf("worktree code ran on the host, outside the sandbox (D-044):\n%s", strings.Join(host, "\n"))
	}
	var goCalls []string
	for _, line := range readLines(t, goLog) {
		goCalls = append(goCalls, strings.Fields(line)[0])
	}
	// The three calls must have happened (and in the sandbox: see above).
	if !slices.Equal(goCalls, []string{"test", "build", "build"}) {
		t.Errorf("go subcommands = %q, want [test build build]", goCalls)
	}
	var sandboxed []string
	for _, line := range readLines(t, sandboxLog) {
		// The bash -c script has newlines: only the first line of a call has the prefix.
		if _, argv, ok := strings.Cut(line, " sandbox -- "); ok {
			// Every verdict command starts from an empty build cache (T284).
			words := strings.Fields(argv)
			if len(words) < 3 || words[0] != "env" || words[1] != "GOCACHE=/tmp/torno-gate-go-build" {
				t.Errorf("sandboxed command %q does not run with a fresh GOCACHE", argv)
				continue
			}
			sandboxed = append(sandboxed, words[2])
		}
	}
	if want := []string{"make", "go", "bash"}; !slices.Equal(sandboxed, want) {
		t.Errorf("sandboxed commands = %q, want %q: make check, go test, the smoke check", sandboxed, want)
	}
}

// writeGitHooks tracks a pre-commit, pre-push and post-rewrite hook that log the
// directory they run from to $HOOK_LOG, and points core.hooksPath at the
// repository's .githooks like the real checkout does. The hooks are committed to
// main, so every worktree has its own copy of them.
func writeGitHooks(t *testing.T, f *fixture) {
	t.Helper()
	const hook = "#!/bin/sh\nprintf '%s %s\\n' \"$(basename \"$0\")\" \"$(cd \"$(dirname \"$0\")\" && pwd -P)\" >>\"${HOOK_LOG:-/dev/null}\"\n"
	for _, name := range []string{"pre-commit", "pre-push", "post-rewrite"} {
		writeFile(t, filepath.Join(f.root, ".githooks", name), hook, 0o755)
	}
	f.git(t, f.root, "add", "-A")
	f.git(t, f.root, "commit", "-q", "-m", "hooks")
	f.git(t, f.root, "push", "-q", "origin", "main")
	f.git(t, f.root, "config", "core.hooksPath", ".githooks")
}

// wantHooksFromMain fails unless the hook log has every named hook and every
// line ran from the main checkout's .githooks: a hook of the worktree is code the
// run could have written, and it would run on the host (D-044).
func wantHooksFromMain(t *testing.T, f *fixture, hookLog string, names ...string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(f.root)
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	for _, line := range readLines(t, hookLog) {
		name, dir, _ := strings.Cut(line, " ")
		seen = append(seen, name)
		if want := filepath.Join(root, ".githooks"); dir != want {
			t.Errorf("hook %s ran from %s, want the main checkout's %s", name, dir, want)
		}
	}
	for _, name := range names {
		if !slices.Contains(seen, name) {
			t.Errorf("hook %s did not run (ran: %q), so the test proves nothing about it", name, seen)
		}
	}
}

// TestRunTaskGitHooksFromMain checks the commit and push of run-task.sh: the
// hooks come from the main checkout, not from the worktree.
func TestRunTaskGitHooksFromMain(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeGitHooks(t, f)
	hookLog := filepath.Join(f.base, "hooks.txt")

	_, stderr, code := f.runTask(t, runRequest{task: 280, slug: "hooks"}, "y\n\n",
		"FAKE_TORNO_TOUCH=notes.txt", "HOOK_LOG="+hookLog)
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	wantHooksFromMain(t, f, hookLog, "pre-commit", "pre-push")
}

// TestCloseTaskGitHooksFromMain checks the rebase and push of close-task.sh the
// same way.
func TestCloseTaskGitHooksFromMain(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeGitHooks(t, f)
	wt := behindWorktree(t, f)
	hookLog := filepath.Join(f.base, "hooks.txt")

	_, stderr, code := f.run(t, "close-task.sh", []string{"t1-y", wt}, "",
		"CI_POLL_SECONDS=0", "HOOK_LOG="+hookLog)
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	wantHooksFromMain(t, f, hookLog, "post-rewrite", "pre-push")
}

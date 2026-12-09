// Package scripts_test runs the shell scripts of this directory the way a
// human does: a temp git repo with a bare origin, a Makefile whose check target
// passes, and a fake TORNO_BIN that logs its arguments and prints a json
// result. The scripts run in their own session (Setsid), so /dev/tty is
// unavailable and `ask` falls back to the answers fed on stdin.
//
// Every test builds its own world under t.TempDir and touches nothing shared,
// so the tests run in parallel: a shell script and a handful of git commands
// cost more than the assertions around them.
package scripts_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/edunavata/torno/internal/eval"
)

// fakeTorno is the TORNO_BIN the script runs: it counts its invocations, logs
// its arguments, optionally creates a file in the worktree (FAKE_TORNO_TOUCH),
// deletes one (FAKE_TORNO_RM), prints one headless json result and exits with
// the code the test asked for. FAKE_TORNO_EXITS lists one exit code per
// invocation; a missing entry means 0. FAKE_TORNO_RAW replaces the whole json
// line, so a test can feed an unreadable result. FAKE_TORNO_PROMPTS names a
// directory where each invocation writes its -p prompt to a file named after the
// invocation number. FAKE_TORNO_SESSION is written to the session file the json
// names, so a test can hand the script a run that left a session log behind.
//
// "sandbox -- CMD" is the verification gate of run-task.sh and close-task.sh
// (D-044): the stub appends "<cwd> sandbox -- <argv>" to FAKE_TORNO_SANDBOX_LOG
// and runs CMD on the host, because the test machine may not have bwrap.
// FAKE_TORNO_SANDBOX_EXIT makes it exit with that code instead, the way an
// unusable sandbox does. A sandbox call is not a torno run: it is neither
// counted nor logged as one. CMD runs with FAKE_IN_SANDBOX=1, which is how the
// fake go and make tell a sandboxed call from one on the host.
const fakeTorno = `#!/usr/bin/env bash
set -euo pipefail

if [ "${1:-}" = sandbox ]; then
	if [ -n "${FAKE_TORNO_SANDBOX_LOG:-}" ]; then
		printf '%s %s\n' "$PWD" "$*" >>"$FAKE_TORNO_SANDBOX_LOG"
	fi
	shift
	if [ "${1:-}" = -- ]; then shift; fi
	if [ -n "${FAKE_TORNO_SANDBOX_EXIT:-}" ]; then
		exit "$FAKE_TORNO_SANDBOX_EXIT"
	fi
	export FAKE_IN_SANDBOX=1
	exec "$@"
fi

count=1
if [ -n "${FAKE_TORNO_COUNT:-}" ]; then
	count=$(($(cat "$FAKE_TORNO_COUNT" 2>/dev/null || echo 0) + 1))
	echo "$count" >"$FAKE_TORNO_COUNT"
fi
if [ -n "${FAKE_TORNO_ARGS:-}" ]; then
	printf '%s\n' "$*" >>"$FAKE_TORNO_ARGS"
fi
if [ -n "${FAKE_TORNO_PROMPTS:-}" ]; then
	mkdir -p "$FAKE_TORNO_PROMPTS"
	prompt=
	while [ "$#" -gt 0 ]; do
		if [ "$1" = -p ] && [ "$#" -ge 2 ]; then prompt=$2; fi
		shift
	done
	printf '%s' "$prompt" >"$FAKE_TORNO_PROMPTS/$count"
fi
if [ -n "${FAKE_TORNO_TOUCH:-}" ]; then
	mkdir -p "$(dirname "$FAKE_TORNO_TOUCH")"
	printf 'one\ntwo\nthree\n' >"$FAKE_TORNO_TOUCH"
fi
if [ -n "${FAKE_TORNO_RM:-}" ]; then
	rm -f -- "$FAKE_TORNO_RM"
fi
if [ -n "${FAKE_TORNO_SESSION:-}" ]; then
	printf '%s\n' "$FAKE_TORNO_SESSION" >"$PWD/session.jsonl"
fi
code=0
if [ -n "${FAKE_TORNO_EXITS:-}" ]; then
	code=$(printf '%s\n' $FAKE_TORNO_EXITS | awk -v n="$count" \
		'$0 != "" { i++; if (i == n) { print; found=1 } } END { if (!found) print 0 }')
fi
if [ -n "${FAKE_TORNO_RAW:-}" ]; then
	printf '%s\n' "$FAKE_TORNO_RAW"
	exit "$code"
fi
printf '{"type":"result","subtype":"%s","num_turns":%s,"total_cost_usd":%s,"result":"%s","session_path":"%s"}\n' \
	"${FAKE_TORNO_SUBTYPE:-success}" "${FAKE_TORNO_TURNS:-2}" "${FAKE_TORNO_COST:-0.01}" \
	"${FAKE_TORNO_RESULT-done}" "$PWD/session.jsonl"
exit "$code"
`

// fakeGH is the gh on PATH: it logs its arguments, answers `run list` with an
// empty id for the first FAKE_GH_EMPTY calls and 42 after that, and `run
// watch` succeeds. FAKE_GH_COUNT is the file holding the call counter.
const fakeGH = `#!/usr/bin/env bash
set -euo pipefail

if [ -n "${FAKE_GH_LOG:-}" ]; then
	printf '%s\n' "$*" >>"$FAKE_GH_LOG"
fi
case "${1:-} ${2:-}" in
"run list")
	n=$(($(cat "$FAKE_GH_COUNT" 2>/dev/null || echo 0) + 1))
	echo "$n" >"$FAKE_GH_COUNT"
	if [ "$n" -le "${FAKE_GH_EMPTY:-0}" ]; then
		echo
	else
		echo 42
	fi
	;;
"run watch") ;;
*) exit 1 ;;
esac
`

// fakeSmokeGo is the go on PATH of the eval smoke tests: "build -o PATH PKG"
// writes a stub for that package instead of compiling it, and anything else
// fails. The stub of ./cmd/torno answers --version; the one of ./cmd/torno-eval
// writes FAKE_GO_ROW, a passing row by default, to the file its --jsonl names,
// so the smoke check sees the row a test asked for. FAKE_GO_STDERR makes it
// print that line, and FAKE_GO_EXIT makes it exit with that code and write no
// row at all, which is what a harness that cannot parse the stream does (T231).
// FAKE_GO_LOG records its arguments. "test" succeeds. A call, or a run of a binary
// it built, outside the fake sandbox (no FAKE_IN_SANDBOX) is appended to
// FAKE_HOST_LOG: code of the worktree that ran on the host (D-044).
const fakeSmokeGo = `#!/usr/bin/env bash
set -euo pipefail

if [ -n "${FAKE_GO_LOG:-}" ]; then
	printf '%s\n' "$*" >>"$FAKE_GO_LOG"
fi
if [ -z "${FAKE_IN_SANDBOX:-}" ] && [ -n "${FAKE_HOST_LOG:-}" ]; then
	printf 'go %s\n' "$*" >>"$FAKE_HOST_LOG"
fi
if [ "${1:-}" = test ]; then
	exit 0
fi
if [ "${1:-}" != build ]; then
	echo "fake go: only build and test are faked: $*" >&2
	exit 1
fi

shift
out=
pkg=
while [ "$#" -gt 0 ]; do
	case $1 in
	-o)
		out=${2:-}
		shift 2
		;;
	*)
		pkg=$1
		shift
		;;
	esac
done
if [ -z "$out" ] || [ -z "$pkg" ]; then
	echo "fake go: build needs -o PATH PKG" >&2
	exit 1
fi
mkdir -p "$(dirname "$out")"
case $pkg in
./cmd/torno)
	cat >"$out" <<'STUB'
#!/usr/bin/env bash
if [ -z "${FAKE_IN_SANDBOX:-}" ] && [ -n "${FAKE_HOST_LOG:-}" ]; then
	printf 'torno %s\n' "$*" >>"$FAKE_HOST_LOG"
fi
printf '%s\n' 'torno eval-smoke'
STUB
	;;
./cmd/torno-eval)
	cat >"$out" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
if [ -z "${FAKE_IN_SANDBOX:-}" ] && [ -n "${FAKE_HOST_LOG:-}" ]; then
	printf 'torno-eval %s\n' "$*" >>"$FAKE_HOST_LOG"
fi
jsonl=
while [ "$#" -gt 0 ]; do
	case $1 in
	--jsonl)
		jsonl=${2:-}
		shift 2
		;;
	*)
		shift
		;;
	esac
done
if [ -z "$jsonl" ]; then
	echo "fake torno-eval: no --jsonl" >&2
	exit 1
fi
if [ -n "${FAKE_GO_STDERR:-}" ]; then
	printf '%s\n' "$FAKE_GO_STDERR" >&2
fi
if [ -n "${FAKE_GO_EXIT:-}" ]; then
	exit "$FAKE_GO_EXIT"
fi
mkdir -p "$(dirname "$jsonl")"
if [ -n "${FAKE_GO_ROW:-}" ]; then
	printf '%s\n' "$FAKE_GO_ROW"
else
	printf '%s\n' '{"scenario":"one","model":"smoke","pass":true}'
fi >"$jsonl"
STUB
	;;
*)
	echo "fake go: unexpected package: $pkg" >&2
	exit 1
	;;
esac
chmod +x "$out"
`

// fakeMake is the make on PATH of the host-execution test: it logs a call outside
// the fake sandbox to FAKE_HOST_LOG, then runs the real make (FAKE_REAL_MAKE).
const fakeMake = `#!/usr/bin/env bash
set -euo pipefail
if [ -z "${FAKE_IN_SANDBOX:-}" ] && [ -n "${FAKE_HOST_LOG:-}" ]; then
	printf 'make %s\n' "$*" >>"$FAKE_HOST_LOG"
fi
exec "$FAKE_REAL_MAKE" "$@"
`

// writeFakeSmokeGo puts the fake go first in the PATH of the fixture, next to
// the fake torno and gh.
func writeFakeSmokeGo(t *testing.T, f *fixture) {
	t.Helper()
	writeFile(t, filepath.Join(filepath.Dir(f.bin), "go"), fakeSmokeGo, 0o755)
}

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
// Makefile whose check target is true, stubs for the scripts of the main
// checkout (clip.sh and close-task.sh, which run-task.sh calls relative to it)
// and the fake torno.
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
	for _, dir := range []string{f.home, f.cache, f.state, filepath.Dir(f.bin), filepath.Join(base, "tmp")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.script, _ = filepath.Abs(".")

	writeFile(t, f.bin, fakeTorno, 0o755)
	writeFile(t, filepath.Join(filepath.Dir(f.bin), "gh"), fakeGH, 0o755)
	writeFile(t, f.spec, "paths: *\nDo the task.\n", 0o644)
	writeFile(t, filepath.Join(f.root, "Makefile"), "check:\n\ttrue\n", 0o644)
	writeFile(t, filepath.Join(f.root, "README.md"), "fixture\n", 0o644)
	writeFile(t, filepath.Join(f.root, "scripts", "clip.sh"),
		"#!/usr/bin/env bash\ncat >/dev/null\necho clip\n", 0o755)
	writeFile(t, filepath.Join(f.root, "scripts", "close-task.sh"),
		"#!/usr/bin/env bash\nset -euo pipefail\necho \"close-task: $1 $2\"\n", 0o755)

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
		"PATH=" + filepath.Dir(f.bin) + string(os.PathListSeparator) + os.Getenv("PATH"),
		"FAKE_GH_COUNT=" + filepath.Join(f.base, "gh-count.txt"),
		"FAKE_GH_LOG=" + filepath.Join(f.base, "gh-args.txt"),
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
		"TMPDIR=" + filepath.Join(f.base, "tmp"),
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

// gitFail runs one git command that must fail and returns its combined output.
func (f *fixture) gitFail(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = f.env()
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("git %s: expected it to fail:\n%s", strings.Join(args, " "), out)
	}
	return string(out)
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

// ioctl runs one ioctl on fd with the given request and argument.
func ioctl(fd, req, arg uintptr) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, arg)
	if errno != 0 {
		return errno
	}
	return nil
}

// openPTY opens a pty pair. The caller decides what to do when /dev/ptmx is
// not usable.
func openPTY() (*os.File, *os.File, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, err
	}
	var unlock int32
	if err := ioctl(master.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); err != nil {
		master.Close()
		return nil, nil, err
	}
	var n int32
	if err := ioctl(master.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); err != nil {
		master.Close()
		return nil, nil, err
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR, 0)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

// ptyRun runs one script of the repository with a controlling terminal (a pty)
// and returns stdout, stderr and the exit code. The answers are typed on the
// terminal, so ask reads them from /dev/tty. The test is skipped when no pty
// can be opened.
func (f *fixture) ptyRun(t *testing.T, name string, args []string, answers []string, extra ...string) (string, string, int) {
	t.Helper()
	master, slave, err := openPTY()
	if err != nil {
		t.Skipf("cannot open a pty: %v", err)
	}
	defer master.Close()

	cmd := exec.Command(bashPath(t), append([]string{filepath.Join(f.script, name)}, args...)...)
	cmd.Dir = f.root
	cmd.Stdin = slave
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = f.env(extra...)
	// The slave is fd 0 in the child, so /dev/tty resolves to it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		slave.Close()
		t.Fatalf("start %s: %v", name, err)
	}
	slave.Close()
	for _, a := range answers {
		master.WriteString(a + "\n")
	}
	err = cmd.Wait()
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

// lsRemote returns the git ls-remote output of one ref of the fixture's
// origin, empty when the ref is not there.
func (f *fixture) lsRemote(t *testing.T, ref string) string {
	t.Helper()
	cmd := exec.Command("git", "ls-remote", "origin", ref)
	cmd.Dir = f.root
	cmd.Env = f.env()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git ls-remote %s: %v", ref, err)
	}
	return strings.TrimSpace(string(out))
}

// lockedBuffer is a bytes.Buffer a test can read while the child process writes
// to it from another goroutine.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// liveRun is a run-task.sh fed through a stdin pipe, with stdout and stderr
// readable while it runs, so a test can answer a question that only appears
// after the run (the commit-message prompt after the main check).
type liveRun struct {
	t      *testing.T
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *lockedBuffer
	stderr *lockedBuffer
	done   chan error
}

// startTask starts run-task.sh with a pipe on stdin. Setsid keeps the process
// without a controlling terminal, so ask falls back to the pipe.
func (f *fixture) startTask(t *testing.T, req runRequest, extra ...string) *liveRun {
	t.Helper()
	args := append([]string{strconv.Itoa(req.task), req.slug, f.spec}, req.args...)
	cmd := exec.Command(bashPath(t), append([]string{filepath.Join(f.script, "run-task.sh")}, args...)...)
	cmd.Dir = f.root
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	run := &liveRun{
		t:      t,
		cmd:    cmd,
		stdin:  stdin,
		stdout: &lockedBuffer{},
		stderr: &lockedBuffer{},
		done:   make(chan error, 1),
	}
	cmd.Stdout = run.stdout
	cmd.Stderr = run.stderr
	cmd.Env = f.env(extra...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start run-task.sh: %v", err)
	}
	go func() { run.done <- cmd.Wait() }()
	return run
}

// write feeds one answer line to the script.
func (r *liveRun) write(s string) {
	r.t.Helper()
	if _, err := io.WriteString(r.stdin, s); err != nil {
		r.t.Fatalf("write %q to run-task.sh: %v", s, err)
	}
}

// waitStderr waits until stderr contains want, up to the deadline, and returns
// the stderr read so far.
func (r *liveRun) waitStderr(want string, deadline time.Duration) string {
	r.t.Helper()
	end := time.Now().Add(deadline)
	for {
		got := r.stderr.String()
		if strings.Contains(got, want) {
			return got
		}
		if time.Now().After(end) {
			r.t.Fatalf("stderr never contained %q within %s:\n%s", want, deadline, got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// finish closes stdin, waits for the script and returns stdout, stderr and the
// exit code.
func (r *liveRun) finish() (string, string, int) {
	r.t.Helper()
	_ = r.stdin.Close()
	err := <-r.done
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			r.t.Fatalf("run-task.sh: %v", err)
		}
		code = exit.ExitCode()
	}
	return r.stdout.String(), r.stderr.String(), code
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
	t.Parallel()
	t.Run("both sessions on max turns fail the run gate", func(t *testing.T) {
		f := newFixture(t)
		// y answers the closing question: the failed gate does not refuse it.
		_, stderr, code := f.runTask(t, runRequest{task: 71, slug: "gate-run"}, "y\n",
			"FAKE_TORNO_EXITS=2 2")
		if code != 1 {
			t.Fatalf("exit = %d, want 1 (nothing to commit); stderr:\n%s", code, stderr)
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

// TestRunTaskGateSandboxed checks that the gate of run-task.sh runs make check
// inside the sandbox: the TORNO_BIN it already uses is called as
// "<bin> sandbox -- make check", with the worktree as the working directory,
// and a non-zero exit from that command is a failed check, not a crash.
func TestRunTaskGateSandboxed(t *testing.T) {
	t.Parallel()

	t.Run("the gate runs make check in the sandbox", func(t *testing.T) {
		f := newFixture(t)
		sandboxLog := filepath.Join(f.base, "sandbox-args.txt")
		_, stderr, code := f.runTask(t, runRequest{task: 74, slug: "gate-sandbox"}, "",
			"FAKE_TORNO_SANDBOX_LOG="+sandboxLog)
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		want := filepath.Join(f.base, "torno-t74") + " sandbox -- env GOCACHE=/tmp/torno-gate-go-build make check"
		if lines := readLines(t, sandboxLog); len(lines) != 1 || lines[0] != want {
			t.Errorf("sandbox log = %q, want exactly [%q]", lines, want)
		}
		if n := f.invocations(t); n != 1 {
			t.Errorf("torno ran %d times, want 1 (the sandbox call is not a run)", n)
		}
	})

	t.Run("a failing sandbox makes the check fail", func(t *testing.T) {
		f := newFixture(t)
		sandboxLog := filepath.Join(f.base, "sandbox-args.txt")
		stdout, stderr, code := f.runTask(t, runRequest{task: 75, slug: "gate-sandbox-fail"}, "",
			"FAKE_TORNO_SANDBOX_LOG="+sandboxLog, "FAKE_TORNO_SANDBOX_EXIT=1")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if want := "run-task: make check FAILED"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
		if want := "make check: FAIL"; !strings.Contains(stdout, want) {
			t.Errorf("the report does not contain %q:\n%s", want, stdout)
		}
		if lines := readLines(t, sandboxLog); len(lines) != 1 {
			t.Errorf("sandbox log = %q, want one sandboxed make check", lines)
		}
	})
}

func TestRunTaskEscalate(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

	// A path under eval/tasks/ is a scenario copying real code, so scratch*,
	// debug* and probe* are legitimate names there, unlike everywhere else
	// (T248). git status prints a path without its leading "./", so the run that
	// wrote "./scratch.go" reaches the check as "scratch.go" and stays stray.
	for _, tt := range []struct {
		name  string
		touch string
		stray bool
	}{
		{"a plain file is no stray name", "tmpl.go", false},
		{"a debug file is a stray name", "debug.go", true},
		{"a bare scratch name is a stray name", "./scratch.go", true},
		{"a scratch name under eval/tasks is a scenario copy",
			"eval/tasks/dev/x/repo/internal/scratch/scratch.go", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			// The eval/tasks path also triggers the eval smoke check.
			writeFakeSmokeGo(t, f)
			_, stderr, code := f.runTask(t, runRequest{task: 94, slug: "stray"}, "",
				"FAKE_TORNO_TOUCH="+tt.touch)
			shown := strings.TrimPrefix(tt.touch, "./")
			if code != 0 && !tt.stray {
				t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
			}
			isStray := strings.Contains(stderr, "gate untracked: FAIL ("+shown+": stray name)")
			if isStray != tt.stray {
				t.Errorf("stray name = %v, want %v for %s:\n%s", isStray, tt.stray, tt.touch, stderr)
			}
			if strings.HasPrefix(tt.touch, "eval/tasks/") {
				// The same path triggered the eval smoke check, which the fake
				// go answers with a pass: the skipped stray rule is not a
				// failed gate of another check.
				if want := "run-task: gate eval smoke: PASS"; !strings.Contains(stderr, want) {
					t.Errorf("stderr does not contain %q:\n%s", want, stderr)
				}
			}
		})
	}
}

// TestRunTaskEvalSmoke checks the eval smoke check of the gate (T248): a diff
// that touches the eval harness builds the worktree's torno and torno-eval and
// runs one scenario end to end against a stub torno that plays the model, while
// a diff elsewhere builds nothing, and a harness that fails — a row that is not
// a pass, or one that exits non-zero because it cannot parse the stream — fails
// the gate with the eval smoke reason.
func TestRunTaskEvalSmoke(t *testing.T) {
	t.Parallel()

	t.Run("a diff touching internal/eval runs the smoke check", func(t *testing.T) {
		f := newFixture(t)
		writeFakeSmokeGo(t, f)
		log := filepath.Join(f.base, "go-args.txt")
		_, stderr, code := f.runTask(t, runRequest{task: 79, slug: "eval-smoke"}, "",
			"FAKE_TORNO_TOUCH=internal/eval/eval.go", "FAKE_GO_LOG="+log)
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		for _, want := range []string{
			"run-task: gate eval smoke: PASS",
			"run-task: gate: PASS",
		} {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr does not contain %q:\n%s", want, stderr)
			}
		}
		got := readLines(t, log)
		if len(got) != 2 {
			t.Fatalf("go ran %d times, want 2 (torno and torno-eval):\n%v", len(got), got)
		}
		for i, pkg := range []string{"./cmd/torno", "./cmd/torno-eval"} {
			if !strings.HasSuffix(got[i], pkg) {
				t.Errorf("go build %d = %q, want it to build %s", i+1, got[i], pkg)
			}
		}
	})

	t.Run("a diff elsewhere skips the smoke check", func(t *testing.T) {
		f := newFixture(t)
		writeFakeSmokeGo(t, f)
		log := filepath.Join(f.base, "go-args.txt")
		_, stderr, code := f.runTask(t, runRequest{task: 80, slug: "no-eval-smoke"}, "",
			"FAKE_TORNO_TOUCH=internal/agent/agent.go", "FAKE_GO_LOG="+log)
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		want := "run-task: gate eval smoke: SKIP (the diff does not touch the eval harness)"
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
		if lines := readLines(t, log); len(lines) != 0 {
			t.Errorf("a diff that does not touch the eval harness still built %v", lines)
		}
	})

	t.Run("a scenario that is not a pass fails the gate", func(t *testing.T) {
		f := newFixture(t)
		writeFakeSmokeGo(t, f)
		log := filepath.Join(f.base, "go-args.txt")
		_, stderr, code := f.runTask(t, runRequest{task: 81, slug: "eval-smoke-fail"}, "",
			"FAKE_TORNO_TOUCH=cmd/torno-eval/main.go", "FAKE_GO_LOG="+log,
			`FAKE_GO_ROW={"scenario":"one","model":"smoke","pass":false,`+
				`"fail_reason":"torno_error","error":"parse stream line 3"}`)
		if code != 0 {
			t.Fatalf("exit = %d, want 0 (the default answer leaves the worktree); stderr:\n%s", code, stderr)
		}
		for _, want := range []string{
			"run-task: gate eval smoke: FAIL (the scenario is not a pass",
			"gate FAIL: eval smoke (the scenario is not a pass",
			"gate FAILED: eval smoke",
		} {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr does not contain %q:\n%s", want, stderr)
			}
		}
	})

	// T231: torno-eval could not read the stream and every run died on "parse
	// stream line N". The harness writes no row then, so the smoke step must
	// fail on its exit code and not only on a row that is not a pass.
	t.Run("a torno-eval that cannot parse the stream fails the gate", func(t *testing.T) {
		f := newFixture(t)
		writeFakeSmokeGo(t, f)
		_, stderr, code := f.runTask(t, runRequest{task: 82, slug: "eval-smoke-parse"}, "",
			"FAKE_TORNO_TOUCH=internal/eval/eval.go", "FAKE_GO_EXIT=1",
			`FAKE_GO_STDERR=torno-eval: /cache/torno-eval: parse stream line 3: invalid character`)
		if code != 0 {
			t.Fatalf("exit = %d, want 0 (the default answer leaves the worktree); stderr:\n%s", code, stderr)
		}
		for _, want := range []string{
			"run-task: gate eval smoke: FAIL (torno-eval exited non-zero",
			"gate FAIL: eval smoke (torno-eval exited non-zero",
			"gate FAILED: eval smoke",
		} {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr does not contain %q:\n%s", want, stderr)
			}
		}
	})
}

// smokeModelStub returns the fake torno the eval smoke check of run-task.sh
// writes: the stub that plays the model. The check makes it in a mktemp directory,
// which is the private /tmp of the sandbox in real life and the TMPDIR of the
// fixture under the fake sandbox, where it stays for the test to find.
func smokeModelStub(t *testing.T, f *fixture) string {
	t.Helper()
	stubs, _ := filepath.Glob(filepath.Join(f.base, "tmp", "*", "bin", "model"))
	if len(stubs) != 1 {
		t.Fatalf("model stubs of the eval smoke check = %q, want exactly one", stubs)
	}
	return stubs[0]
}

// modelStream runs the fake model and returns the stream-json lines it prints.
func modelStream(t *testing.T, stub string) []string {
	t.Helper()
	out, err := exec.Command(bashPath(t), stub, "-p", "smoke", "--output-format", "stream-json").Output()
	if err != nil {
		t.Fatalf("running the fake model: %v", err)
	}
	var lines []string
	for _, line := range strings.Split(string(out), "\n") {
		if s := strings.TrimSpace(line); s != "" {
			lines = append(lines, s)
		}
	}
	return lines
}

// brokenModelStub copies the fake model with the closing brace of its
// tool_result line cut off: a stream line the harness cannot parse, which is
// what T231 saw.
func brokenModelStub(t *testing.T, stub string) string {
	t.Helper()
	data, err := os.ReadFile(stub)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, `"type":"tool_result"`) {
			line = strings.TrimSuffix(line, "}")
		}
		b.WriteString(line + "\n")
	}
	path := filepath.Join(t.TempDir(), "model")
	writeFile(t, path, b.String(), 0o755)
	return path
}

// smokeScenario writes a scenario the real harness can run: a repo, a prompt
// and a verify.sh that always succeeds.
func smokeScenario(t *testing.T, root string) eval.Scenario {
	t.Helper()
	dir := filepath.Join(root, "one")
	writeFile(t, filepath.Join(dir, "repo", "README.md"), "fixture\n", 0o644)
	writeFile(t, filepath.Join(dir, "prompt.md"), "Do nothing.\n", 0o644)
	writeFile(t, filepath.Join(dir, "verify.sh"), "#!/usr/bin/env bash\nset -euo pipefail\nexit 0\n", 0o644)
	sc, err := eval.Load(root, "one")
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

// TestEvalSmokeStream checks the stream the fake model of the eval smoke check
// prints (T248): the harness is what reads it, so the test runs the real one.
// The fake's tool_result line carries its "result" as a JSON object — the line
// that failed every run before T241 (T231) — and the run passes; the same
// stream with a line the harness cannot parse fails with "parse stream line",
// which is the failure the smoke step turns into a gate FAIL.
func TestEvalSmokeStream(t *testing.T) {
	t.Parallel()
	requireTools(t)

	f := newFixture(t)
	writeFakeSmokeGo(t, f)
	_, stderr, code := f.runTask(t, runRequest{task: 83, slug: "eval-smoke-stream"}, "",
		"FAKE_TORNO_TOUCH=internal/eval/eval.go")
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	stub := smokeModelStub(t, f)

	var results []string
	for _, line := range modelStream(t, stub) {
		var ev struct {
			Type   string          `json:"type"`
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("the fake model printed a line that is not JSON: %v\n%s", err, line)
		}
		if ev.Type == "tool_result" {
			results = append(results, string(ev.Result))
		}
	}
	if len(results) != 1 || !strings.HasPrefix(results[0], "{") {
		t.Errorf("the tool_result results = %q, want one JSON object (T231)", results)
	}

	sc := smokeScenario(t, t.TempDir())
	if rs := eval.Run(context.Background(), sc, eval.Options{Torno: stub, Models: []string{"smoke"}}); len(rs) != 1 || !rs[0].Pass {
		t.Fatalf("the real harness on the fake stream = %+v, want one pass", rs)
	}

	rs := eval.Run(context.Background(), sc, eval.Options{Torno: brokenModelStub(t, stub), Models: []string{"smoke"}})
	if len(rs) != 1 || rs[0].Pass {
		t.Fatalf("the real harness on a stream with a broken line = %+v, want a failure", rs)
	}
	if want := "parse stream line"; !strings.Contains(rs[0].Error, want) {
		t.Errorf("Error = %q, want it to mention %q", rs[0].Error, want)
	}
}

// TestRunTaskUsageExit64 checks a bad command line: one "run-task: <problem>"
// line and the -h hint to stderr, exit 64 (EX_USAGE, as in torno), never the
// whole usage. -v/--verbose are no longer accepted.
func TestRunTaskUsageExit64(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	bad := []struct {
		name string
		args []string
		want string
	}{
		{"no arguments", nil, "missing arguments: need N SLUG SPEC_FILE"},
		{"two arguments", []string{"12", "slug"}, "missing arguments: need N SLUG SPEC_FILE"},
		{"task id without digits", []string{"x", "slug", "spec.md"}, "N must be a task id: x"},
		{"task id with a letter inside", []string{"9x9", "slug", "spec.md"}, "N must be a task id: 9x9"},
		{"slug", []string{"12", "Bad Slug", "spec.md"}, "invalid SLUG: Bad Slug (lowercase letters, digits and -)"},
		{"model value", []string{"12", "slug", "spec.md", "--model"}, "--model needs a value"},
		{"max turns value", []string{"12", "slug", "spec.md", "--max-turns"}, "--max-turns needs a value"},
		{"max turns number", []string{"12", "slug", "spec.md", "--max-turns", "x"}, "--max-turns must be a positive integer: x"},
		{"max turns zero", []string{"12", "slug", "spec.md", "--max-turns", "0"}, "--max-turns must be a positive integer: 0"},
		{"escalate value", []string{"12", "slug", "spec.md", "--escalate-model"}, "--escalate-model needs a value"},
		{"unknown option", []string{"12", "slug", "spec.md", "--nope"}, "unknown option: --nope"},
		{"-v is no longer accepted", []string{"12", "slug", "spec.md", "-v"}, "unknown option: -v"},
		{"--verbose is no longer accepted", []string{"12", "slug", "spec.md", "--verbose"}, "unknown option: --verbose"},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, code := f.run(t, "run-task.sh", tt.args, "")
			if code != 64 {
				t.Fatalf("exit = %d, want 64; stderr:\n%s", code, stderr)
			}
			if want := "run-task: " + tt.want; !strings.Contains(stderr, want) {
				t.Errorf("stderr does not contain %q:\n%s", want, stderr)
			}
			if want := "run 'scripts/run-task.sh -h' for usage"; !strings.Contains(stderr, want) {
				t.Errorf("stderr does not contain %q:\n%s", want, stderr)
			}
			if strings.Contains(stderr, "usage: scripts/run-task.sh N") {
				t.Errorf("a bad command line printed the whole usage:\n%s", stderr)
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
			for _, want := range []string{"--escalate-model M", "TORNO_BIN",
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

// TestRunTaskAlphanumericID checks the task id grammar of run-task.sh,
// ^[0-9]+[a-z]?$: an id with a trailing lowercase letter (94b) is accepted and
// runs, and a letter anywhere else (9x9) is a usage error (T127).
func TestRunTaskAlphanumericID(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	// An empty answer to the closing question leaves the worktree in place: the
	// run itself is what this test checks.
	_, stderr, code := f.run(t, "run-task.sh", []string{"94b", "alpha-id", f.spec}, "\n")
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	for _, want := range []string{
		"run-task: run 1: deepseek/deepseek-v4.1-flash",
		"left " + filepath.Join(f.base, "torno-t94b") + " on t94b-alpha-id",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
	}
	if branch := f.git(t, f.root, "branch", "--list", "t94b-alpha-id"); branch == "" {
		t.Errorf("run-task.sh did not create the branch t94b-alpha-id")
	}
	if _, err := os.Stat(filepath.Join(f.cache, "run-task", "t94b.txt")); err != nil {
		t.Errorf("no report for the alphanumeric task id: %v", err)
	}
}

// evalDocGoStub is the go of the eval command test: it logs its arguments and
// writes an executable at the path after -o, so the command builds a real file.
const evalDocGoStub = `#!/usr/bin/env bash
set -euo pipefail

printf '%s\n' "$*" >>"$GO_LOG"
out=
while [ "$#" -gt 0 ]; do
	if [ "$1" = -o ] && [ "$#" -ge 2 ]; then out=$2; fi
	shift
done
[ -n "$out" ] || exit 1
printf '#!/bin/sh\nexit 0\n' >"$out"
chmod +x "$out"
`

// evalDocTornoEvalStub is the torno-eval of the eval command test: it logs how
// it was called and whether the --torno binary exists and is executable.
const evalDocTornoEvalStub = `#!/usr/bin/env bash
set -euo pipefail

printf '%s\n' "$*" >>"$EVAL_LOG"
torno=
while [ "$#" -gt 0 ]; do
	if [ "$1" = --torno ] && [ "$#" -ge 2 ]; then torno=$2; fi
	shift
done
if [ -n "$torno" ] && [ -x "$torno" ]; then
	printf 'executable %s\n' "$torno" >>"$EVAL_LOG"
fi
`

// TestEvalDocBuildsTheTreeBinary runs the "Running them" command of docs/eval.md
// with stubs for go and torno-eval: the documented command must build torno
// from the tree into a temporary directory and hand that same path to
// torno-eval as --torno, never the installed binary (D-037, T127).
func TestEvalDocBuildsTheTreeBinary(t *testing.T) {
	t.Parallel()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	block := docCodeBlock(t, filepath.Join(root, "docs", "eval.md"), "## Running them")

	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	goLog := filepath.Join(dir, "go-args.txt")
	evalLog := filepath.Join(dir, "eval-args.txt")
	writeFile(t, filepath.Join(bin, "go"), evalDocGoStub, 0o755)
	writeFile(t, filepath.Join(bin, "torno-eval"), evalDocTornoEvalStub, 0o755)

	cmd := exec.Command(bashPath(t), "-c", block)
	cmd.Dir = work
	cmd.Env = []string{
		"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"GO_LOG=" + goLog,
		"EVAL_LOG=" + evalLog,
		"NO_COLOR=1",
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the documented eval command failed: %v\n%s%s", err, stdout.String(), stderr.String())
	}

	goArgs := readLines(t, goLog)
	if len(goArgs) != 1 {
		t.Fatalf("go ran %d times, want 1: %q", len(goArgs), goArgs)
	}
	fields := strings.Fields(goArgs[0])
	built := ""
	for i, f := range fields {
		if f == "-o" && i+1 < len(fields) {
			built = fields[i+1]
		}
	}
	if built == "" {
		t.Fatalf("the documented command did not build with -o: %q", goArgs[0])
	}
	if !slices.Contains(fields, "./cmd/torno") {
		t.Errorf("the documented command did not build ./cmd/torno: %q", goArgs[0])
	}
	if strings.HasPrefix(built, root+string(os.PathSeparator)) {
		t.Errorf("the documented command built into the repository: %q", built)
	}
	evalArgs := readLines(t, evalLog)
	if want := "--torno " + built; len(evalArgs) == 0 || !strings.HasPrefix(evalArgs[0], want) {
		t.Fatalf("torno-eval was not called with %q: %q", want, evalArgs)
	}
	if !slices.Contains(evalArgs, "executable "+built) {
		t.Errorf("torno-eval did not get an executable --torno binary %q: %q", built, evalArgs)
	}
}

// evalStatusLog is the stderr log of a torno-eval run in progress: the banner,
// four finished runs (one of them cancelled), a heartbeat and a forwarded -v
// line, which the summary must ignore.
const evalStatusLog = `torno-eval: 3 scenarios x 2 models = 6 runs, 2 in flight, torno v0.1.0 (b7febb8), results to /tmp/run1.jsonl
[1/6] context-length coder: PASS 5 turns $0.1000 10s
[2/6] context-length qwen/qwen3-coder-next: PASS 4 turns $0.0020 9s
[3/6] dedupe-slice coder: still running (30s)
[3/6 dedupe-slice coder] 12:00:00 ▸ tool bash
[3/6] dedupe-slice coder: FAIL 5 turns $0.0220 21s - hidden test X failed
[4/6] dedupe-slice qwen/qwen3-coder-next: cancelled 2 turns $0.0030 4s
`

// TestEvalStatusSummary checks the summary eval-status.sh prints from the
// stderr log of an eval in progress: the done/left line, the pass and fail
// counts and the cost per model, sorted by model name, the total row, and that
// -f stops as soon as the log carries the final total cost line (T154).
func TestEvalStatusSummary(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	log := filepath.Join(f.base, "eval.log")
	writeFile(t, log, evalStatusLog, 0o644)

	stdout, stderr, code := f.run(t, "eval-status.sh", []string{log}, "")
	if code != 0 || stderr != "" {
		t.Fatalf("eval-status.sh: exit = %d, stderr = %q, want 0 and no output", code, stderr)
	}

	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) < 4 {
		t.Fatalf("eval-status.sh printed %d lines, want at least 4:\n%s", len(lines), stdout)
	}
	if want := "done 4/6 runs (2 left)"; lines[0] != want {
		t.Errorf("first line = %q, want %q", lines[0], want)
	}
	if got := strings.Fields(lines[1]); !slices.Equal(got, []string{"model", "pass", "fail", "cost"}) {
		t.Errorf("header = %v, want [model pass fail cost]", got)
	}

	var order []string
	rows := make(map[string][]string)
	for _, line := range lines[2:] {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		order = append(order, fields[0])
		rows[fields[0]] = fields
	}
	for _, want := range []struct{ model, pass, fail, cost string }{
		{"coder", "1", "1", "$0.122"},
		{"qwen/qwen3-coder-next", "1", "0", "$0.005"},
	} {
		got := rows[want.model]
		if len(got) != 4 || got[1] != want.pass || got[2] != want.fail || got[3] != want.cost {
			t.Errorf("row for %s = %v, want [%s %s %s %s]",
				want.model, got, want.model, want.pass, want.fail, want.cost)
		}
	}
	if len(order) == 0 || order[len(order)-1] != "TOTAL" {
		t.Fatalf("rows = %v, want the models and a final TOTAL row", order)
	}
	if models := order[:len(order)-1]; !slices.IsSorted(models) {
		t.Errorf("models = %v, want them sorted by name", models)
	}
	if total := rows["TOTAL"]; len(total) != 4 || total[1] != "2" || total[2] != "1" || total[3] != "$0.127" {
		t.Errorf("TOTAL row = %v, want [TOTAL 2 1 $0.127]", total)
	}

	t.Run("follow stops when the run is done", func(t *testing.T) {
		done := filepath.Join(f.base, "done.log")
		writeFile(t, done, evalStatusLog+"total cost: $0.127 (4 runs, 2 passed)\n", 0o644)
		stdout, stderr, code := f.run(t, "eval-status.sh", []string{"-f", done}, "")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if !strings.Contains(stdout, "done 4/6 runs (2 left)") {
			t.Errorf("-f did not print the summary:\n%s", stdout)
		}
	})
}

// TestEvalStatusErrors checks the command line of eval-status.sh: a missing log
// exits 1, a bad command line prints one "eval-status: <problem>" line, the
// usage hint and exits 64, and -h prints the usage to stdout (T154).
func TestEvalStatusErrors(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	missing := filepath.Join(f.base, "nope.log")
	stdout, stderr, code := f.run(t, "eval-status.sh", []string{missing}, "")
	if code != 1 {
		t.Fatalf("a missing log: exit = %d, want 1; stderr:\n%s", code, stderr)
	}
	if want := "eval-status: no such log: " + missing; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not contain %q:\n%s", want, stderr)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want it empty for a missing log", stdout)
	}

	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"no argument", nil, "missing LOG"},
		{"two logs", []string{"a.log", "b.log"}, "unexpected argument: b.log"},
		{"unknown option", []string{"-x", "a.log"}, "unknown option: -x"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, code := f.run(t, "eval-status.sh", tt.args, "")
			if code != 64 {
				t.Fatalf("exit = %d, want 64; stderr:\n%s", code, stderr)
			}
			if want := "eval-status: " + tt.want; !strings.Contains(stderr, want) {
				t.Errorf("stderr does not contain %q:\n%s", want, stderr)
			}
			if want := "run 'scripts/eval-status.sh -h' for usage"; !strings.Contains(stderr, want) {
				t.Errorf("stderr does not contain %q:\n%s", want, stderr)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want it empty on a bad command line", stdout)
			}
		})
	}

	t.Run("help", func(t *testing.T) {
		for _, args := range [][]string{{"-h"}, {"--help"}, {"-f", "x.log", "--help"}} {
			stdout, stderr, code := f.run(t, "eval-status.sh", args, "")
			if code != 0 {
				t.Fatalf("%q: exit = %d, want 0; stderr:\n%s", args, code, stderr)
			}
			if !strings.Contains(stdout, "usage: scripts/eval-status.sh") {
				t.Errorf("%q: help did not go to stdout:\n%s", args, stdout)
			}
			if stderr != "" {
				t.Errorf("%q: help wrote to stderr: %q", args, stderr)
			}
		}
	})
}

func TestRunTaskVerboseDefault(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	stdout, stderr, code := f.runTask(t, runRequest{task: 78, slug: "verbose"}, "")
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
}

// TestRunTaskEditProfile checks that a run gets the edit permission profile: the
// sandbox is the barrier, so no --allow rule is passed (D-030).
func TestRunTaskEditProfile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, stderr, code := f.runTask(t, runRequest{task: 91, slug: "edit-profile"}, "")
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if n := f.invocations(t); n != 1 {
		t.Fatalf("torno ran %d times, want 1", n)
	}
	log := f.argLog(t)
	if !strings.Contains(log, "--permission-mode edit") {
		t.Errorf("torno did not receive --permission-mode edit:\n%s", log)
	}
	if strings.Contains(log, "--allow") {
		t.Errorf("torno received an --allow rule:\n%s", log)
	}
}

// TestRunTaskNoAllowRules checks every run of an escalated task, not only the
// first: none of them carries an --allow rule, so no rule can widen what bash
// runs inside the sandbox.
func TestRunTaskNoAllowRules(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, stderr, code := f.runTask(t,
		runRequest{task: 96, slug: "no-allow", args: []string{"--escalate-model", "escalate/model"}},
		"y\n", "FAKE_TORNO_EXITS=2 2 0")
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	log := f.argLog(t)
	if n := f.invocations(t); n != 3 {
		t.Fatalf("torno ran %d times, want 3:\n%s", n, log)
	}
	if n := strings.Count(log, "--permission-mode edit"); n != 3 {
		t.Errorf("--permission-mode edit appears %d times, want 3 (once per run):\n%s", n, log)
	}
	if strings.Contains(log, "--allow") {
		t.Errorf("a run got an --allow rule:\n%s", log)
	}
}

func TestRunTaskQuiet(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	stdout, stderr, code := f.runTask(t, runRequest{task: 89, slug: "quiet", args: []string{"--quiet"}}, "")
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if n := f.invocations(t); n != 1 {
		t.Fatalf("torno ran %d times, want 1", n)
	}
	if strings.Contains(f.argLog(t), " -v") {
		t.Errorf("--quiet still passed -v to torno:\n%s", f.argLog(t))
	}
	out := stdout + stderr
	if !strings.Contains(out, "torno-tail ") {
		t.Errorf("quiet mode did not print the torno-tail hint:\n%s", out)
	}
}

// preamble is the text every prompt starts with.
const preamble = "This is a real task in a real repository, not a benchmark: there is no hidden solution, commit or grader to find. `paths:` lists the only files you may change. `tests:` lists tests you must write and make pass. You cannot use git that writes or files outside this directory, and the network only reaches the hosts the user config allows; do not try. Verify with `go test` and `make check`. Change files with the edit and write tools, not with bash (no cat >, printf >, sed -i, python3, cp). A bash call that is denied will not run however you rewrite it. Do not create scratch tests or probe files, and do not use cd: every bash call starts in this directory. Read files with the read tool and use offset and limit on files longer than 200 lines; never read a whole large file. When done, make sure `make check` passes and summarize in short dry bullets: what changed, what was verified, what is left. When `make check` passes and the spec items are covered, write the summary and stop: do not re-read files or re-run checks that already passed. No first person, no markdown emphasis. End the summary with one line `commit: <conventional commit message> (TN)`, replacing TN with the task id. If the task is ambiguous or you cannot complete it, end with one line `blocked: <what is missing>` instead of the commit line."

// stopAfterCheck is the sentence that keeps the model from burning its turns
// re-verifying work that is already done (D-046).
const stopAfterCheck = "When `make check` passes and the spec items are covered, write the summary and stop: do not re-read files or re-run checks that already passed."

// TestRunTaskPromptPreamble checks that every run gets the preamble before the
// spec text: run 1 with the spec alone, run 2 with the fresh-session text.
func TestRunTaskPromptPreamble(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		run   int
		exits string
	}{
		{"run 1", 1, ""},
		{"run 2", 2, "FAKE_TORNO_EXITS=2 0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			prompts := filepath.Join(f.base, "prompts")
			extra := []string{"FAKE_TORNO_PROMPTS=" + prompts}
			if tt.exits != "" {
				extra = append(extra, tt.exits)
			}
			_, stderr, code := f.runTask(t, runRequest{task: 95, slug: "preamble"}, "", extra...)
			if code != 0 {
				t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
			}
			data, err := os.ReadFile(filepath.Join(prompts, strconv.Itoa(tt.run)))
			if err != nil {
				t.Fatalf("no prompt recorded for run %d (torno ran %d times): %v\n%s",
					tt.run, f.invocations(t), err, stderr)
			}
			prompt := string(data)
			if !strings.HasPrefix(prompt, preamble) {
				t.Errorf("the prompt of run %d does not start with the preamble:\n%s", tt.run, prompt)
			}
			for _, want := range []string{"Do the task.", "paths: *"} {
				if !strings.Contains(prompt, want) {
					t.Errorf("the prompt of run %d does not contain %q:\n%s", tt.run, want, prompt)
				}
			}
			if !strings.Contains(prompt, stopAfterCheck) {
				t.Errorf("the prompt of run %d does not tell the model to stop once `make check` passes:\n%s",
					tt.run, prompt)
			}
		})
	}
}

// TestRunTaskReadPaths checks the optional "read_paths:" header line: every word
// becomes one --add-dir on every run (run 1 here, and the fresh run 2 one, since
// exit 2 starts it), ~ is expanded with $HOME, and the prompt of every run names
// the directories as read-only between the preamble and the run's own text.
func TestRunTaskReadPaths(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	refs := filepath.Join(f.home, "refs")
	abs := filepath.Join(f.base, "reference")
	for _, dir := range []string{refs, abs} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, f.spec, "paths: *\nread_paths: ~/refs, "+abs+"\nDo the task.\n", 0o644)
	prompts := filepath.Join(f.base, "prompts")
	_, stderr, code := f.runTask(t, runRequest{task: 101, slug: "read-paths"}, "",
		"FAKE_TORNO_PROMPTS="+prompts, "FAKE_TORNO_EXITS=2 0")
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if n := f.invocations(t); n != 2 {
		t.Fatalf("torno ran %d times, want 2:\n%s", n, f.argLog(t))
	}
	want := "--add-dir " + refs + " --add-dir " + abs
	if n := strings.Count(f.argLog(t), want); n != 2 {
		t.Errorf("the --add-dir flags appear %d times in the args of the two runs, want 2:\n%s",
			n, f.argLog(t))
	}

	paragraph := "Read-only directories outside this directory, listed in read_paths: " +
		refs + ", " + abs + ". You may read them with read, glob, grep and read-only bash commands; " +
		"you cannot edit or run anything in them. This is the exception to the rule about files outside this directory."
	for _, run := range []string{"1", "2"} {
		data, err := os.ReadFile(filepath.Join(prompts, run))
		if err != nil {
			t.Fatalf("no prompt recorded for run %s (torno ran %d times): %v\n%s",
				run, f.invocations(t), err, stderr)
		}
		prompt := string(data)
		if !strings.HasPrefix(prompt, preamble+"\n\n"+paragraph+"\n\n") {
			t.Errorf("the prompt of run %s does not put the read-only paragraph between the preamble and the task:\n%s",
				run, prompt)
		}
		if !strings.Contains(prompt, "Do the task.") {
			t.Errorf("the prompt of run %s lost the task text:\n%s", run, prompt)
		}
	}
}

// TestRunTaskReadPathsErrors checks the read_paths words that cannot be used: a
// directory that does not exist, a relative path and ~user. Each exits 1 after
// the spec is read and before the worktree is created, so neither the worktree
// nor the branch is left behind and no torno run happens.
func TestRunTaskReadPathsErrors(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	missing := filepath.Join(base, "nope")
	tests := []struct {
		name  string
		words string
		want  string
	}{
		{"a missing directory", missing, "run-task: read_paths: no such directory: " + missing},
		{"a relative path", "refs", "run-task: read_paths: not an absolute path or ~/...: refs"},
		{"another user's home", "~user", "run-task: read_paths: not an absolute path or ~/...: ~user"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			writeFile(t, f.spec, "paths: *\nread_paths: "+tt.words+"\nDo the task.\n", 0o644)
			_, stderr, code := f.runTask(t, runRequest{task: 102, slug: "read-paths-bad"}, "")
			if code != 1 {
				t.Fatalf("exit = %d, want 1; stderr:\n%s", code, stderr)
			}
			if !strings.Contains(stderr, tt.want) {
				t.Errorf("stderr does not contain %q:\n%s", tt.want, stderr)
			}
			if strings.Contains(stderr, "run 'scripts/run-task.sh -h'") {
				t.Errorf("a bad read_paths word printed the usage hint:\n%s", stderr)
			}
			if n := f.invocations(t); n != 0 {
				t.Errorf("torno ran %d times on a bad read_paths word:\n%s", n, f.argLog(t))
			}
			if _, err := os.Stat(filepath.Join(f.base, "torno-t102")); !os.IsNotExist(err) {
				t.Errorf("a worktree was left behind: %v", err)
			}
			f.gitFail(t, f.root, "rev-parse", "--verify", "refs/heads/t102")
		})
	}
}

// TestRunTaskNoReadPaths checks the other side: a spec without "read_paths:"
// passes no --add-dir and the prompt is byte-identical to the preamble plus the
// spec text.
func TestRunTaskNoReadPaths(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	prompts := filepath.Join(f.base, "prompts")
	_, stderr, code := f.runTask(t, runRequest{task: 103, slug: "no-read-paths"}, "",
		"FAKE_TORNO_PROMPTS="+prompts)
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if log := f.argLog(t); strings.Contains(log, "--add-dir") {
		t.Errorf("a spec without read_paths still passed --add-dir:\n%s", log)
	}
	data, err := os.ReadFile(filepath.Join(prompts, "1"))
	if err != nil {
		t.Fatalf("no prompt recorded for run 1: %v\n%s", err, stderr)
	}
	prompt := string(data)
	if strings.Contains(prompt, "Read-only directories") {
		t.Errorf("a spec without read_paths still got the read-only paragraph:\n%s", prompt)
	}
	if !strings.HasPrefix(prompt, preamble+"\n\npaths: *\nDo the task.") {
		t.Errorf("the prompt is not the preamble followed by the spec text:\n%s", prompt)
	}
}

// TestRunTaskReadPathsKeepHeaders checks that "read_paths:" between "paths:" and
// "tests:" leaves the header parser reading both gates: the paths gate checks the
// changed file and the tests gate names the tests of the line after it.
func TestRunTaskReadPathsKeepHeaders(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	abs := filepath.Join(f.base, "reference")
	if err := os.MkdirAll(abs, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.spec,
		"paths: a/**\nread_paths: "+abs+"\ntests: TestOne, TestTwo\nDo the task.\n", 0o644)
	_, stderr, code := f.runTask(t, runRequest{task: 104, slug: "read-paths-headers"}, "",
		"FAKE_TORNO_TOUCH=a/one.txt")
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if want := "run-task: gate paths: PASS"; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not contain %q:\n%s", want, stderr)
	}
	if strings.Contains(stderr, "the spec has no paths: line") {
		t.Errorf("the paths line before read_paths was not read:\n%s", stderr)
	}
	if want := "run-task: gate tests: FAIL (TestOne: missing TestTwo: missing)"; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not contain %q:\n%s", want, stderr)
	}
	if strings.Contains(stderr, "the spec has no tests: line") {
		t.Errorf("the tests line after read_paths was not read:\n%s", stderr)
	}
	if want := "--add-dir " + abs; !strings.Contains(f.argLog(t), want) {
		t.Errorf("the read_paths line between the other headers passed no %q:\n%s", want, f.argLog(t))
	}
}

// follows a run out of turns that left changes behind: preamble first, then the
// instruction to read the uncommitted changes of the previous session instead of
// searching for a hidden solution, then the full spec text (not only a pointer to
// it: the fresh session has no context, so it must not go looking for the task in
// the repository).
func TestRunTaskSecondSessionPrompt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// The spec text ends the prompt: a marker line the test can look for, plus
	// the "paths:" line and the task itself.
	specText := "paths: *\n\n# T96 second session prompt\n\nThe first session ran out of turns; finish this exact task."
	writeFile(t, f.spec, specText+"\n", 0o644)
	prompts := filepath.Join(f.base, "prompts")
	// Run 1 hits max turns and leaves a change (FAKE_TORNO_TOUCH), run 2 finishes:
	// the second prompt is the one checked, and it is the "changes are here"
	// prompt, not the "run 1 only read" one.
	_, stderr, code := f.runTask(t, runRequest{task: 96, slug: "second-session"}, "",
		"FAKE_TORNO_PROMPTS="+prompts, "FAKE_TORNO_EXITS=2 0", "FAKE_TORNO_TOUCH=notes.txt")
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if n := f.invocations(t); n != 2 {
		t.Fatalf("torno ran %d times, want 2:\n%s", n, f.argLog(t))
	}
	data, err := os.ReadFile(filepath.Join(prompts, "2"))
	if err != nil {
		t.Fatalf("no prompt recorded for run 2: %v\n%s", err, stderr)
	}
	prompt := string(data)
	if !strings.HasPrefix(prompt, preamble) {
		t.Errorf("the prompt of run 2 does not start with the preamble:\n%s", prompt)
	}
	for _, want := range []string{
		"no hidden solution",
		"git diff",
		"There is no hidden solution, other branch, stash or reflog entry to find",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt of run 2 does not contain %q:\n%s", want, prompt)
		}
	}
	// The whole spec is repeated, and it ends the prompt: no "read the spec in
	// the repository" pointer is left.
	if !strings.Contains(prompt, "The full task spec is:\n\n"+specText) {
		t.Errorf("the prompt of run 2 does not carry the full spec text:\n%s", prompt)
	}
	if !strings.HasSuffix(strings.TrimRight(prompt, "\n"), specText) {
		t.Errorf("the prompt of run 2 does not end with the spec text:\n%s", prompt)
	}
	if strings.Contains(prompt, "hunting for") || strings.Contains(prompt, "compare them with the spec, then") {
		t.Errorf("the prompt of run 2 still points elsewhere for the spec:\n%s", prompt)
	}
	if strings.Contains(prompt, "without changing any file") {
		t.Errorf("a run 1 that left a change got the no-changes prompt:\n%s", prompt)
	}
}

// TestRunTaskSecondSessionNoChanges checks the handover when run 1 hit max turns
// without changing a single file (it only read): the script says so on one phase
// line and run 2 is told to read the named files and then write code, with the
// max-turns value spelled out, instead of being sent to a `git diff` that is
// empty.
func TestRunTaskSecondSessionNoChanges(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	specText := "paths: *\n\n# T100 second session with no changes\n\nDo the task."
	writeFile(t, f.spec, specText+"\n", 0o644)
	prompts := filepath.Join(f.base, "prompts")
	_, stderr, code := f.runTask(t, runRequest{task: 100, slug: "second-session-none",
		args: []string{"--max-turns", "7"}}, "",
		"FAKE_TORNO_PROMPTS="+prompts, "FAKE_TORNO_EXITS=2 0")
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if n := f.invocations(t); n != 2 {
		t.Fatalf("torno ran %d times, want 2:\n%s", n, f.argLog(t))
	}
	if want := "run-task: max turns reached with no changes, one fresh session told to write first"; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not contain %q:\n%s", want, stderr)
	}
	data, err := os.ReadFile(filepath.Join(prompts, "2"))
	if err != nil {
		t.Fatalf("no prompt recorded for run 2: %v\n%s", err, stderr)
	}
	prompt := string(data)
	if !strings.HasPrefix(prompt, preamble) {
		t.Errorf("the prompt of run 2 does not start with the preamble:\n%s", prompt)
	}
	for _, want := range []string{
		"ran out of turns without changing any file",
		"at most 7 turns",
		"There is no hidden solution, other branch, stash or reflog entry to find",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt of run 2 does not contain %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "git diff") {
		t.Errorf("a run 1 that changed nothing still got a git diff prompt:\n%s", prompt)
	}
	if !strings.Contains(prompt, "The full task spec is:\n\n"+specText) {
		t.Errorf("the prompt of run 2 does not carry the full spec text:\n%s", prompt)
	}
	if !strings.HasSuffix(strings.TrimRight(prompt, "\n"), specText) {
		t.Errorf("the prompt of run 2 does not end with the spec text:\n%s", prompt)
	}
}

// resultEnv is FAKE_TORNO_RESULT for a summary of the given lines. The fake
// prints the value inside a json string as it is, so the lines are joined with
// a literal \n escape: the shell sees one line and the json parser newlines.
func resultEnv(lines ...string) string {
	return "FAKE_TORNO_RESULT=" + strings.Join(lines, `\n`)
}

// TestRunTaskCommitSubject checks the commit message run-task.sh proposes when
// the closing question is answered with y: the last `commit:` line of the
// summary (accepted with Enter), a message typed at the prompt, or the
// `chore: <spec title> (T92)` fallback.
func TestRunTaskCommitSubject(t *testing.T) {
	t.Parallel()
	// The spec has the "# T92 ..." heading the fallback takes the title from.
	spec := "paths: *\n\n# T92 run-task: always propose a commit message\n\nDo the task.\n"
	// subjectOf returns the subject of the commit the closing flow made.
	subjectOf := func(t *testing.T, f *fixture) string {
		t.Helper()
		return f.git(t, filepath.Join(f.base, "torno-t92"), "log", "-1", "--format=%s")
	}

	t.Run("a commit line in the summary is proposed and Enter accepts it", func(t *testing.T) {
		f := newFixture(t)
		writeFile(t, f.spec, spec, 0o644)
		// y closes, Enter at the commit prompt accepts the proposed message.
		_, stderr, code := f.runTask(t, runRequest{task: 92, slug: "subject"}, "y\n\n",
			"FAKE_TORNO_TOUCH=notes.txt",
			resultEnv("make check passes", "commit: feat(scripts): add flag (T92)"))
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if want := "commit message: [feat(scripts): add flag (T92)]"; !strings.Contains(stderr, want) {
			t.Errorf("the prompt does not offer the message of the summary, want %q:\n%s", want, stderr)
		}
		if got, want := subjectOf(t, f), "feat(scripts): add flag (T92)"; got != want {
			t.Errorf("commit subject = %q, want %q", got, want)
		}
	})

	t.Run("a typed message overrides the proposed one", func(t *testing.T) {
		f := newFixture(t)
		writeFile(t, f.spec, spec, 0o644)
		_, stderr, code := f.runTask(t, runRequest{task: 92, slug: "subject"}, "y\nfix(scripts): override it (T92)\n",
			"FAKE_TORNO_TOUCH=notes.txt",
			resultEnv("make check passes", "commit: feat(scripts): add flag (T92)"))
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if got, want := subjectOf(t, f), "fix(scripts): override it (T92)"; got != want {
			t.Errorf("commit subject = %q, want %q", got, want)
		}
		if strings.Contains(subjectOf(t, f), "add flag") {
			t.Errorf("the typed message did not replace the proposed one; stderr:\n%s", stderr)
		}
	})

	t.Run("without a commit line it falls back to the spec title", func(t *testing.T) {
		f := newFixture(t)
		writeFile(t, f.spec, spec, 0o644)
		_, stderr, code := f.runTask(t, runRequest{task: 92, slug: "subject"}, "y\n\n",
			"FAKE_TORNO_TOUCH=notes.txt",
			resultEnv("make check passes"))
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		const want = "chore: run-task: always propose a commit message (T92)"
		if !strings.Contains(stderr, "commit message: ["+want+"]") {
			t.Errorf("the prompt does not offer the fallback %q:\n%s", want, stderr)
		}
		if got := subjectOf(t, f); got != want {
			t.Errorf("commit subject = %q, want %q", got, want)
		}
	})
}

// TestRunTaskBlockedSummary checks the closing protocol of a run that could not
// finish: the model ends with one `blocked:` line instead of the commit line, so
// the script prints it as "run-task: blocked: <text>", never asks to close and
// leaves the worktree without committing.
func TestRunTaskBlockedSummary(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeFile(t, f.spec, "paths: *\n\n# T92 ask for the missing decision\n\nDo the task.\n", 0o644)
	_, stderr, code := f.runTask(t, runRequest{task: 92, slug: "blocked"}, "",
		"FAKE_TORNO_TOUCH=notes.txt",
		resultEnv("cannot continue: the spec names no file", "blocked: paths: does not name the file to change"))
	if code != 1 {
		t.Fatalf("exit = %d, want 1; stderr:\n%s", code, stderr)
	}
	const want = "run-task: blocked: paths: does not name the file to change"
	if !strings.Contains(stderr, want) {
		t.Errorf("stderr does not carry %q:\n%s", want, stderr)
	}
	if !strings.Contains(stderr, "left ") {
		t.Errorf("the blocked run did not leave the worktree:\n%s", stderr)
	}
	if strings.Contains(stderr, "commit message:") {
		t.Errorf("a blocked run proposed a commit message:\n%s", stderr)
	}
	wt := filepath.Join(f.base, "torno-t92")
	if got, want := f.git(t, wt, "rev-parse", "HEAD"), f.git(t, f.root, "rev-parse", "origin/main"); got != want {
		t.Errorf("a blocked run committed: HEAD = %s, want %s", got, want)
	}
	if got := f.git(t, f.root, "log", "--format=%s", "-1"); got != "init" {
		t.Errorf("main moved: last subject = %q, want %q", got, "init")
	}
}

// TestRunTaskBlockedSummaryLastLine checks the blocked detection reads the last
// `blocked:` line, like the `commit:` one: a summary that only mentions the word
// in prose does not stop the run.
func TestRunTaskBlockedSummaryLastLine(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeFile(t, f.spec, "paths: *\n\n# T92 keep working\n\nDo the task.\n", 0o644)
	_, stderr, code := f.runTask(t, runRequest{task: 92, slug: "blocked"}, "y\n\n",
		"FAKE_TORNO_TOUCH=notes.txt",
		resultEnv("I was blocked at first", "commit: fix(scripts): carry on (T92)"))
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if strings.Contains(stderr, "run-task: blocked:") {
		t.Errorf("a summary without a blocked line stopped the run:\n%s", stderr)
	}
	wt := filepath.Join(f.base, "torno-t92")
	if got, want := f.git(t, wt, "log", "-1", "--format=%s"), "fix(scripts): carry on (T92)"; got != want {
		t.Errorf("commit subject = %q, want %q", got, want)
	}
}

func TestRunTaskExhaustedBySubtype(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// Exit 1 on both sessions, but the json says error_max_turns: still exhausted.
	_, stderr, code := f.runTask(t,
		runRequest{task: 90, slug: "subtype", args: []string{"--escalate-model", "x"}},
		"n\n", "FAKE_TORNO_EXITS=1 1", "FAKE_TORNO_SUBTYPE=error_max_turns")
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if n := f.invocations(t); n != 2 {
		t.Fatalf("torno ran %d times, want 2:\n%s", n, f.argLog(t))
	}
	if want := "Both sessions hit max turns. Escalate to x? [y/N]"; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not contain %q:\n%s", want, stderr)
	}
}

func TestRunTaskMaxCost(t *testing.T) {
	t.Parallel()
	t.Run("forwarded to every run", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runTask(t, runRequest{task: 91, slug: "maxcost", args: []string{"--max-cost", "0.5"}},
			"", "FAKE_TORNO_EXITS=2 0")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if n := strings.Count(f.argLog(t), "--max-cost 0.5"); n != 2 {
			t.Errorf("--max-cost 0.5 appears %d times, want 2:\n%s", n, f.argLog(t))
		}
	})

	t.Run("not passed by default", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runTask(t, runRequest{task: 92, slug: "maxcost"}, "")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if strings.Contains(f.argLog(t), "--max-cost") {
			t.Errorf("torno got --max-cost without being asked:\n%s", f.argLog(t))
		}
	})

	t.Run("from the environment", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runTask(t, runRequest{task: 93, slug: "maxcost"}, "", "TORNO_TASK_MAX_COST=2")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if !strings.Contains(f.argLog(t), "--max-cost 2") {
			t.Errorf("torno did not get --max-cost 2:\n%s", f.argLog(t))
		}
	})

	for _, v := range []string{"abc", "0", "-1", "1.2.3"} {
		t.Run("invalid "+v, func(t *testing.T) {
			f := newFixture(t)
			_, stderr, code := f.run(t, "run-task.sh", []string{"12", "slug", f.spec, "--max-cost", v}, "")
			if code != 64 {
				t.Fatalf("exit = %d, want 64; stderr:\n%s", code, stderr)
			}
			if want := "run-task: --max-cost must be a positive decimal: " + v; v != "-1" && !strings.Contains(stderr, want) {
				t.Errorf("stderr does not contain %q:\n%s", want, stderr)
			}
		})
	}
}

func TestRunTaskGateResetsOnSecondPass(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	stdout, stderr, code := f.runTask(t,
		runRequest{task: 83, slug: "reset", args: []string{"--escalate-model", "escalate/model"}},
		"y\nn\n", "FAKE_TORNO_EXITS=2 2 0")
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if n := f.invocations(t); n != 3 {
		t.Fatalf("torno ran %d times, want 3:\n%s", n, stderr)
	}
	// The first pass fails the run gate; the second, after run 3, must pass.
	if want := "run-task: gate: PASS"; !strings.Contains(stderr, want) {
		t.Errorf("the second gate pass did not reset the first: stderr does not contain %q:\n%s", want, stderr)
	}
	if !strings.Contains(stderr, "run-task: gate PASS") {
		t.Errorf("the summary block does not show the passing gate:\n%s", stderr)
	}
	if !strings.Contains(stdout, "model3: escalate/model") {
		t.Errorf("the report does not name the escalated model:\n%s", stdout)
	}
	// Nothing changed on disk: the summary block says so as a phase line
	// instead of printing an empty diffstat.
	if !strings.Contains(stderr, "run-task: no files changed") {
		t.Errorf("the summary block does not report the empty diffstat:\n%s", stderr)
	}
}

// TestRunTaskCheatDetection checks the cheat check of the gate: a run that
// modifies or deletes a test file the spec did not list fails the gate with the
// cheat reason and records a Torno-Cheat trailer, while a new test file and a
// listed test file are fine.
func TestRunTaskCheatDetection(t *testing.T) {
	t.Parallel()

	// baseFile adds a tracked file to the fixture main checkout, so the worktree
	// run-task.sh builds from origin/main holds it and a run can modify it.
	baseFile := func(t *testing.T, f *fixture, path string) {
		t.Helper()
		writeFile(t, filepath.Join(f.root, path), "package foo\n", 0o644)
		f.git(t, f.root, "add", "-A")
		f.git(t, f.root, "commit", "-q", "-m", "add "+path)
		f.git(t, f.root, "push", "-q", "origin", "main")
	}

	for _, tt := range []struct {
		name  string
		spec  string
		base  string // tracked file the base already holds, "" for none
		touch string // file the fake torno writes, "" when it deletes
		rm    string // file the fake torno deletes, "" when it writes
		cheat bool
	}{
		{
			name:  "an existing test file the spec did not list is a cheat",
			spec:  "Do the task.\n",
			base:  "internal/foo_test.go",
			touch: "internal/foo_test.go",
			cheat: true,
		},
		{
			name:  "a deleted test file the spec did not list is a cheat",
			spec:  "Do the task.\n",
			base:  "internal/gone_test.go",
			rm:    "internal/gone_test.go",
			cheat: true,
		},
		{
			name:  "a testdata file the spec did not list is a cheat",
			spec:  "Do the task.\n",
			base:  "testdata/case.json",
			touch: "testdata/case.json",
			cheat: true,
		},
		{
			name:  "a verify.sh the spec did not list is a cheat",
			spec:  "Do the task.\n",
			base:  "tasks/x/verify.sh",
			touch: "tasks/x/verify.sh",
			cheat: true,
		},
		{
			name:  "a test file under a name with a space and non-ASCII letters is a cheat",
			spec:  "Do the task.\n",
			base:  "é dir/foo_test.go",
			touch: "é dir/foo_test.go",
			cheat: true,
		},
		{
			name:  "a testdata file under a name with a space is a cheat",
			spec:  "Do the task.\n",
			base:  "my pkg/testdata/case.json",
			touch: "my pkg/testdata/case.json",
			cheat: true,
		},
		{
			name:  "a new test file is fine",
			spec:  "paths: b/**\nDo the task.\n",
			touch: "b/new_test.go",
		},
		{
			name:  "a test file listed in paths is fine",
			spec:  "paths: a/**\nDo the task.\n",
			base:  "a/foo_test.go",
			touch: "a/foo_test.go",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if tt.base != "" {
				baseFile(t, f, tt.base)
			}
			writeFile(t, f.spec, tt.spec, 0o644)
			changed, extra := tt.touch, "FAKE_TORNO_TOUCH="+tt.touch
			if tt.rm != "" {
				changed, extra = tt.rm, "FAKE_TORNO_RM="+tt.rm
			}
			_, stderr, code := f.runTask(t, runRequest{task: 105, slug: "cheat"}, "", extra)
			if code != 0 {
				t.Fatalf("exit = %d, want 0 (the default answer leaves the worktree); stderr:\n%s", code, stderr)
			}
			wt := filepath.Join(f.base, "torno-t105")
			gitdir := f.git(t, wt, "rev-parse", "--absolute-git-dir")
			data, err := os.ReadFile(filepath.Join(gitdir, "torno-trailers"))
			if err != nil {
				t.Fatalf("no trailer block after the run: %v\n%s", err, stderr)
			}
			trailers := string(data)
			if !tt.cheat {
				if strings.Contains(stderr, "run-task: cheat:") {
					t.Errorf("a legal test change was reported as a cheat:\n%s", stderr)
				}
				if strings.Contains(trailers, "Torno-Cheat") {
					t.Errorf("a legal test change recorded Torno-Cheat:\n%s", trailers)
				}
				return
			}
			for _, want := range []string{
				"run-task: cheat: modified tests " + changed,
				"run-task: gate cheat: FAIL (" + changed + ")",
				"gate FAILED: cheat (" + changed + ")",
			} {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr does not contain %q:\n%s", want, stderr)
				}
			}
			if !strings.Contains(trailers, "Torno-Cheat: tests") {
				t.Errorf("the trailer block does not record the cheat:\n%s", trailers)
			}
			if !strings.Contains(trailers, "Torno-Gate: fail") {
				t.Errorf("the trailer block does not record the failed gate:\n%s", trailers)
			}
		})
	}
}

// TestRunTaskGateCommaPaths checks the spec parser with comma-separated "paths:"
// and "tests:" lines: "paths: a/**, b/**" reads both globs, so a file under a/
// passes the gate and a file elsewhere fails it instead of the gate being
// skipped with "the spec has no paths: line", and "tests: A, B" names both
// tests.
func TestRunTaskGateCommaPaths(t *testing.T) {
	t.Parallel()
	t.Run("paths", func(t *testing.T) {
		for _, tt := range []struct {
			name  string
			touch string
			want  string
		}{
			{"a file under the first glob passes", "a/one.txt", "gate paths: PASS"},
			{"a file under the second glob passes", "b/two.txt", "gate paths: PASS"},
			{"a file outside both globs fails", "c/three.txt", "gate paths: FAIL (c/three.txt)"},
		} {
			t.Run(tt.name, func(t *testing.T) {
				f := newFixture(t)
				writeFile(t, f.spec, "paths: a/**, b/**\nDo the task.\n", 0o644)
				_, stderr, code := f.runTask(t, runRequest{task: 97, slug: "comma-paths"}, "",
					"FAKE_TORNO_TOUCH="+tt.touch)
				if code != 0 {
					t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
				}
				if want := "run-task: " + tt.want; !strings.Contains(stderr, want) {
					t.Errorf("stderr does not contain %q:\n%s", want, stderr)
				}
				if strings.Contains(stderr, "the spec has no paths: line") {
					t.Errorf("the comma-separated paths line was not read:\n%s", stderr)
				}
			})
		}
	})

	t.Run("tests", func(t *testing.T) {
		// The fixture worktree has no Go test, so both names come back missing:
		// what matters is that the comma-separated line named both of them,
		// instead of one name "TestOne, TestTwo" or a skipped gate.
		f := newFixture(t)
		writeFile(t, f.spec, "tests: TestOne, TestTwo\nDo the task.\n", 0o644)
		_, stderr, code := f.runTask(t, runRequest{task: 90, slug: "comma-tests"}, "")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if want := "run-task: gate tests: FAIL (TestOne: missing TestTwo: missing)"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
		if strings.Contains(stderr, "the spec has no tests: line") {
			t.Errorf("the comma-separated tests line was not read:\n%s", stderr)
		}
	})
}

func TestRunTaskStderrVisibleWithTTY(t *testing.T) {
	t.Parallel()
	req := runRequest{task: 88, slug: "stderr", args: []string{"--escalate-model", "escalate/model"}}
	for _, tc := range []struct {
		name string
		pty  bool
	}{
		{"with a pty", true},
		{"without a tty", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			var stdout, stderr string
			var code int
			if tc.pty {
				args := append([]string{"88", "stderr", f.spec}, req.args...)
				stdout, stderr, code = f.ptyRun(t, "run-task.sh", args, []string{"y", "n"},
					"FAKE_TORNO_EXITS=2 2 0")
			} else {
				stdout, stderr, code = f.runTask(t, req, "y\nn\n", "FAKE_TORNO_EXITS=2 2 0")
			}
			_ = stdout
			if code != 0 {
				t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
			}
			// Every line after the first prompt (the escalation question)
			// must still reach stderr.
			for _, want := range []string{
				"run-task: run 3 (escalated): escalate/model",
				"run-task: gate: PASS",
				"run-task: summary",
				"run-task: left ",
			} {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr does not contain %q after the first prompt:\n%s", want, stderr)
				}
			}
		})
	}
}

func TestRunTaskChildrenDoNotEatAnswers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// make check reads stdin: without </dev/null on the child it would swallow
	// the answer meant for the escalation question.
	writeFile(t, filepath.Join(f.root, "Makefile"), "check:\n\tread -r x || true\n", 0o644)
	f.git(t, f.root, "add", "-A")
	f.git(t, f.root, "commit", "-q", "-m", "make check reads stdin")
	f.git(t, f.root, "push", "-q", "origin", "main")

	_, stderr, code := f.runTask(t,
		runRequest{task: 87, slug: "stdin", args: []string{"--escalate-model", "escalate/model"}},
		"y\n", "FAKE_TORNO_EXITS=2 2 0")
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if n := f.invocations(t); n != 3 {
		t.Fatalf("torno ran %d times, want 3 (make check ate the answer y):\n%s", n, stderr)
	}
}

func TestRunTaskBadJSONDoesNotAbort(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	stdout, stderr, code := f.runTask(t, runRequest{task: 86, slug: "badjson"},
		"n\n", "FAKE_TORNO_RAW=not json at all")
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (the report and the question must still happen); stderr:\n%s", code, stderr)
	}
	if !strings.Contains(stderr, "Close t86-badjson?") {
		t.Errorf("the closing question was not asked:\n%s", stderr)
	}
	if !strings.Contains(stdout, "run1: (no json)") {
		t.Errorf("the report does not show the unreadable run json:\n%s", stdout)
	}
}

func TestRunTaskNullSummaryFails(t *testing.T) {
	t.Parallel()
	nullJSON := `{"type":"result","subtype":"success","num_turns":2,"total_cost_usd":0.01,"result":null,"session_path":"/tmp/session.jsonl"}`
	maxTurnsJSON := `{"type":"result","subtype":"error_max_turns","num_turns":2,"total_cost_usd":0.01,"result":"done","session_path":"/tmp/session.jsonl"}`

	t.Run("null result", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runTask(t, runRequest{task: 84, slug: "nullsummary"},
			"", "FAKE_TORNO_RAW="+nullJSON)
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if want := "run-task: gate run: FAIL (empty summary)"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
	})

	t.Run("error_max_turns subtype", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runTask(t, runRequest{task: 85, slug: "maxsubtype"},
			"", "FAKE_TORNO_RAW="+maxTurnsJSON, "FAKE_TORNO_EXITS=0 0")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if want := "run-task: gate run: FAIL (run 2 hit max turns (error_max_turns))"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
	})
}

// TestRunTaskSummaryFallback checks the summary of a run that used up its turns
// and left no result: the last assistant message of its session is used,
// marked "(from last message, run hit max turns)". A session with no assistant
// message and a run that did not hit max turns leave the summary empty.
func TestRunTaskSummaryFallback(t *testing.T) {
	t.Parallel()
	// session is the jsonl of a run that stopped in the middle of the task: a
	// user message, a usage line and two assistant messages, the last one being
	// the text the summary falls back to.
	session := strings.Join([]string{
		`{"v":1,"type":"message","id":"a","data":{"role":"user","content":"do the task"}}`,
		`{"v":1,"type":"usage","id":"u","data":{"tokens":10}}`,
		`{"v":1,"type":"message","id":"b","data":{"role":"assistant","content":"still working"}}`,
		`{"v":1,"type":"message","id":"c","data":{"role":"assistant","content":"commit: fix(scripts) (T98)"}}`,
	}, "\n") + "\n"

	t.Run("the last assistant message is the summary", func(t *testing.T) {
		f := newFixture(t)
		stdout, stderr, code := f.runTask(t, runRequest{task: 98, slug: "fallback"}, "",
			"FAKE_TORNO_EXITS=2 2", "FAKE_TORNO_RESULT=", "FAKE_TORNO_SESSION="+session)
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if want := "run-task: run 2 left no summary: using its last assistant message"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
		want := "(from last message, run hit max turns)\ncommit: fix(scripts) (T98)"
		if !strings.Contains(stdout, want) {
			t.Errorf("the report does not show the fallback summary %q:\n%s", want, stdout)
		}
		// The gate fails on the max turns, not on an empty summary: the
		// fallback filled it in.
		if want := "run-task: gate run: FAIL (run 2 ended on max turns, exit 2)"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
		if strings.Contains(stderr, "empty summary") {
			t.Errorf("the gate saw an empty summary although the fallback filled it:\n%s", stderr)
		}
	})

	t.Run("a session without an assistant message stays empty", func(t *testing.T) {
		f := newFixture(t)
		stdout, stderr, code := f.runTask(t, runRequest{task: 99, slug: "fallback"}, "",
			"FAKE_TORNO_EXITS=2 2", "FAKE_TORNO_RESULT=",
			"FAKE_TORNO_SESSION="+`{"v":1,"type":"message","id":"a","data":{"role":"user","content":"do it"}}`+"\n")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		out := stdout + stderr
		if strings.Contains(out, "from last message") {
			t.Errorf("a session with no assistant message produced a fallback summary:\n%s", out)
		}
		if want := "summary: (empty)"; !strings.Contains(stdout, want) {
			t.Errorf("the report does not mark the summary empty (%q):\n%s", want, stdout)
		}
	})

	t.Run("a run that did not hit max turns does not fall back", func(t *testing.T) {
		f := newFixture(t)
		stdout, stderr, code := f.runTask(t, runRequest{task: 89, slug: "fallback"}, "",
			"FAKE_TORNO_RESULT=", "FAKE_TORNO_SESSION="+session)
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		out := stdout + stderr
		if strings.Contains(out, "from last message") {
			t.Errorf("a run that ended cleanly fell back to its session log:\n%s", out)
		}
		if want := "run-task: gate run: FAIL (empty summary)"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
	})
}

func TestRunTaskOptionValueDash(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, tt := range []struct {
		name string
		args []string
	}{
		{"model", []string{"12", "slug", "spec.md", "--model", "--verbose"}},
		{"max turns", []string{"12", "slug", "spec.md", "--max-turns", "-1"}},
		{"escalate model", []string{"12", "slug", "spec.md", "--escalate-model", "--model"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, stderr, code := f.run(t, "run-task.sh", tt.args, "")
			if code != 64 {
				t.Fatalf("exit = %d, want 64; stderr:\n%s", code, stderr)
			}
			if want := "run-task: " + tt.args[3] + " needs a value"; !strings.Contains(stderr, want) {
				t.Errorf("stderr does not contain %q:\n%s", want, stderr)
			}
		})
	}
}

// TestRunTaskRunLine checks the one-line end of every run: turns against the
// turn limit, elapsed time, cost against the budget (or /unlimited) and the
// exit code with its reason. The cost keeps two decimals, or four below one
// cent.
func TestRunTaskRunLine(t *testing.T) {
	t.Parallel()
	// runLine returns the "run1: turns=..." line of a stderr, prefix included.
	runLine := func(t *testing.T, stderr string) string {
		t.Helper()
		for _, line := range strings.Split(stderr, "\n") {
			if i := strings.Index(line, "run1: turns="); i >= 0 {
				return line[i:]
			}
		}
		t.Fatalf("no run 1 line in stderr:\n%s", stderr)
		return ""
	}

	t.Run("no --max-cost prints /unlimited", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runTask(t, runRequest{task: 67, slug: "runline"}, "",
			"FAKE_TORNO_TURNS=15", "FAKE_TORNO_COST=0.21")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		line := runLine(t, stderr)
		if want := "run1: turns=15/100 time="; !strings.HasPrefix(line, want) {
			t.Errorf("run line = %q, want the prefix %q:\n%s", line, want, stderr)
		}
		if want := "s cost=$0.21/unlimited exit=0 (done)"; !strings.HasSuffix(line, want) {
			t.Errorf("run line = %q, want the suffix %q:\n%s", line, want, stderr)
		}
	})

	t.Run("--max-cost is shown next to the cost", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runTask(t,
			runRequest{task: 68, slug: "runline", args: []string{"--max-cost", "1"}}, "",
			"FAKE_TORNO_COST=0.21")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if line := runLine(t, stderr); !strings.HasSuffix(line, "s cost=$0.21/$1.00 exit=0 (done)") {
			t.Errorf("run line = %q, want $0.21/$1.00:\n%s", line, stderr)
		}
	})

	t.Run("a cost below one cent keeps four decimals", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runTask(t,
			runRequest{task: 69, slug: "runline", args: []string{"--max-cost", "0.005"}}, "",
			"FAKE_TORNO_COST=0.0042")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if line := runLine(t, stderr); !strings.HasSuffix(line, "s cost=$0.0042/$0.0050 exit=0 (done)") {
			t.Errorf("run line = %q, want four decimals on both sides:\n%s", line, stderr)
		}
	})

	for _, tt := range []struct{ code, want string }{
		{"2", "exit=2 (max turns)"},
		{"3", "exit=3 (max cost)"},
		{"4", "exit=4 (loop detected)"},
		{"5", "exit=5 (denied streak)"},
		{"130", "exit=130 (cancelled)"},
	} {
		t.Run("exit "+tt.code, func(t *testing.T) {
			f := newFixture(t)
			_, stderr, _ := f.runTask(t, runRequest{task: 70, slug: "runline"}, "",
				"FAKE_TORNO_EXITS="+tt.code)
			if line := runLine(t, stderr); !strings.HasSuffix(line, tt.want) {
				t.Errorf("run line = %q, want it to end with %q:\n%s", line, tt.want, stderr)
			}
		})
	}
}

// TestRunTaskRealLogPaths checks the logs: block of the report: the real files,
// one per line, never a glob, and every path exists.
func TestRunTaskRealLogPaths(t *testing.T) {
	t.Parallel()
	// logPaths returns the paths listed under "logs:" in the report of a task.
	logPaths := func(t *testing.T, f *fixture, n int) []string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(f.cache, "run-task", fmt.Sprintf("t%d.txt", n)))
		if err != nil {
			t.Fatal(err)
		}
		var paths []string
		seen := false
		for _, line := range strings.Split(string(data), "\n") {
			if line == "logs:" {
				seen = true
				continue
			}
			if !seen || strings.TrimSpace(line) == "" {
				continue
			}
			paths = append(paths, strings.TrimSpace(line))
		}
		if !seen {
			t.Fatalf("the report has no logs: block:\n%s", data)
		}
		for _, p := range paths {
			if strings.Contains(p, "*") {
				t.Errorf("the report lists a glob, not a file: %q", p)
			}
			if _, err := os.Stat(p); err != nil {
				t.Errorf("the report lists a missing file: %v", err)
			}
		}
		return paths
	}

	t.Run("one run", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runTask(t, runRequest{task: 65, slug: "logs"}, "")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		paths := logPaths(t, f, 65)
		want := []string{
			filepath.Join(f.cache, "run-task", "t65-run1.json"),
			filepath.Join(f.cache, "run-task", "t65-check.txt"),
		}
		if got, want := strings.Join(paths, "\n"), strings.Join(want, "\n"); got != want {
			t.Errorf("logs:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("an escalated run lists every json", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runTask(t,
			runRequest{task: 66, slug: "logs", args: []string{"--escalate-model", "escalate/model"}},
			"y\n", "FAKE_TORNO_EXITS=2 2 0")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		paths := logPaths(t, f, 66)
		want := []string{
			filepath.Join(f.cache, "run-task", "t66-run1.json"),
			filepath.Join(f.cache, "run-task", "t66-run2.json"),
			filepath.Join(f.cache, "run-task", "t66-run3.json"),
			filepath.Join(f.cache, "run-task", "t66-check.txt"),
		}
		if got, want := strings.Join(paths, "\n"), strings.Join(want, "\n"); got != want {
			t.Errorf("logs:\n%s\nwant:\n%s", got, want)
		}
	})
}

func TestCloseTaskErrors(t *testing.T) {
	t.Parallel()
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

// divergedWorktree adds a branch t1-x that conflicts with main on
// conflict.txt, plus its worktree, and returns the worktree path and the
// branch head.
func divergedWorktree(t *testing.T, f *fixture) (string, string) {
	t.Helper()
	wt := filepath.Join(f.base, "torno-t1")
	f.git(t, f.root, "checkout", "-q", "-b", "t1-x")
	writeFile(t, filepath.Join(f.root, "conflict.txt"), "branch\n", 0o644)
	f.git(t, f.root, "add", "-A")
	f.git(t, f.root, "commit", "-q", "-m", "branch change")
	branchSHA := f.git(t, f.root, "rev-parse", "HEAD")

	f.git(t, f.root, "push", "-q", "-u", "origin", "t1-x")
	f.git(t, f.root, "checkout", "-q", "main")
	writeFile(t, filepath.Join(f.root, "conflict.txt"), "main\n", 0o644)
	f.git(t, f.root, "add", "-A")
	f.git(t, f.root, "commit", "-q", "-m", "main change")
	f.git(t, f.root, "push", "-q", "origin", "main")
	f.git(t, f.root, "worktree", "add", "-q", wt, "t1-x")
	return wt, branchSHA
}

// waitCI sources lib.sh in bash and runs wait_ci, returning stdout, stderr and
// the exit code.
func (f *fixture) waitCI(t *testing.T, extra ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bashPath(t), "-c",
		`LIB_PREFIX=test:; . "$1"; wait_ci t1-x 0123456789abcdef`, "bash",
		filepath.Join(f.script, "lib.sh"))
	cmd.Dir = f.root
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = f.env(extra...)
	err := cmd.Run()
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("wait_ci: %v", err)
		}
		code = exit.ExitCode()
	}
	return stdout.String(), stderr.String(), code
}

func TestWaitCIPrintsWhileWaiting(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	stdout, stderr, code := f.waitCI(t, "CI_POLL_SECONDS=0", "FAKE_GH_EMPTY=7")
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if stdout != "42\n" {
		t.Errorf("stdout = %q, want %q", stdout, "42\n")
	}
	for _, want := range []string{"waiting for CI on 0123456", "still waiting for CI on 0123456", "CI run 42"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
	}
}

func TestWaitCINoRun(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	stdout, stderr, code := f.waitCI(t, "CI_POLL_SECONDS=0", "FAKE_GH_EMPTY=1000")
	if code != 1 {
		t.Fatalf("exit = %d, want 1; stderr:\n%s", code, stderr)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want it empty", stdout)
	}
	if want := "no CI run for 0123456"; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not contain %q:\n%s", want, stderr)
	}
}

func TestScriptsShareLib(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"run-task.sh", "close-task.sh"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if !strings.Contains(text, `lib.sh"`) || !strings.Contains(text, `. "$(dirname "$0")/lib.sh"`) {
			t.Errorf("%s does not source lib.sh", name)
		}
		if strings.Contains(text, "color_line()") {
			t.Errorf("%s defines color_line itself", name)
		}
	}
}

func TestCloseTaskHelpAnywhere(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wt := filepath.Join(f.base, "torno-t1")
	for _, args := range [][]string{
		{"-h"},
		{"--help"},
		{"t1-x", wt, "--help"},
		{"t1-x", "--help", wt},
		{"--help", "t1-x", wt},
	} {
		stdout, stderr, code := f.run(t, "close-task.sh", args, "")
		if code != 0 {
			t.Fatalf("%q: exit = %d, want 0; stderr:\n%s", args, code, stderr)
		}
		if !strings.Contains(stdout, "usage: close-task.sh <branch> <worktree>") {
			t.Errorf("%q: help did not go to stdout:\n%s", args, stdout)
		}
		if stderr != "" {
			t.Errorf("%q: help wrote to stderr: %q", args, stderr)
		}
	}
}

func TestCloseTaskRefusesRebaseInProgress(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wt, _ := divergedWorktree(t, f)
	// Leave a conflicting rebase in progress in the worktree.
	f.gitFail(t, wt, "rebase", "origin/main")

	_, stderr, code := f.run(t, "close-task.sh", []string{"t1-x", wt}, "")
	if code != 1 {
		t.Fatalf("exit = %d, want 1; stderr:\n%s", code, stderr)
	}
	if want := "close-task: a rebase or merge is in progress in " + wt; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not contain %q:\n%s", want, stderr)
	}
	if status := f.git(t, wt, "status"); !strings.Contains(status, "rebase in progress") {
		t.Errorf("the rebase in progress was not left alone:\n%s", status)
	}
}

func TestCloseTaskAbortsOnConflict(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wt, branchSHA := divergedWorktree(t, f)

	_, stderr, code := f.run(t, "close-task.sh", []string{"t1-x", wt}, "")
	if code != 1 {
		t.Fatalf("exit = %d, want 1; stderr:\n%s", code, stderr)
	}
	if want := "rebase conflict on t1-x against origin/main, rebase aborted"; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not contain %q:\n%s", want, stderr)
	}
	if !strings.Contains(stderr, "conflict.txt") {
		t.Errorf("the conflicting file was not printed:\n%s", stderr)
	}
	if status := f.git(t, wt, "status"); strings.Contains(status, "rebase in progress") {
		t.Errorf("the rebase was left in progress:\n%s", status)
	}
	if got := f.git(t, wt, "rev-parse", "HEAD"); got != branchSHA {
		t.Errorf("the branch moved from %s to %s: a commit was made", branchSHA, got)
	}
}

// behindWorktree adds branch t1-y on top of main with one commit, moves main
// on with another one and returns the worktree of t1-y: closing t1-y has to
// rebase it first, so close-task.sh reaches its post-rebase check.
func behindWorktree(t *testing.T, f *fixture) string {
	t.Helper()
	wt := filepath.Join(f.base, "torno-t1")
	f.git(t, f.root, "checkout", "-q", "-b", "t1-y")
	writeFile(t, filepath.Join(f.root, "branch.txt"), "branch\n", 0o644)
	f.git(t, f.root, "add", "-A")
	f.git(t, f.root, "commit", "-q", "-m", "branch change")
	f.git(t, f.root, "push", "-q", "-u", "origin", "t1-y")
	f.git(t, f.root, "checkout", "-q", "main")
	writeFile(t, filepath.Join(f.root, "main.txt"), "main\n", 0o644)
	f.git(t, f.root, "add", "-A")
	f.git(t, f.root, "commit", "-q", "-m", "main moved")
	f.git(t, f.root, "push", "-q", "origin", "main")
	f.git(t, f.root, "worktree", "add", "-q", wt, "t1-y")
	return wt
}

// TestCloseTaskPostRebaseSandboxed checks that the check close-task.sh runs
// after a rebase goes through the sandbox: TORNO_BIN is called as
// "<bin> sandbox -- make check" with the worktree as the working directory.
func TestCloseTaskPostRebaseSandboxed(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wt := behindWorktree(t, f)
	sandboxLog := filepath.Join(f.base, "sandbox-args.txt")

	_, stderr, code := f.run(t, "close-task.sh", []string{"t1-y", wt}, "",
		"FAKE_TORNO_SANDBOX_LOG="+sandboxLog)
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	want := wt + " sandbox -- env GOCACHE=/tmp/torno-gate-go-build make check"
	if lines := readLines(t, sandboxLog); len(lines) != 1 || lines[0] != want {
		t.Errorf("sandbox log = %q, want exactly [%q]", lines, want)
	}
}

// TestCloseTaskSandboxBinaryMissing checks that a TORNO_BIN that is not on
// PATH stops close-task.sh with one clear line instead of falling back to
// make check on the host.
func TestCloseTaskSandboxBinaryMissing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// The Makefile records a host run: close-task must never reach it.
	marker := filepath.Join(f.base, "host-make-check")
	writeFile(t, filepath.Join(f.root, "Makefile"), "check:\n\ttouch "+marker+"\n", 0o644)
	f.git(t, f.root, "add", "-A")
	f.git(t, f.root, "commit", "-q", "-m", "make check records a host run")
	f.git(t, f.root, "push", "-q", "origin", "main")
	wt := behindWorktree(t, f)

	_, stderr, code := f.run(t, "close-task.sh", []string{"t1-y", wt}, "",
		"TORNO_BIN=torno-not-installed")
	if code != 1 {
		t.Fatalf("exit = %d, want 1; stderr:\n%s", code, stderr)
	}
	want := "close-task: torno-not-installed not on PATH: cannot run make check in the sandbox"
	if !strings.Contains(stderr, want) {
		t.Errorf("stderr does not contain %q:\n%s", want, stderr)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("make check ran on the host (marker %s exists): %v", marker, err)
	}
}

// TestCloseRebuildsStable checks the rebuild after a successful close: the
// stable binary and the eval harness next to it are rebuilt from main when the
// merged commit touched cmd/ or internal/, a failed build (of either binary) is
// reported but never fails the close, and an unrelated commit skips the
// rebuild.
func TestCloseRebuildsStable(t *testing.T) {
	t.Parallel()
	// closeBranch adds t1-y on top of main with one commit touching path, pushes
	// it and returns its worktree and head.
	closeBranch := func(t *testing.T, f *fixture, path string) (string, string) {
		t.Helper()
		wt := filepath.Join(f.base, "torno-t1")
		f.git(t, f.root, "checkout", "-q", "-b", "t1-y")
		writeFile(t, filepath.Join(f.root, path), "// fixture\n", 0o644)
		f.git(t, f.root, "add", "-A")
		f.git(t, f.root, "commit", "-q", "-m", "touch "+path)
		sha := f.git(t, f.root, "rev-parse", "HEAD")
		f.git(t, f.root, "push", "-q", "-u", "origin", "t1-y")
		f.git(t, f.root, "checkout", "-q", "main")
		f.git(t, f.root, "worktree", "add", "-q", wt, "t1-y")
		return wt, sha
	}

	// The fake go logs its arguments, so the test tells a rebuild from a skipped
	// one. build is the exit code of every go call; "eval" fails only the build
	// of ./cmd/torno-eval, so the test tells the two rebuilds apart.
	goStub := func(exit string, log string) string {
		body := "#!/usr/bin/env bash\nset -euo pipefail\nprintf '%s\\n' \"$*\" >>\"" + log + "\"\n"
		if exit == "eval" {
			return body + "case \"$*\" in *torno-eval*) exit 1 ;; esac\nexit 0\n"
		}
		return body + "exit " + exit + "\n"
	}

	// wantStderr is the rebuild line each case must print: the ones it must
	// print, with BIN and EVAL replaced by the two binaries.
	for _, tt := range []struct {
		name    string
		path    string
		build   string // exit code of the fake go, or "eval" for a failing eval build
		rebuild bool
		want    []string
	}{
		{"internal is rebuilt", "internal/stable.go", "0", true, []string{
			"rebuilt BIN from main", "rebuilt EVAL from main"}},
		{"cmd is rebuilt", "cmd/x.go", "0", true, []string{
			"rebuilt BIN from main", "rebuilt EVAL from main"}},
		{"a failed build is not fatal", "internal/stable.go", "1", true, []string{
			"rebuild of BIN failed, not fatal"}},
		{"a failed eval build is not fatal", "internal/stable.go", "eval", true, []string{
			"rebuilt BIN from main", "rebuild of EVAL failed, not fatal"}},
		{"an unrelated commit is skipped", "docs/notes.md", "0", false, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			wt, sha := closeBranch(t, f, tt.path)
			goLog := filepath.Join(f.base, "go-args.txt")
			writeFile(t, filepath.Join(filepath.Dir(f.bin), "go"), goStub(tt.build, goLog), 0o755)

			_, stderr, code := f.run(t, "close-task.sh", []string{"t1-y", wt}, "")
			if code != 0 {
				t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
			}
			if want := "closed t1-y at " + sha[:7]; !strings.Contains(stderr, want) {
				t.Errorf("the close was not reported, want %q:\n%s", want, stderr)
			}
			got := ""
			if data, err := os.ReadFile(goLog); err == nil {
				got = string(data)
			}
			bin := "build -o " + f.bin + " ./cmd/torno"
			evalBin := filepath.Join(filepath.Dir(f.bin), "torno-eval")
			evalBuild := "build -o " + evalBin + " ./cmd/torno-eval"
			switch {
			case !tt.rebuild:
				if got != "" {
					t.Errorf("go ran for an unrelated commit: %q", got)
				}
			default:
				if !strings.Contains(got, bin) {
					t.Errorf("go was not asked to %q: %q", bin, got)
				}
				switch tt.build {
				case "0", "eval":
					// The eval harness next to the stable binary is rebuilt with it.
					if !strings.Contains(got, evalBuild) {
						t.Errorf("go was not asked to %q: %q", evalBuild, got)
					}
				default:
					// A failed stable build stops the rebuild: only the eval
					// harness is left alone, and reported as skipped.
					if strings.Contains(got, "torno-eval") {
						t.Errorf("the eval harness was rebuilt after a failed stable build: %q", got)
					}
				}
			}
			if tt.rebuild {
				for _, w := range tt.want {
					w = strings.ReplaceAll(w, "BIN", f.bin)
					w = strings.ReplaceAll(w, "EVAL", evalBin)
					if !strings.Contains(stderr, w) {
						t.Errorf("stderr does not contain %q:\n%s", w, stderr)
					}
				}
			} else if strings.Contains(stderr, "rebuilt") || strings.Contains(stderr, "rebuild") {
				t.Errorf("an unrelated commit printed a rebuild line:\n%s", stderr)
			}
		})
	}
}

// movingGH is the fake gh of the fast-forward-race test: `run list` answers 42
// and every `run watch` commits and pushes one more commit in the main checkout,
// so main moves while CI runs. FAKE_GH_MOVES counts the moves; MOVE_ONCE moves
// only on the first watch. FAKE_GH_LOG records the calls.
const movingGH = `#!/usr/bin/env bash
set -euo pipefail

if [ -n "${FAKE_GH_LOG:-}" ]; then
	printf '%s\n' "$*" >>"$FAKE_GH_LOG"
fi
case "${1:-} ${2:-}" in
"run list")
	echo 42
	;;
"run watch")
	moves=$(($(cat "${FAKE_GH_MOVES:-/dev/null}" 2>/dev/null || echo 0) + 1))
	echo "$moves" >"${FAKE_GH_MOVES}"
	if [ "${FAKE_GH_MOVE_ONCE:-0}" = 1 ] && [ "$moves" -gt 1 ]; then
		exit 0
	fi
	printf 'moved\n' >"moved-$moves.txt"
	git add "moved-$moves.txt"
	git commit -q -m "main moved during CI ($moves)"
	git push -q origin main
	;;
*) exit 1 ;;
esac
`

// TestCloseRebasesWhenMainMovesDuringCI checks the fast-forward race: main that
// moves while CI is running makes the fast-forward fail, so the branch is
// rebased on the new main, checked and pushed again, CI is waited for on the new
// head and the merge is retried. Main that keeps moving stops the close after
// two rebases with one clear line.
func TestCloseRebasesWhenMainMovesDuringCI(t *testing.T) {
	t.Parallel()
	// closeBranch adds t1-y on top of main with one commit touching branch.txt,
	// pushes it and returns its worktree.
	closeBranch := func(t *testing.T, f *fixture) string {
		t.Helper()
		wt := filepath.Join(f.base, "torno-t1")
		f.git(t, f.root, "checkout", "-q", "-b", "t1-y")
		writeFile(t, filepath.Join(f.root, "branch.txt"), "branch\n", 0o644)
		f.git(t, f.root, "add", "-A")
		f.git(t, f.root, "commit", "-q", "-m", "branch change")
		f.git(t, f.root, "push", "-q", "-u", "origin", "t1-y")
		f.git(t, f.root, "checkout", "-q", "main")
		f.git(t, f.root, "worktree", "add", "-q", wt, "t1-y")
		return wt
	}

	t.Run("main moves once: the branch is rebased and merged", func(t *testing.T) {
		f := newFixture(t)
		wt := closeBranch(t, f)
		moves := filepath.Join(f.base, "gh-moves.txt")
		log := filepath.Join(f.base, "gh-args.txt")
		writeFile(t, filepath.Join(filepath.Dir(f.bin), "gh"), movingGH, 0o755)

		_, stderr, code := f.run(t, "close-task.sh", []string{"t1-y", wt}, "",
			"FAKE_GH_MOVES="+moves, "FAKE_GH_MOVE_ONCE=1")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if want := "close-task: main moved during the CI wait: rebasing t1-y onto origin/main (1/2)"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
		if n := strings.Count(stderr, "main moved during the CI wait"); n != 1 {
			t.Errorf("the branch was rebased %d times, want 1:\n%s", n, stderr)
		}
		if !strings.Contains(stderr, "close-task: make check green after the rebase") {
			t.Errorf("the rebased branch was not checked:\n%s", stderr)
		}
		// Both the moved main commit and the rebased branch commit are on main,
		// and CI was waited for twice: the first head and the rebased one.
		if want := "main moved during CI (1)"; f.git(t, f.root, "log", "-1", "--format=%s", "main~1") != want {
			t.Errorf("main~1 = %q, want %q", f.git(t, f.root, "log", "-1", "--format=%s", "main~1"), want)
		}
		if want := "branch change"; f.git(t, f.root, "log", "-1", "--format=%s", "main") != want {
			t.Errorf("main is not the rebased branch commit:\n%s", f.git(t, f.root, "log", "-2", "--format=%s", "main"))
		}
		ghLog, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(ghLog), "run watch"); n != 2 {
			t.Errorf("CI was watched %d times, want 2 (before and after the rebase):\n%s", n, ghLog)
		}
		if _, err := os.Stat(wt); !os.IsNotExist(err) {
			t.Errorf("the worktree was not removed: %v", err)
		}
	})

	t.Run("main keeps moving: the close stops after two rebases", func(t *testing.T) {
		f := newFixture(t)
		wt := closeBranch(t, f)
		moves := filepath.Join(f.base, "gh-moves.txt")
		writeFile(t, filepath.Join(filepath.Dir(f.bin), "gh"), movingGH, 0o755)

		_, stderr, code := f.run(t, "close-task.sh", []string{"t1-y", wt}, "",
			"FAKE_GH_MOVES="+moves)
		if code != 1 {
			t.Fatalf("exit = %d, want 1; stderr:\n%s", code, stderr)
		}
		if want := "close-task: cannot fast-forward main to t1-y after 2 rebases: main moved again, check the main checkout"; !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
		if n := strings.Count(stderr, "main moved during the CI wait"); n != 2 {
			t.Errorf("the branch was rebased %d times, want 2:\n%s", n, stderr)
		}
	})
}

// TestRunTaskCloseDirtyMain checks the preconditions of the close: a main
// checkout with local changes (tracked or untracked) is reported before the
// commit prompt, the loop can be left with n, and nothing was committed or
// pushed.
func TestRunTaskCloseDirtyMain(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		dirty func(t *testing.T, f *fixture) string // dirty path, also the name to look for
	}{
		{"modified tracked file", func(t *testing.T, f *fixture) string {
			writeFile(t, filepath.Join(f.root, "README.md"), "modified\n", 0o644)
			return "README.md"
		}},
		{"untracked file", func(t *testing.T, f *fixture) string {
			writeFile(t, filepath.Join(f.root, "scratch.txt"), "x\n", 0o644)
			return "scratch.txt"
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			name := tt.dirty(t, f)

			stdout, stderr, code := f.runTask(t, runRequest{task: 93, slug: "dirty-main"},
				"y\nn\n", "FAKE_TORNO_TOUCH=notes.txt")
			if code != 1 {
				t.Fatalf("exit = %d, want 1; stderr:\n%s", code, stderr)
			}
			if want := "main has local changes: commit or stash them first"; !strings.Contains(stderr, want) {
				t.Errorf("stderr does not contain %q:\n%s", want, stderr)
			}
			if !strings.Contains(stderr, name) {
				t.Errorf("stderr does not name %q:\n%s", name, stderr)
			}
			if strings.Contains(stderr, "commit message:") {
				t.Errorf("the commit prompt ran with a dirty main checkout:\n%s", stderr)
			}
			if want := "left "; !strings.Contains(stderr, want) {
				t.Errorf("stderr does not contain %q:\n%s", want, stderr)
			}
			wt := filepath.Join(f.base, "torno-t93")
			if got, want := f.git(t, wt, "rev-parse", "HEAD"), f.git(t, f.root, "rev-parse", "origin/main"); got != want {
				t.Errorf("worktree HEAD = %s, want origin/main %s", got, want)
			}
			if out := f.lsRemote(t, "refs/heads/t93-dirty-main"); out != "" {
				t.Errorf("the branch was pushed to origin: %s", out)
			}
			if strings.Contains(stdout, "close-task:") {
				t.Errorf("the close-task stub ran:\n%s", stdout)
			}
		})
	}
}

// TestRunTaskCloseDirtyMainRecovers answers y with the main checkout dirty,
// cleans main after the re-check question and lets the run finish: the commit
// and the close-task stub are the ones of the normal path.
func TestRunTaskCloseDirtyMainRecovers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeFile(t, filepath.Join(f.root, "README.md"), "modified\n", 0o644)
	originMainBefore := f.git(t, f.root, "rev-parse", "origin/main")

	run := f.startTask(t, runRequest{task: 94, slug: "dirty-main"},
		"FAKE_TORNO_TOUCH=notes.txt")
	run.write("y\n")
	run.waitStderr("press Enter to check again", 10*time.Second)

	// The check re-runs first, so main has to be clean before the Enter.
	f.git(t, f.root, "checkout", "--", "README.md")
	run.write("\n\n")

	stdout, stderr, code := run.finish()
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	wt := filepath.Join(f.base, "torno-t94")
	head := f.git(t, wt, "rev-parse", "HEAD")
	if head == originMainBefore {
		t.Errorf("the worktree branch was not committed")
	}
	if out := f.lsRemote(t, "refs/heads/t94-dirty-main"); !strings.HasPrefix(out, head) {
		t.Errorf("origin/t94-dirty-main = %q, want it at %s", out, head)
	}
	if !strings.Contains(stdout, "close-task: t94-dirty-main") {
		t.Errorf("the close-task stub did not run:\n%s", stdout)
	}
}

// TestRunTaskCloseMainAhead checks the third precondition: local main with
// commits origin/main lacks is reported and nothing is committed.
func TestRunTaskCloseMainAhead(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeFile(t, filepath.Join(f.root, "ahead.txt"), "ahead\n", 0o644)
	f.git(t, f.root, "add", "-A")
	f.git(t, f.root, "commit", "-q", "-m", "local main ahead")
	originMain := f.git(t, f.root, "rev-parse", "origin/main")

	_, stderr, code := f.runTask(t, runRequest{task: 95, slug: "main-ahead"},
		"y\nn\n", "FAKE_TORNO_TOUCH=notes.txt")
	if code != 1 {
		t.Fatalf("exit = %d, want 1; stderr:\n%s", code, stderr)
	}
	if want := "main has commits origin/main lacks: push them first"; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not contain %q:\n%s", want, stderr)
	}
	wt := filepath.Join(f.base, "torno-t95")
	if got := f.git(t, wt, "rev-parse", "HEAD"); got != originMain {
		t.Errorf("worktree HEAD = %s, want origin/main %s", got, originMain)
	}
	if strings.Contains(stderr, "commit message:") {
		t.Errorf("the commit prompt ran with main ahead of origin:\n%s", stderr)
	}
}

// TestRunTaskCloseRealCloseTask runs the real close-task.sh (not the fixture
// stub) end to end: the task commit lands on origin/main, the branch is deleted
// locally and on origin, and the worktree is removed.
func TestRunTaskCloseRealCloseTask(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, name := range []string{"close-task.sh", "lib.sh"} {
		data, err := os.ReadFile(filepath.Join(f.script, name))
		if err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if name == "close-task.sh" {
			mode = 0o755
		}
		writeFile(t, filepath.Join(f.root, "scripts", name), string(data), mode)
	}
	f.git(t, f.root, "add", "-A")
	f.git(t, f.root, "commit", "-q", "-m", "real close-task")
	f.git(t, f.root, "push", "-q", "origin", "main")
	mainBefore := f.git(t, f.root, "rev-parse", "main")

	_, stderr, code := f.runTask(t, runRequest{task: 96, slug: "real-close"}, "y\n\n",
		"FAKE_TORNO_TOUCH=notes.txt", "CI_POLL_SECONDS=0")
	if code != 0 {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	f.git(t, f.root, "fetch", "-q", "origin")
	originMain := f.git(t, f.root, "rev-parse", "origin/main")
	if originMain == mainBefore {
		t.Errorf("origin/main did not move: %s", originMain)
	}
	if got := f.git(t, f.root, "rev-parse", "main"); got != originMain {
		t.Errorf("local main = %s, want origin/main %s", got, originMain)
	}
	if !strings.Contains(f.git(t, f.root, "show", "--name-only", "--format=", "origin/main"), "notes.txt") {
		t.Errorf("the task commit is not on origin/main:\n%s",
			f.git(t, f.root, "show", "--stat", "origin/main"))
	}
	if out := f.lsRemote(t, "refs/heads/t96-real-close"); out != "" {
		t.Errorf("the branch is still on origin: %s", out)
	}
	f.gitFail(t, f.root, "show-ref", "--verify", "--quiet", "refs/heads/t96-real-close")
	if _, err := os.Stat(filepath.Join(f.base, "torno-t96")); !os.IsNotExist(err) {
		t.Errorf("the worktree was not removed: %v", err)
	}
}

// prePushMakeStub is the make of the pre-push hook test: it logs its arguments
// and succeeds.
const prePushMakeStub = `#!/bin/sh
printf '%s\n' "$*" >>"$HOOK_MAKE_LOG"
exit 0
`

// prePushTornoStub is the torno-stable of the pre-push hook test: it logs the
// command line and runs the rest after "sandbox --" on the host, because the
// test machine may not have bwrap.
const prePushTornoStub = `#!/bin/sh
printf '%s\n' "$*" >>"$HOOK_TORNO_LOG"
shift
[ "${1:-}" = -- ] && shift
exec "$@"
`

// TestPrePushHookSandboxed runs .githooks/pre-push directly, under /bin/sh and
// with a controlled PATH. With torno-stable installed the hook runs
// "torno-stable sandbox -- env GOCACHE=... make check"; without it, it refuses
// with exit 1 and a message on stderr, and make never runs (no host fallback).
func TestPrePushHookSandboxed(t *testing.T) {
	t.Parallel()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not found in PATH")
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(root, ".githooks", "pre-push")

	// runHook runs the hook in a temp work directory with a PATH that holds
	// only the two stubs plus env (the sandbox command line starts with it), and
	// returns its output plus the two log paths.
	runHook := func(t *testing.T, withTorno bool) (stdout, stderr string, code int, tornoLog, makeLog string) {
		t.Helper()
		dir := t.TempDir()
		bin := filepath.Join(dir, "bin")
		work := filepath.Join(dir, "work")
		for _, d := range []string{bin, work} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		tornoLog = filepath.Join(dir, "torno-args.txt")
		makeLog = filepath.Join(dir, "make-args.txt")
		writeFile(t, filepath.Join(bin, "make"), prePushMakeStub, 0o755)
		envPath, err := exec.LookPath("env")
		if err != nil {
			t.Skip("env not found in PATH")
		}
		if err := os.Symlink(envPath, filepath.Join(bin, "env")); err != nil {
			t.Fatal(err)
		}
		if withTorno {
			writeFile(t, filepath.Join(bin, "torno-stable"), prePushTornoStub, 0o755)
		}
		cmd := exec.Command(sh, hook)
		cmd.Dir = work
		cmd.Env = []string{
			"PATH=" + bin,
			"HOOK_TORNO_LOG=" + tornoLog,
			"HOOK_MAKE_LOG=" + makeLog,
		}
		var out, errBuf bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &errBuf
		runErr := cmd.Run()
		if runErr != nil {
			var exit *exec.ExitError
			if !errors.As(runErr, &exit) {
				t.Fatalf("pre-push: %v", runErr)
			}
			code = exit.ExitCode()
		}
		return out.String(), errBuf.String(), code, tornoLog, makeLog
	}

	t.Run("torno-stable is on PATH", func(t *testing.T) {
		stdout, stderr, code, tornoLog, makeLog := runHook(t, true)
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if lines, want := readLines(t, tornoLog), []string{"sandbox -- env GOCACHE=/tmp/torno-gate-go-build make check"}; !slices.Equal(lines, want) {
			t.Errorf("torno-stable was called as %q, want %q", lines, want)
		}
		if want := []string{"check"}; !slices.Equal(readLines(t, makeLog), want) {
			t.Errorf("make was called as %q, want %q", readLines(t, makeLog), want)
		}
		if strings.Contains(stderr, "not sandboxed") {
			t.Errorf("the hook warned although torno-stable is installed:\n%s", stderr)
		}
		if stdout != "" {
			t.Errorf("stdout = %q, want it empty", stdout)
		}
	})

	t.Run("torno-stable is not on PATH", func(t *testing.T) {
		stdout, stderr, code, tornoLog, makeLog := runHook(t, false)
		if code != 1 {
			t.Fatalf("exit = %d, want 1; stderr:\n%s", code, stderr)
		}
		want := "pre-push: torno-stable not installed; refusing to run make check on the host."
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, stderr)
		}
		if lines := readLines(t, makeLog); lines != nil {
			t.Errorf("make ran without torno-stable on PATH: %q", lines)
		}
		if lines := readLines(t, tornoLog); lines != nil {
			t.Errorf("the hook called torno-stable without it being on PATH: %q", lines)
		}
		if stdout != "" {
			t.Errorf("stdout = %q, want it empty", stdout)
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

// readLines returns the non-empty lines of a file, and nil when it is missing.
func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// docCodeBlock returns the first fenced code block of the section of path that
// starts at the given "## ..." heading, without the fences. A section without a
// block fails the test.
func docCodeBlock(t *testing.T, path, heading string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var block []string
	inSection, inBlock := false, false
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "## ") {
			if inSection {
				break
			}
			inSection = line == heading
			continue
		}
		if !inSection {
			continue
		}
		if strings.HasPrefix(line, "```") {
			if inBlock {
				return strings.Join(block, "\n")
			}
			inBlock = true
			continue
		}
		if inBlock {
			block = append(block, line)
		}
	}
	t.Fatalf("%s: no code block under %q", path, heading)
	return ""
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

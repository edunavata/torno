//go:build unix

package shell

import (
	"context"
	"os"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func waitDead(t *testing.T, pid int) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if !alive(pid) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("grandchild %d still alive", pid)
}

// grandchild starts a background sleep and prints its pid.
const grandchild = `sleep 60 & echo $!; wait`

func readPID(t *testing.T, out string) int {
	t.Helper()
	pid, err := strconv.Atoi(strings.TrimSpace(strings.SplitN(out, "\n", 2)[0]))
	if err != nil {
		t.Fatalf("no pid in %q", out)
	}
	return pid
}

func TestRun(t *testing.T) {
	tests := []struct {
		name string
		cmd  Cmd
		want Result
	}{
		{"ok", Cmd{Command: "echo hi"}, Result{Output: "hi\n"}},
		{"exit code", Cmd{Command: "echo x; exit 3"}, Result{Output: "x\n", ExitCode: 3}},
		{"stderr merged", Cmd{Command: "echo e >&2"}, Result{Output: "e\n"}},
		{"stdin closed", Cmd{Command: "cat; echo done"}, Result{Output: "done\n"}},
		{"env", Cmd{Command: "echo $PAGER $FOO", Env: []string{"FOO=bar"}}, Result{Output: "cat bar\n"}},
		{"dir", Cmd{Command: "pwd", Dir: "/"}, Result{Output: "/\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Local{}.Run(context.Background(), tt.cmd)
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}

func TestTimeoutKillsGrandchildren(t *testing.T) {
	res, err := Local{}.Run(context.Background(), Cmd{Command: grandchild, Timeout: 300 * time.Millisecond})
	if err != nil || !res.TimedOut {
		t.Fatalf("got %+v, %v; want TimedOut", res, err)
	}
	waitDead(t, readPID(t, res.Output))
}

func TestCancelKillsGrandchildren(t *testing.T) {
	// A file carries the pid: cancelled runs return no output.
	pidFile := t.TempDir() + "/pid"
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			if b, _ := os.ReadFile(pidFile); strings.HasSuffix(string(b), "\n") {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	_, err := Local{}.Run(ctx, Cmd{Command: "sleep 60 & echo $! > " + pidFile + "; wait"})
	if err == nil || ctx.Err() == nil {
		t.Fatalf("want ctx error, got %v", err)
	}
	b, _ := os.ReadFile(pidFile)
	waitDead(t, readPID(t, string(b)))
}

func TestBackgroundLeftoverKilled(t *testing.T) {
	res, err := Local{}.Run(context.Background(), Cmd{Command: "sleep 60 & echo $!"})
	if err != nil {
		t.Fatal(err)
	}
	waitDead(t, readPID(t, res.Output))
}

func TestHugeOutputKeepsHeadAndTail(t *testing.T) {
	res, err := Local{}.Run(context.Background(), Cmd{Command: "echo START; head -c 50000000 /dev/zero | tr '\\0' a; echo END"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Output) > MaxOutput+100 || !strings.HasPrefix(res.Output, "START\n") ||
		!strings.HasSuffix(res.Output, "END\n") || !strings.Contains(res.Output, "[truncated:") {
		t.Fatalf("bad output: len=%d head=%q tail=%q", len(res.Output), res.Output[:10], res.Output[len(res.Output)-10:])
	}
}

// TestRunStreamIsUncapped checks Cmd.Stream: the combined output goes to the
// writer as it arrives, however much there is, and the Result keeps no copy.
func TestRunStreamIsUncapped(t *testing.T) {
	var got strings.Builder
	res, err := Local{}.Run(context.Background(), Cmd{
		Command: "echo out; echo err >&2; head -c 40000 /dev/zero | tr '\\0' a",
		Stream:  &got,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Errorf("exit %d, want 0", res.ExitCode)
	}
	if res.Output != "" {
		t.Errorf("Result.Output = %q, want empty with a Stream", res.Output)
	}
	out := got.String()
	if !strings.Contains(out, "out\n") || !strings.Contains(out, "err\n") {
		t.Fatalf("streamed output misses stdout or stderr")
	}
	if len(out) != 40000+8 {
		t.Fatalf("streamed %d bytes, want 40008", len(out))
	}
}

func TestCappedRing(t *testing.T) {
	w := &capped{limit: 10}
	for _, s := range []string{"abc", "defgh", "ijklmnop", "q"} {
		w.Write([]byte(s))
	}
	if got, want := w.String(), "abcde\n[truncated: 7 bytes omitted from the middle]\nmnopq"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestNoLeakedGoroutines(t *testing.T) {
	before := runtimeGoroutines()
	for i := 0; i < 5; i++ {
		Local{}.Run(context.Background(), Cmd{Command: grandchild, Timeout: 100 * time.Millisecond})
	}
	for i := 0; i < 100 && runtimeGoroutines() > before; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if after := runtimeGoroutines(); after > before {
		t.Fatalf("goroutines: %d before, %d after", before, after)
	}
}

func runtimeGoroutines() int { return runtime.NumGoroutine() }

func TestLocalStripsSecrets(t *testing.T) {
	for k, v := range map[string]string{"MY_PROVIDER": "s1", "FOO_KEY": "s2", "gh_token": "s3", "X_SECRET": "s4", "DB_PASSWORD": "s5", "DEPLOY_PASS": "s6", "PGPASSWORD": "s7", "MYSQL_PWD": "s8", "OPENAI_APIKEY": "s9", "AWS_CREDENTIALS": "s10", "CDPATH": "/etc", "PRIVATE_URL": "https://user:pass@example.com/x", "PUBLIC_URL": "https://example.com/x", "KEEP_ME": "ok"} {
		t.Setenv(k, v)
	}
	res, err := Local{Strip: []string{"MY_PROVIDER"}}.Run(context.Background(),
		Cmd{Command: `echo "[$MY_PROVIDER|$FOO_KEY|$gh_token|$X_SECRET|$DB_PASSWORD|$DEPLOY_PASS|$PGPASSWORD|$MYSQL_PWD|$OPENAI_APIKEY|$AWS_CREDENTIALS|$CDPATH|$PRIVATE_URL|$PUBLIC_URL|$KEEP_ME|$EXTRA_KEY]"`, Env: []string{"EXTRA_KEY=explicit"}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(res.Output), "[||||||||||||https://example.com/x|ok|explicit]"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

// TestLocalAllowlist checks that with Allowlist only the allowed names, LC_*
// and the explicit Cmd.Env reach the command: secret-looking and arbitrary
// names are dropped, including those the suffix heuristic does not catch.
func TestLocalAllowlist(t *testing.T) {
	tests := []struct {
		name, value string
		kept        bool
	}{
		{"AWS_ACCESS_KEY_ID", "a1", false}, {"DEPLOY_PAT", "a2", false}, {"SVC_AUTH", "a3", false},
		{"DB_PWD", "a4", false}, {"DATABASE_URL", "postgres://db/x", false}, {"ARBITRARY", "a5", false},
		{"GOAUTH", "a6", false}, {"GITHUB_TOKEN", "a7", false}, {"GOPROXY", "https://u:p@h", false},
		{"LANG", "C.UTF-8", true}, {"LC_ALL", "C.UTF-8", true}, {"TZ", "UTC", true},
		{"GOFLAGS", "-count=1", true}, {"CI", "1", true},
	}
	for _, tt := range tests {
		t.Setenv(tt.name, tt.value)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := Local{Allowlist: true}.Run(context.Background(), Cmd{Command: `printenv ` + tt.name + `; true`})
			if err != nil {
				t.Fatal(err)
			}
			want := ""
			if tt.kept {
				want = tt.value
			}
			if got := strings.TrimSpace(res.Output); got != want {
				t.Fatalf("%s: got %q want %q", tt.name, got, want)
			}
		})
	}
	res, err := Local{Allowlist: true}.Run(context.Background(), Cmd{Command: `echo "$EXTRA $HOME"; command -v bash`, Env: []string{"EXTRA=explicit"}})
	if err != nil || res.ExitCode != 0 || !strings.HasPrefix(res.Output, "explicit "+os.Getenv("HOME")) {
		t.Fatalf("Cmd.Env, HOME and PATH must pass: %q %v", res.Output, err)
	}
}

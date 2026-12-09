package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/shell"
	"github.com/edunavata/torno/internal/ui/headless"
)

// needBwrap skips when the sandbox cannot run, except in CI, where it must.
func needBwrap(t *testing.T) {
	t.Helper()
	if err := shell.BwrapUsable(context.Background()); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("bwrap unusable in CI: %v", err)
		}
		t.Skipf("bwrap unusable: %v", err)
	}
}

// sandboxHome points HOME at an empty directory, so the tests read the
// defaults and not the config of the user running them.
func sandboxHome(t *testing.T) {
	t.Helper()
	setHome(t, t.TempDir())
}

// sandboxRun runs `torno sandbox -- argv...` and returns the exit code, stdout
// and stderr.
func sandboxRun(t *testing.T, argv ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr strings.Builder
	code := run(append([]string{"sandbox", "--"}, argv...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestSandboxPassesExitCode(t *testing.T) {
	needBwrap(t)
	sandboxHome(t)
	code, _, stderr := sandboxRun(t, "sh", "-c", "exit 7")
	if code != 7 {
		t.Fatalf("exit %d, want 7; stderr: %s", code, stderr)
	}
}

func TestSandboxWrites(t *testing.T) {
	needBwrap(t)
	sandboxHome(t)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(cwd, fmt.Sprintf("torno-sandbox-test-%d", os.Getpid()))
	outside := filepath.Join(filepath.Dir(cwd), fmt.Sprintf("torno-sandbox-test-%d", os.Getpid()))
	defer os.Remove(inside)

	if code, _, stderr := sandboxRun(t, "touch", inside); code != 0 {
		t.Fatalf("write in the working directory = %d, want 0; stderr: %s", code, stderr)
	}
	if _, err := os.Stat(inside); err != nil {
		t.Fatalf("file in the working directory was not created: %v", err)
	}
	if code, _, _ := sandboxRun(t, "touch", outside); code == 0 {
		t.Fatalf("write outside the working directory succeeded")
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatalf("%s was created on the host", outside)
	}
}

func TestSandboxNoNetwork(t *testing.T) {
	needBwrap(t)
	sandboxHome(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	cmd := "exec 3<>/dev/tcp/127.0.0.1/" + port
	code, out, _ := sandboxRun(t, "bash", "-c", cmd)
	if code == 0 {
		t.Fatalf("connected with the network off: out %q", out)
	}
}

func TestSandboxOffRefuses(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	path := filepath.Join(home, ".config", "torno", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("sandbox = \"off\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "ran")
	var stdout, stderr strings.Builder
	code := run([]string{"sandbox", "--", "touch", marker}, &stdout, &stderr)
	if code != headless.ExitError {
		t.Fatalf("exit %d, want 1; stderr: %s", code, stderr.String())
	}
	if !strings.HasPrefix(stderr.String(), "torno sandbox: ") {
		t.Errorf("stderr = %q, want a 'torno sandbox: <reason>' line", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the command ran with the sandbox off")
	}
}

func TestSandboxUsageErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no args", nil, `missing "--" before CMD`},
		{"no separator", []string{"make", "check"}, `missing "--" before CMD`},
		{"bare argument before the separator", []string{"make", "--", "check"}, `unexpected argument "make" before "--"`},
		{"no command", []string{"--"}, `missing CMD after "--"`},
		{"unknown long flag", []string{"--bogus", "--", "x"}, "unknown flag: --bogus"},
		{"unknown flag with a value", []string{"--bogus=1", "--", "x"}, "unknown flag: --bogus"},
		{"unknown short flag", []string{"-x", "--", "x"}, "unknown flag: -x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			got := run(append([]string{"sandbox"}, tt.args...), &stdout, &stderr)
			if got != headless.ExitUsage {
				t.Fatalf("exit %d, want 64; stderr: %s", got, stderr.String())
			}
			want := "torno sandbox: " + tt.want + "\nrun 'torno sandbox -h' for usage\n"
			if stderr.String() != want {
				t.Errorf("stderr = %q, want %q", stderr.String(), want)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
		})
	}
}

func TestSandboxHelp(t *testing.T) {
	for _, arg := range []string{"-h", "--help"} {
		t.Run(arg, func(t *testing.T) {
			var stdout, stderr strings.Builder
			if got := run([]string{"sandbox", arg}, &stdout, &stderr); got != headless.ExitOK {
				t.Fatalf("run(sandbox %s) = %d, want 0; stderr: %s", arg, got, stderr.String())
			}
			out := stdout.String()
			if !strings.Contains(out, "torno sandbox -- CMD [ARG...]") || !strings.Contains(out, "--") {
				t.Errorf("usage = %q", out)
			}
			if stderr.Len() != 0 {
				t.Errorf("stderr = %q, want empty", stderr.String())
			}
		})
	}
}

func TestSandboxArgvNotInterpreted(t *testing.T) {
	needBwrap(t)
	sandboxHome(t)
	marker := filepath.Join(t.TempDir(), "touched")
	arg := "a b; touch " + marker
	if code, out, stderr := sandboxRun(t, "printf", "%s", arg); code != 0 || out != arg {
		t.Fatalf("printf = %d, %q; want 0, %q; stderr: %s", code, out, arg, stderr)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the argument was shell-interpreted")
	}
}

func TestSandboxOutputNotTruncated(t *testing.T) {
	needBwrap(t)
	sandboxHome(t)
	code, out, stderr := sandboxRun(t, "bash", "-c", "yes 0123456789 | head -c 40000")
	if code != 0 {
		t.Fatalf("exit %d; stderr: %s", code, stderr)
	}
	if len(out) != 40000 {
		t.Errorf("stdout is %d bytes, want 40000 (shell.MaxOutput is %d)", len(out), shell.MaxOutput)
	}
}

// The deny rules of the effective config (here the project layer's) hold for
// the command too: a Read rule hides the file, an Edit rule makes it read-only,
// and a new file an Edit rule matches is removed with the one-line note (T285).
func TestSandboxHoldsTheDenyRules(t *testing.T) {
	needBwrap(t)
	sandboxHome(t)
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, ".torno", "config.toml"), "[permissions]\ndeny = [\"Read(.env)\", \"Edit(generated/**)\", \"Edit(locked.txt)\"]\n")
	writeTestFile(t, filepath.Join(dir, ".env"), "SECRET=1\n")
	writeTestFile(t, filepath.Join(dir, "locked.txt"), "orig\n")
	t.Chdir(dir)

	if code, out, _ := sandboxRun(t, "cat", ".env"); code == 0 || strings.Contains(out, "SECRET") {
		t.Errorf("cat .env = %d, %q: the Read rule did not hide it", code, out)
	}
	if code, _, _ := sandboxRun(t, "sed", "-i", "s/orig/x/", "locked.txt"); code == 0 {
		t.Error("sed -i on a path under an Edit rule succeeded")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "locked.txt")); string(b) != "orig\n" {
		t.Errorf("locked.txt = %q, want it intact", b)
	}
	code, _, stderr := sandboxRun(t, "sh", "-c", "mkdir generated && echo x > generated/new.go")
	if code != 0 || !strings.Contains(stderr, "protected or denied path created by this command and removed: generated/new.go") {
		t.Errorf("exit %d, stderr %q: want the note about generated/new.go", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "generated", "new.go")); err == nil {
		t.Error("generated/new.go was left on the host")
	}
}

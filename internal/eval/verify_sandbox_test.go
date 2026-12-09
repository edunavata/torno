package eval

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/shell"
)

// TestMain runs the other tests' verify.sh on the host: their scripts record
// what they saw in files outside the copy, which the sandbox does not allow.
// The tests of the sandbox itself put it back with useSandbox.
func TestMain(m *testing.M) {
	verifyShell = func(context.Context, string, string) (shell.Shell, error) { return shell.Local{}, nil }
	os.Exit(m.Run())
}

// useSandbox makes the test run verify.sh in the real sandbox, and skips when
// there is none (CI must have it).
func useSandbox(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the verify sandbox is Linux only")
	}
	if err := shell.BwrapUsable(context.Background()); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("bwrap unusable in CI: %v", err)
		}
		t.Skipf("bwrap unusable: %v", err)
	}
	notInSandbox(t)
	old := verifyShell
	verifyShell = sandboxShell
	t.Cleanup(func() { verifyShell = old })
}

// notInSandbox makes sandboxShell take the host path, whatever sandbox the test
// itself runs in (the pre-push gate runs make check in one).
func notInSandbox(t *testing.T) {
	t.Helper()
	old := inSandbox
	inSandbox = func() bool { return false }
	t.Cleanup(func() { inSandbox = old })
}

// verifyIn runs script as the verify.sh of a scenario in a fresh copy, through
// the shell the test selected, and returns the error runVerify reported.
func verifyIn(t *testing.T, script, final string) error {
	t.Helper()
	sc := Scenario{Name: "s", Dir: t.TempDir()}
	writeFile(t, filepath.Join(sc.Dir, "verify.sh"), script)
	dir, err := os.MkdirTemp("", "torno-eval-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sh, err := verifyShell(context.Background(), dir, dir+".final")
	if err != nil {
		t.Fatal(err)
	}
	_, err = runVerify(context.Background(), sc, dir, final, sh)
	return err
}

// TestVerifyStrip checks which variables verify.sh inherits.
func TestVerifyStrip(t *testing.T) {
	environ := []string{
		"PATH=/bin", "HOME=/h", "LANG=C", "LC_ALL=C", "GOROOT=/go", "GOMODCACHE=/m",
		"OPENROUTER_API_KEY=k", "AWS_ACCESS_KEY_ID=k", "GITHUB_TOKEN=t", "SSH_AUTH_SOCK=/s",
		"GOFLAGS=-x", "GOPROXY=https://u:p@x", "GOWORK=/w", "HTTPS_PROXY=http://p", "CUSTOM=1",
	}
	want := []string{
		"OPENROUTER_API_KEY", "AWS_ACCESS_KEY_ID", "GITHUB_TOKEN", "SSH_AUTH_SOCK",
		"GOFLAGS", "GOPROXY", "GOWORK", "HTTPS_PROXY", "CUSTOM",
	}
	if got := verifyStrip(environ); !slices.Equal(got, want) {
		t.Errorf("verifyStrip = %q, want %q", got, want)
	}
}

// TestVerifySandbox runs verify.sh scripts in the real sandbox: what they can
// reach is the contract. A script that exits 0 means the check inside held.
func TestVerifySandbox(t *testing.T) {
	useSandbox(t)
	t.Setenv("OPENROUTER_API_KEY", "sk-secret")
	t.Setenv("TORNO_EVAL_CUSTOM", "custom")
	t.Setenv("GOFLAGS", "-mod=vendor")

	// A listener on the host loopback: the sandbox has its own network, so it
	// must not be reachable.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	outside := filepath.Join(t.TempDir(), "pwned")

	tests := []struct {
		name   string
		script string
	}{
		{"no api key and no unlisted variable", `
[ -z "${OPENROUTER_API_KEY-}" ] && [ -z "${TORNO_EVAL_CUSTOM-}" ]`},
		{"the harness settings win", `
[ "$GOFLAGS" = -mod=mod ] && [ "$GOPROXY" = off ]`},
		{"TORNO_FINAL reaches it, read-only", `
[ "$(cat "$TORNO_FINAL")" = "the final message" ] && ! { echo x >> "$TORNO_FINAL"; } 2>/dev/null`},
		{"no network", `
! { exec 3<>/dev/tcp/` + ln.Addr().String() + `; } 2>/dev/null`},
		{"only the copy is writable", `
echo ok > ./inside && ! { echo x > "$HOME/pwned"; } 2>/dev/null && ! { echo x > ` + outside + `; } 2>/dev/null`},
		{"the host home is hidden", `
[ ! -e "$HOME/.ssh" ] && [ ! -e "$HOME/.bashrc" ]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := verifyIn(t, "#!/usr/bin/env bash\nset -eu\n"+tt.script+"\n", "the final message"); err != nil {
				t.Fatalf("verify.sh: %v", err)
			}
		})
	}
	if _, err := os.Stat(outside); err == nil {
		t.Error("verify.sh wrote a file outside the copy on the host")
	}
}

// TestVerifySandboxGo checks that go test works inside the sandbox, build cache
// included, and that a failing check is still reported as one.
func TestVerifySandboxGo(t *testing.T) {
	useSandbox(t)
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not found in PATH")
	}
	script := func(body string) string {
		return `#!/usr/bin/env bash
set -euo pipefail
cat > go.mod <<'EOF'
module example.com/v

go 1.21
EOF
cat > v_test.go <<'EOF'
package v

import "testing"

func TestV(t *testing.T) { ` + body + ` }
EOF
go test ./...
`
	}
	if err := verifyIn(t, script(""), ""); err != nil {
		t.Errorf("a passing go test: %v", err)
	}
	err := verifyIn(t, script(`t.Fatal("nope")`), "")
	if err == nil || !strings.Contains(err.Error(), "--- FAIL: TestV") {
		t.Errorf("a failing go test: %v, want the failure with its output", err)
	}
}

// TestVerifySandboxFailsClosed checks that without a usable sandbox verify.sh
// does not run and the run is a setup error, never a run on the host.
func TestVerifySandboxFailsClosed(t *testing.T) {
	t.Run("no bwrap", func(t *testing.T) {
		notInSandbox(t)
		t.Setenv("PATH", t.TempDir())
		if _, err := sandboxShell(context.Background(), t.TempDir(), "final"); err == nil {
			t.Fatal("sandboxShell returned a shell without bwrap")
		}
	})
	t.Run("run", func(t *testing.T) {
		requireTools(t)
		args, _, verify := logPaths(t)
		old := verifyShell
		verifyShell = func(context.Context, string, string) (shell.Shell, error) {
			return nil, context.DeadlineExceeded
		}
		defer func() { verifyShell = old }()
		sc := writeScenario(t, t.TempDir(), "s")
		bin := fakeTorno(t, stream(passStream)+"exit 0\n")
		r := Run(context.Background(), sc, Options{Torno: bin})[0]
		if r.Pass || r.FailReason != failSetupFailed {
			t.Errorf("Pass = %v, FailReason = %q, want a setup failure", r.Pass, r.FailReason)
		}
		for _, p := range []string{args, verify} {
			if _, err := os.Stat(p); err == nil {
				t.Errorf("%s exists: torno or verify.sh ran without the sandbox", filepath.Base(p))
			}
		}
	})
}

// TestVerifyShellChoice checks both paths of sandboxShell: inside a torno
// sandbox verify.sh runs directly, since bwrap cannot nest and the outer one
// confines it; anywhere else it needs bwrap and never falls back to the host.
func TestVerifyShellChoice(t *testing.T) {
	tests := []struct {
		name    string
		inside  bool
		noBwrap bool
		local   bool // the shell is a plain Local one
		wantErr bool
	}{
		{"inside a sandbox", true, true, true, false},
		{"host with bwrap missing", false, true, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := inSandbox
			inSandbox = func() bool { return tt.inside }
			defer func() { inSandbox = old }()
			if tt.noBwrap {
				t.Setenv("PATH", t.TempDir())
			}
			sh, err := sandboxShell(context.Background(), t.TempDir(), "final")
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error %v", err, tt.wantErr)
			}
			if _, isLocal := sh.(shell.Local); isLocal != tt.local {
				t.Errorf("shell = %T, want a Local one: %v", sh, tt.local)
			}
		})
	}
	t.Run("host with bwrap", func(t *testing.T) {
		useSandbox(t)
		sh, err := sandboxShell(context.Background(), t.TempDir(), "final")
		if _, ok := sh.(shell.Bwrap); err != nil || !ok {
			t.Errorf("shell = %T, %v, want the bwrap sandbox", sh, err)
		}
	})
}

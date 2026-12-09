package eval

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/edunavata/torno/internal/shell"
)

// verifyShell returns the shell verify.sh runs in for the copy dir, with final
// the file holding the run's final message. verify.sh runs the code the model
// wrote (go test), so it never runs on the host: this is the bubblewrap sandbox
// of the bash tool, with no network. A variable so the tests, whose scripts
// write outside the copy, can run them on the host.
var verifyShell = sandboxShell

// inSandbox is shell.InSandbox, a variable so a test can take either path.
var inSandbox = shell.InSandbox

// sandboxShell is the bubblewrap sandbox for one verify.sh run: dir is the only
// writable directory, there is no network, final is readable, and only the
// variables verifyKeep names reach the script. It fails closed: an unusable
// sandbox is an error, never a run on the host.
func sandboxShell(ctx context.Context, dir, final string) (shell.Shell, error) {
	// Already inside a torno sandbox (the gate runs torno-eval in one): bwrap
	// cannot nest, and the script is confined by the outer one, which has the
	// same limits. Never reached on the host: see shell.InSandbox.
	if inSandbox() {
		return shell.Local{Strip: verifyStrip(os.Environ())}, nil
	}
	if err := shell.BwrapUsable(ctx); err != nil {
		return nil, fmt.Errorf("verify.sh runs in the bash sandbox, which is unavailable (install bubblewrap): %w", err)
	}
	if err := shell.CheckRoot(dir); err != nil {
		return nil, fmt.Errorf("verify.sh sandbox: %w", err)
	}
	goDirs := shell.GoDirs(ctx)
	b := shell.Bwrap{
		Strip:    verifyStrip(os.Environ()),
		Root:     dir,
		ReadDirs: append(append([]string(nil), goDirs...), final),
	}
	if len(goDirs) > 0 {
		// GoDirs returns GOROOT first: the sandbox runs its go, as torno does.
		if s, ok := any(&b).(interface{ SetGoRoot(string) }); ok {
			s.SetGoRoot(goDirs[0])
		}
	}
	return b, nil
}

// verifyKeep names the variables verify.sh inherits, besides LC_*: what a shell
// and the Go tool need. Every other one, an API key or whatever else the
// harness was started with, is stripped.
var verifyKeep = []string{
	"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TERM", "TZ", "TMPDIR", "LANG", "LANGUAGE",
	"GOROOT", "GOPATH", "GOMODCACHE", "GOTOOLCHAIN",
}

// verifyStrip returns the names in environ (KEY=VALUE entries) that verify.sh
// must not inherit: all but verifyKeep.
func verifyStrip(environ []string) []string {
	var names []string
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(name, "LC_") && !slices.Contains(verifyKeep, name) {
			names = append(names, name)
		}
	}
	return names
}

//go:build linux

package shell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// protectedPaths are re-bound read-only inside the root. Same list as
// permission.protectedSegments (internal/permission/permission.go); keep in sync.
var protectedPaths = []string{".git", ".torno", ".claude", "AGENTS.md", "CLAUDE.md", ".envrc", ".github/workflows", ".vscode"}

// goCache is where the Go build cache lives inside the sandbox: the host one is read-only there.
const goCache = "/tmp/torno-go-build"

// Bwrap runs commands like Local, inside a bubblewrap sandbox: the file system
// is read-only except Root and /tmp, protected paths under Root stay read-only,
// and there is no network unless Network is set.
type Bwrap struct {
	Strip   []string // as Local.Strip
	Root    string   // writable directory, normally the working directory
	Network bool
}

// Run is Local.Run with the command wrapped in bwrap.
func (b Bwrap) Run(ctx context.Context, c Cmd) (Result, error) {
	root, err := filepath.EvalSymlinks(b.Root)
	if err != nil {
		return Result{}, fmt.Errorf("resolve sandbox root: %w", err)
	}
	dir := c.Dir
	if dir == "" {
		dir = root
	} else if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return Result{}, fmt.Errorf("resolve working directory: %w", err)
	}
	args := []string{"--die-with-parent", "--new-session", "--unshare-all"}
	if b.Network {
		args = append(args, "--share-net")
	}
	args = append(args, "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--bind", "/tmp", "/tmp", "--bind", root, root)
	for _, p := range protectedPaths {
		p = filepath.Join(root, p)
		if _, err := os.Lstat(p); err == nil {
			args = append(args, "--ro-bind", p, p)
		}
	}
	args = append(args, "--chdir", dir, "--", "bash", "-c", c.Command)
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	// Runs through Local (bash -c "exec bwrap ..."), so the process group,
	// timeout, output cap and env handling stay in one place.
	c.Command = "exec bwrap " + strings.Join(quoted, " ")
	c.Env = append([]string{"GOCACHE=" + goCache}, c.Env...)
	return Local{Strip: b.Strip}.Run(ctx, c)
}

// BwrapUsable reports whether bwrap can run the sandbox here.
func BwrapUsable(ctx context.Context) error {
	path, err := exec.LookPath("bwrap")
	if err != nil {
		return errors.New("bwrap (bubblewrap) not found in PATH")
	}
	out, err := exec.CommandContext(ctx, path, "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--unshare-all", "--new-session", "--", "true").CombinedOutput()
	if err != nil {
		return fmt.Errorf("bwrap cannot create the sandbox (user namespaces restricted?): %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

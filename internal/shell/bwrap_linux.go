//go:build linux

package shell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// protectedPaths are re-bound read-only inside the root. Same list as
// permission.protectedSegments (internal/permission/permission.go); keep in sync.
var protectedPaths = []string{".git", ".torno", ".claude", "AGENTS.md", "CLAUDE.md", ".envrc", ".github/workflows", ".vscode"}

// goCache is where the Go build cache lives inside the sandbox: the host one is read-only there.
const goCache = "/tmp/torno-go-build"

// Bwrap runs commands like Local, inside a bubblewrap sandbox: the file system
// is read-only except Root and /tmp, $HOME is an empty read-only tmpfs except
// Root, the ReadDirs, the Go directories and the git directories of a worktree,
// protected paths under Root stay read-only, and there is no network unless
// Network is set.
type Bwrap struct {
	Strip    []string // as Local.Strip
	Root     string   // writable directory, normally the working directory
	Network  bool
	ReadDirs []string // absolute directories that stay readable (read-only) when $HOME is hidden
	GoRoot   string   // resolved GOROOT: its bin directory comes first in PATH
}

// SetGoRoot sets the Go toolchain root whose bin directory must come first in
// PATH inside the sandbox. It lets a caller hand the resolved GOROOT over
// without naming a field that only this sandbox has.
func (b *Bwrap) SetGoRoot(root string) { b.GoRoot = root }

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
	home, err := bwrapHome()
	if err != nil {
		return Result{}, err
	}
	args := []string{"--die-with-parent", "--new-session", "--unshare-all"}
	if b.Network {
		args = append(args, "--share-net")
	}
	// The sandbox runs with GOTOOLCHAIN=local, so the go it finds must be the
	// toolchain GOROOT names: the host one may be a stub that refuses a go.mod
	// asking for a newer toolchain.
	hostPath := os.Getenv("PATH")
	path := goBinPath(b.GoRoot, hostPath)
	if path == "" {
		path = hostPath
	}
	fs, err := bwrapArgs(home, root, path, b.ReadDirs)
	if err != nil {
		return Result{}, err
	}
	args = append(args, fs...)
	args = append(args, "--chdir", dir, "--", "bash", "-c", c.Command)
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	// Runs through Local (bash -c "exec bwrap ..."), so the process group,
	// timeout, output cap and env handling stay in one place.
	c.Command = "exec bwrap " + strings.Join(quoted, " ")
	c.Env = append([]string{"GOCACHE=" + goCache}, c.Env...)
	if path != hostPath {
		c.Env = append(c.Env, "PATH="+path)
	}
	return Local{Strip: b.Strip}.Run(ctx, c)
}

// goBinPath returns path with the bin directory of goRoot prepended, so the
// sandbox runs the toolchain GOROOT names and not a go binary found earlier in
// the inherited PATH. It returns "" when goRoot is empty, has no bin directory,
// or that directory is already first.
func goBinPath(goRoot, path string) string {
	if goRoot == "" {
		return ""
	}
	bin := filepath.Join(goRoot, "bin")
	if fi, err := os.Stat(bin); err != nil || !fi.IsDir() {
		return ""
	}
	if first, _, _ := strings.Cut(path, string(filepath.ListSeparator)); first == bin {
		return ""
	}
	if path == "" {
		return bin
	}
	return bin + string(filepath.ListSeparator) + path
}

// bwrapHome returns the resolved $HOME the sandbox masks with a tmpfs, or ""
// when it does not exist (the mask and the extra directories are skipped then).
// An empty, relative or "/" home is an error: without a home to hide the
// sandbox does not run and the user must set sandbox = "off".
func bwrapHome() (string, error) {
	h, err := os.UserHomeDir()
	if err != nil || h == "" || !filepath.IsAbs(h) || filepath.Clean(h) == string(filepath.Separator) {
		return "", errors.New(`no usable home directory for the bash sandbox; set sandbox = "off" in ~/.config/torno/config.toml to run unsandboxed`)
	}
	real, err := filepath.EvalSymlinks(h)
	if err != nil {
		return "", nil // does not exist: skip the mask and the extra directories
	}
	return real, nil
}

// bwrapArgs returns the file system arguments of the sandbox: the whole host
// read-only, /dev and /proc, /tmp writable, and, when home is a usable
// directory, an empty read-only tmpfs over home with root, the extra
// read-only directories and the protected paths re-exposed. home is the
// resolved $HOME ("" disables the mask), root the resolved writable root,
// path the PATH value and readDirs the extra read-only directories.
func bwrapArgs(home, root, path string, readDirs []string) ([]string, error) {
	args := []string{"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--bind", "/tmp", "/tmp"}
	mask := home != "" && home != root
	if mask {
		if fi, err := os.Lstat(home); err != nil || !fi.IsDir() {
			mask = false
		}
	}
	if mask {
		args = append(args, "--tmpfs", home)
		binds, err := extraDirs(home, root, path, readDirs)
		if err != nil {
			return nil, err
		}
		for _, b := range binds {
			args = append(args, "--ro-bind", b.src, b.dest)
		}
	}
	args = append(args, "--bind", root, root)
	for _, p := range protectedPaths {
		p = filepath.Join(root, p)
		if _, err := os.Lstat(p); err == nil {
			args = append(args, "--ro-bind", p, p)
		}
	}
	if mask {
		// Last: bwrap creates the mount points of the binds above inside the
		// tmpfs, which must stay writable until then.
		args = append(args, "--remount-ro", home)
	}
	return args, nil
}

// bind is one read-only bind mount: src mounted at dest.
type bind struct {
	src  string
	dest string
}

// extraDirs returns the read-only binds that re-expose part of a masked home:
// the readDirs, the PATH entries and the git directories of root, resolved,
// deduplicated and sorted, keeping only the entries under home and outside
// root (the others are already visible or already writable).
func extraDirs(home, root, path string, readDirs []string) ([]bind, error) {
	var entries []string
	for _, d := range readDirs {
		if !filepath.IsAbs(d) {
			return nil, fmt.Errorf("bwrap read directory %q is not absolute", d)
		}
		entries = append(entries, d)
	}
	entries = append(entries, filepath.SplitList(path)...)
	entries = append(entries, gitDirs(root)...)

	seen := make(map[string]bool)
	var out []bind
	for _, e := range entries {
		if e == "" || !filepath.IsAbs(e) {
			continue
		}
		dest := filepath.Clean(e)
		src, err := filepath.EvalSymlinks(dest)
		if err != nil {
			continue
		}
		if !within(home, src) || src == home || within(root, src) {
			continue
		}
		key := src + "\x00" + dest
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, bind{src: src, dest: dest})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].dest < out[j].dest })
	return out, nil
}

// gitDirs returns the git directory root is a worktree of, and its common
// directory when it has one: reading a worktree needs both. root/.git must be
// the regular file a worktree has; a normal repository returns nothing.
func gitDirs(root string) []string {
	data, err := os.ReadFile(filepath.Join(root, ".git"))
	if err != nil {
		return nil
	}
	line := strings.TrimSpace(string(data))
	if !strings.HasPrefix(line, "gitdir:") {
		return nil
	}
	p := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
	if p == "" {
		return nil
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	if _, err := os.Stat(p); err != nil {
		return nil
	}
	dirs := []string{p}
	if data, err := os.ReadFile(filepath.Join(p, "commondir")); err == nil {
		if c := strings.TrimSpace(string(data)); c != "" {
			if !filepath.IsAbs(c) {
				c = filepath.Join(p, c)
			}
			dirs = append(dirs, c)
		}
	}
	return dirs
}

// within reports whether path is inside root: a filepath.Rel that does not
// start with "..", never a string prefix.
func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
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

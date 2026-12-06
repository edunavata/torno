package permission

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ResolveReadDir returns dir as the absolute, symlink-free path an --add-dir
// value stands for. A leading "~" or "~/" is the home directory.
func ResolveReadDir(dir string) (string, error) {
	switch {
	case dir == "~":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", errors.New("no such directory")
		}
		dir = home
	case strings.HasPrefix(dir, "~/"):
		home, err := os.UserHomeDir()
		if err != nil {
			return "", errors.New("no such directory")
		}
		dir = filepath.Join(home, dir[2:])
	case strings.HasPrefix(dir, "~"): // ~user is not expanded
		return "", errors.New("no such directory")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", errors.New("no such directory")
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", errors.New("no such directory")
	}
	fi, err := os.Stat(real)
	if err != nil {
		return "", errors.New("no such directory")
	}
	if !fi.IsDir() {
		return "", errors.New("not a directory")
	}
	if filepath.Clean(real) == string(filepath.Separator) {
		return "", errors.New("the filesystem root is not allowed")
	}
	return real, nil
}

// AddReadDirs lets the read tools and read-only bash commands read under each
// dir. It resolves every dir with ResolveReadDir; any error leaves the
// Checker unchanged.
func (c *Checker) AddReadDirs(dirs ...string) error {
	resolved := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		r, err := ResolveReadDir(dir)
		if err != nil {
			return err
		}
		resolved = append(resolved, r)
	}
	c.readDirs = append(c.readDirs, resolved...)
	return nil
}

// within reports whether path is inside root: a filepath.Rel that does not
// start with "..", never a string prefix (so /tmp/a does not cover /tmp/ab).
func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// readDirFor returns the --add-dir root that covers p, if any. p is resolved
// first, so a link that leads out of the directory is not covered by it.
func (c *Checker) readDirFor(p string) (string, bool) {
	real := realPath(p, 0)
	for _, dir := range c.readDirs {
		if within(dir, real) {
			return dir, true
		}
	}
	return "", false
}

// readDirRead reports whether a call of a read tool on path is allowed by an
// --add-dir: only read, glob and grep, only when the tool is read-only, and
// only for a path inside the directory.
func (c *Checker) readDirRead(name string, readOnly bool, path string) (string, bool) {
	if !readOnly || !isReadDirTool(name) {
		return "", false
	}
	return c.readDirFor(path)
}

// isReadDirTool reports whether name is one of the tools --add-dir extends.
func isReadDirTool(name string) bool {
	return strings.EqualFold(name, "read") || strings.EqualFold(name, "glob") || strings.EqualFold(name, "grep")
}

// protectedBelow reports whether path, inside dir, holds a protected segment
// relative to dir.
func protectedBelow(dir, path string) bool {
	if !within(dir, path) {
		return false
	}
	_, protected := relTo(dir, path)
	return protected
}

// outside decides a call whose resolved path is outside the working directory:
// a read, glob or grep inside an --add-dir is allowed, a protected segment below
// that directory asks, and everything else asks as today.
func (c *Checker) outside(name string, readOnly bool, path string) Decision {
	if dir, ok := c.readDirRead(name, readOnly, path); ok {
		if protectedBelow(dir, path) {
			return Decision{Kind: Ask, Reason: reasonProtectedAddDir}
		}
		return Decision{Kind: Allow, Reason: "read-only (--add-dir " + dir + ")"}
	}
	return Decision{Kind: Ask, Reason: "path is outside the working directory"}
}

// addDirReadOnly keeps the allow of a read-only bash command and says that an
// --add-dir is what lets it read outside the working directory.
func addDirReadOnly(d Decision, dir string) Decision {
	if d.Kind == Allow && d.Reason == "read-only" {
		d.Reason = "read-only (--add-dir " + dir + ")"
	}
	return d
}

// reasonProtectedAddDir is why --add-dir does not cover a path: the write tools
// and the file operations of bash may change a protected segment.
const reasonProtectedAddDir = "protected path under --add-dir"

// reasonGitGo is why a git or go command touching an --add-dir asks: both run
// configuration found in the tree they read (for example git core.fsmonitor).
const reasonGitGo = "git and go do not run in --add-dir paths"

// reasonFollow is why a command that follows symlinks asks when it touches an
// --add-dir: the link can lead to a file the permission check never saw.
const reasonFollow = "follows symlinks under --add-dir"

// gitGoAddDir turns an allow of a git or go subcommand into an ask when one of
// its arguments, its -C value, or a cd base is inside an --add-dir. Bypass is
// unchanged: it is a container opt-in, not a permission granted by the flag.
func (c *Checker) gitGoAddDir(d Decision, s subcommand, bases []string) Decision {
	if c.mode == ModeBypass || d.Kind != Allow {
		return d
	}
	name := stateChangingCommand(s)
	if name != "git" && name != "go" {
		return d
	}
	if c.touchesAddDir(s, bases) || c.attachedDashC(s.args, bases) {
		return Decision{Kind: Ask, Reason: reasonGitGo}
	}
	return d
}

// attachedDashC reports whether a -C value attached to the option (-C/add) is
// inside an --add-dir.
func (c *Checker) attachedDashC(args, bases []string) bool {
	home, _ := os.UserHomeDir()
	for _, a := range args {
		if len(a) <= 2 || !strings.HasPrefix(a, "-C") {
			continue
		}
		for _, base := range bases {
			p, ok, _ := c.resolveArgPath(a[2:], home, base)
			if !ok {
				continue
			}
			if _, in := c.readDirFor(p); in {
				return true
			}
		}
	}
	return false
}

// touchesAddDir reports whether a subcommand names, or is run from, a path
// inside an --add-dir. Flags and dynamic words name nothing we can resolve.
func (c *Checker) touchesAddDir(s subcommand, bases []string) bool {
	for _, base := range bases {
		if _, ok := c.readDirFor(base); ok {
			return true
		}
	}
	home, _ := os.UserHomeDir()
	for _, a := range s.args {
		value, ok := pathWord(a)
		if !ok {
			continue
		}
		for _, base := range bases {
			p, ok, _ := c.resolveArgPath(value, home, base)
			if !ok {
				continue
			}
			if _, in := c.readDirFor(p); in {
				return true
			}
		}
	}
	return false
}

// pathWord returns the word of an argument that may name a path: a plain word,
// or the value of a --option=value; flags without a value and dynamic words do
// not.
func pathWord(a string) (string, bool) {
	if a == "" || a == dynamic {
		return "", false
	}
	if strings.HasPrefix(a, "--") {
		_, value, ok := strings.Cut(a, "=")
		return value, ok && value != ""
	}
	if strings.HasPrefix(a, "-") {
		return "", false
	}
	return a, true
}

// followsSymlinks reports whether a subcommand asks a read-only command to
// follow the links it meets: grep -R, rg -L/--follow, find -L/-H/-follow,
// diff -r/-R/--recursive, tree -l.
func followsSymlinks(s subcommand) bool {
	var letters string
	var longs []string
	switch stateChangingCommand(s) {
	case "grep":
		letters, longs = "R", []string{"--dereference-recursive"}
	case "rg":
		letters, longs = "L", []string{"--follow"}
	case "find":
		letters, longs = "LH", []string{"-follow"}
	case "diff":
		letters, longs = "rR", []string{"--recursive"}
	case "tree":
		letters = "l"
	default:
		return false
	}
	for _, a := range s.args {
		switch {
		case a == "--":
			return false
		case strings.HasPrefix(a, "--"):
			if slicesContains(longs, a) {
				return true
			}
		case strings.HasPrefix(a, "-") && len(a) > 1:
			if slicesContains(longs, a) || strings.ContainsAny(a[1:], letters) {
				return true
			}
		}
	}
	return false
}

func slicesContains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

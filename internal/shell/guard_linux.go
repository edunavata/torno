//go:build linux

package shell

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/edunavata/torno/internal/protect"
)

// The guard extends the protection of protected.go to any depth and to the deny
// rules of the config. Before a command it scans the root once and mounts over
// what must not change: a protected path below the root, and a path an Edit or
// Write deny rule matches, is bound read-only; a path a Read deny rule matches
// is hidden (an empty file or an empty directory in its place). After the
// command it scans again and removes what the command created that the sandbox
// could not bind because it did not exist: a protected name anywhere, a path an
// Edit or Write rule matches. What was bound cannot have changed, so nothing is
// ever restored. The scan never goes below a symlink, and everything done to
// the host files afterwards goes through the os.Root of the working directory
// and walk, like removeCreated.

// maxGuardMounts bounds the mounts the guard asks for. Above it a call fails
// before it runs: every mount costs the sandbox setup time and an argument of
// the bwrap command, and a tree with that many protected or denied files is
// better served by narrowing the rule. A directory a rule covers whole (a
// pattern that ends in a wildcard) is one mount, however many files it holds.
const maxGuardMounts = 256

// guard is what the scan before a command found, for the sweep after it.
type guard struct {
	args   []string          // bwrap arguments: the read-only binds, then the masks
	before map[string]fileID // protected and Edit-denied entries that existed, by slash-separated relative path
	links  map[string]string // the target of those that were symlinks
	ids    map[fileID]string // the same by identity, to tell a moved entry from a new one
	skip   map[string]bool   // directories the sweep does not enter: bound or hidden, nothing in them can change
	blind  map[string]bool   // directories the scan could not read
	denies PathDenies
}

// protectedName reports whether rel (slash-separated, relative to the root) ends
// in a protected name, at any depth.
func protectedName(rel string) bool {
	return slices.ContainsFunc(protect.Paths, func(p string) bool { return rel == p || strings.HasSuffix(rel, "/"+p) })
}

type scanner struct {
	ctx     context.Context
	root    string
	r       *os.Root
	denies  PathDenies
	guarded bool // protected names and Edit/Write rules apply: the root is writable
	g       *guard
	ro      []string // absolute paths bound read-only
	hidden  []mount  // absolute paths hidden
}

// mount is one path the guard hides.
type mount struct {
	path string
	dir  bool
}

// scanGuard scans root once and returns the mounts for the command about to run.
// With readOnlyRoot nothing can be created or changed, so only the Read rules
// matter and, with none, nothing is scanned.
func scanGuard(ctx context.Context, root string, denies PathDenies, readOnlyRoot bool) (*guard, error) {
	if denies == nil {
		denies = noDenies{}
	}
	g := &guard{denies: denies, before: map[string]fileID{}, links: map[string]string{}, ids: map[fileID]string{}, skip: map[string]bool{}, blind: map[string]bool{}}
	if readOnlyRoot && !denies.HasRead() {
		return g, nil
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("open root to scan for protected and denied paths: %w", err)
	}
	defer r.Close()
	s := &scanner{ctx: ctx, root: root, r: r, denies: denies, guarded: !readOnlyRoot, g: g}
	onlyRead := false
	if s.guarded && denies.WriteWhole(root) {
		s.ro = append(s.ro, root) // an Edit rule with no pattern: the whole root
		g.skip[""] = true
		onlyRead = true
	}
	if err := s.dir("", onlyRead); err != nil {
		return nil, err
	}
	return g, s.finish()
}

// readDir lists the directory rel of the root (the root itself for "") without
// sorting it. The os.Root keeps the listing inside the root.
func readDir(r *os.Root, rel string) ([]fs.DirEntry, error) {
	if rel == "" {
		rel = "."
	}
	f, err := r.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

// dir scans the directory rel. In onlyRead mode it sits inside something already
// read-only and looks for Read rules alone.
func (s *scanner) dir(rel string, onlyRead bool) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	entries, err := readDir(s.r, rel)
	if err != nil {
		s.g.blind[rel] = true // the sandbox could not write there either
		return nil
	}
	for _, e := range entries {
		name := e.Name()
		if rel != "" {
			name = rel + "/" + name
		}
		if err := s.entry(name, e, onlyRead); err != nil {
			return err
		}
	}
	return nil
}

func (s *scanner) entry(name string, e fs.DirEntry, onlyRead bool) error {
	abs := s.root + "/" + name
	link := e.Type()&fs.ModeSymlink != 0
	isDir := e.IsDir()
	read := s.denies.Read(abs)
	guard := s.guarded && !onlyRead && (protectedName(name) || s.denies.Write(abs))
	if guard {
		if fi, err := e.Info(); err == nil {
			s.g.before[name] = idOf(fi)
			s.g.ids[idOf(fi)] = name
			if link {
				if t, err := os.Readlink(abs); err == nil {
					s.g.links[name] = t
				}
			}
		}
	}
	bind := func(isDirBound bool) {
		if link {
			s.bindTarget(abs, read)
			return
		}
		if read {
			s.hidden = append(s.hidden, mount{abs, isDirBound})
		} else if !slices.Contains(protect.Paths, name) { // the root's own protected paths are bound by bwrapArgs
			s.ro = append(s.ro, abs)
		}
		if isDirBound {
			s.g.skip[name] = true
		}
	}
	switch {
	case read || guard:
		bind(isDir)
		if isDir && !read && s.denies.ReadBelow(abs) {
			return s.dir(name, true) // a Read rule may reach into the bound directory
		}
	case !isDir:
	case s.denies.ReadWhole(abs):
		read = true
		bind(true)
	case !onlyRead && s.guarded && s.denies.WriteWhole(abs):
		bind(true)
		if s.denies.ReadBelow(abs) {
			return s.dir(name, true)
		}
	default:
		return s.dir(name, onlyRead)
	}
	return nil
}

// bindTarget handles a symlink the rules name: a mount over the link itself
// would land on its target, so the target is what gets bound or hidden, when it
// is inside the root. A link that leads elsewhere, or nowhere, is left: outside
// the root the file system is read-only, and the Read rule cannot hide it.
func (s *scanner) bindTarget(abs string, read bool) {
	t, err := filepath.EvalSymlinks(abs)
	if err != nil || !within(s.root, t) || t == s.root {
		return
	}
	fi, err := os.Stat(t)
	if err != nil {
		return
	}
	switch {
	case read:
		s.hidden = append(s.hidden, mount{t, fi.IsDir()})
	default:
		s.ro = append(s.ro, t)
	}
}

// finish orders the mounts, drops what lies below another mount of its kind and
// enforces the bound.
func (s *scanner) finish() error {
	s.ro = outermost(s.ro)
	paths := make([]string, len(s.hidden))
	for i, m := range s.hidden {
		paths[i] = m.path
	}
	dirOf := map[string]bool{}
	for _, m := range s.hidden {
		dirOf[m.path] = m.dir
	}
	paths = outermost(paths)
	if n := len(s.ro) + len(paths); n > maxGuardMounts {
		return fmt.Errorf("bash sandbox: %d protected or denied paths below the working directory need a mount each, over the limit of %d: "+
			"narrow the deny rule, or move the protected files out of the tree", n, maxGuardMounts)
	}
	for _, p := range s.ro {
		s.g.args = append(s.g.args, "--ro-bind", p, p)
	}
	for _, p := range paths {
		if dirOf[p] {
			s.g.args = append(s.g.args, "--tmpfs", p, "--remount-ro", p)
		} else {
			s.g.args = append(s.g.args, "--ro-bind", "/dev/null", p)
		}
	}
	return nil
}

// outermost sorts paths, removes duplicates and any path below another one.
func outermost(paths []string) []string {
	sort.Strings(paths)
	var out []string
	for _, p := range paths {
		if len(out) > 0 && (p == out[len(out)-1] || strings.HasPrefix(p, out[len(out)-1]+"/")) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// sweep scans the root after the command and removes what it created that the
// sandbox could not bind: a protected name, or a path an Edit or Write rule
// matches, that was not there before. One that is there under another path with
// the identity of an entry from before was moved, with an ancestor, by the
// command: it is the user's, so it is left and reported. Root-level protected
// paths are removeCreated's. The result is in the form of Result.Removed.
func (g *guard) sweep(root string, readOnlyRoot bool) []string {
	if readOnlyRoot || g.skip[""] {
		return nil
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		slog.Error("open root to sweep protected and denied paths created by a sandboxed command", "root", root, "err", err)
		return []string{fmt.Sprintf("%s (could not be checked: %v)", filepath.Base(root), err)}
	}
	defer r.Close()
	var out []string
	// It runs however the command ended, a cancel or a timeout included, so it
	// never looks at the context.
	var visit func(rel string)
	visit = func(rel string) {
		entries, err := readDir(r, rel)
		if err != nil && chmodDir(r, rel) { // the command took the permission away from a directory it could read
			entries, err = readDir(r, rel)
		}
		if err != nil {
			out = append(out, fmt.Sprintf("%s (could not be checked: %v)", rel, err))
			return
		}
		for _, e := range entries {
			name := e.Name()
			if rel != "" {
				name = rel + "/" + name
			}
			switch {
			case slices.Contains(protect.Paths, name): // removeCreated's
			case protectedName(name) || g.denies.Write(root+"/"+name):
				out = append(out, g.settle(r, name, e)...)
			case e.IsDir() && !g.skip[name] && !g.blind[name]:
				visit(name)
			}
		}
	}
	visit("")
	return out
}

// settle decides what to do with the guarded entry name found after the command.
// One that is as it was is left. A symlink that was replaced by something else
// (sed -i does that) is put back as the link it was. One that is there under
// another path with the identity of an entry from before was moved, with an
// ancestor: it is the user's, so it is left and reported. Anything else is new
// and goes.
func (g *guard) settle(r *os.Root, name string, e fs.DirEntry) []string {
	fi, err := e.Info()
	if err != nil {
		return []string{fmt.Sprintf("%s (could not be checked: %v)", name, err)}
	}
	id := idOf(fi)
	was, had := g.before[name]
	if had && was == id {
		return nil
	}
	if old, moved := g.ids[id]; moved {
		return []string{fmt.Sprintf("%s (an existing protected path moved here from %s: not removed)", name, old)}
	}
	if err := removeAt(r, name); err != nil {
		slog.Error("remove protected or denied path created by a sandboxed command", "path", name, "err", err)
		return []string{fmt.Sprintf("%s (could not be removed: %v)", name, err)}
	}
	if target, ok := g.links[name]; ok && had {
		if err := r.Symlink(target, name); err != nil {
			slog.Error("restore a symlink a sandboxed command replaced", "path", name, "err", err)
			return []string{fmt.Sprintf("%s (replaced by the command, removed, and the link could not be restored: %v)", name, err)}
		}
		return []string{fmt.Sprintf("%s (replaced by the command: the link to %s was restored)", name, target)}
	}
	return []string{name}
}

// removeAt removes q, whatever it is, through walk: it stays inside the root,
// and no component of q is a symlink or anything but a directory, so nothing the
// command linked can send the removal elsewhere.
func removeAt(r *os.Root, q string) error {
	err := errors.New("the path changed while it was being removed")
	walk(r, q, func(name string, _ os.FileInfo) bool {
		if name == q {
			err = r.RemoveAll(q)
			return false
		}
		return true
	})
	return err
}

// chmodDir makes the directory rel listable again when the command took the
// permission away, so the sweep can look inside. It reports whether it worked.
func chmodDir(r *os.Root, rel string) bool {
	if rel == "" {
		return false
	}
	ok := false
	walk(r, rel, func(name string, fi os.FileInfo) bool {
		if name == rel && fi.IsDir() {
			ok = r.Chmod(rel, fi.Mode().Perm()|0o700) == nil
		}
		return true
	})
	return ok
}

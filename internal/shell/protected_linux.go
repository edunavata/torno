//go:build linux

package shell

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/edunavata/torno/internal/protect"
)

// bwrapArgs binds a protected path read-only only when it exists, so a command
// could create one that is missing (CLAUDE.md, .githooks/pre-push) and the host
// would later run or load it outside the sandbox. protectedBefore and
// removeCreated close that: what a command created at a protected path did not
// exist before, so removing it loses nothing of the user's. Only the paths at
// the root are covered; the permission layer decides the nested ones for the
// edit and write tools.

// fileID is what protectedBefore remembers of a path: its type and identity, so
// a symlink put where a directory was is told apart from the directory.
type fileID struct {
	mode     os.FileMode // type bits only
	dev, ino uint64
}

func idOf(fi os.FileInfo) fileID {
	id := fileID{mode: fi.Mode().Type()}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		id.dev, id.ino = uint64(st.Dev), uint64(st.Ino) // Dev is not uint64 on every arch
	}
	return id
}

// walk calls visit with each component of q (slash-separated, root-relative),
// outermost first, with its Lstat taken through r. It never goes below a
// component that is not a directory, a symlink included, so no path it reaches
// has a link in it: Lstat on the whole path would follow the links of the
// parents. It stops too when visit returns false or a component is missing.
func walk(r *os.Root, q string, visit func(name string, fi os.FileInfo) bool) {
	parts := strings.Split(q, "/")
	for i := range parts {
		name := strings.Join(parts[:i+1], "/")
		fi, err := r.Lstat(name)
		if err != nil || !visit(name, fi) || !fi.IsDir() {
			return
		}
	}
}

// protectedBefore records the type and identity of every protected path under
// root and of every parent of a nested one (.github for .github/workflows). A
// name that is missing, or sits below a symlink or a file, has no entry. The
// root is the one OpenRoot resolves; nothing below it is followed.
func protectedBefore(root string) map[string]fileID {
	m := make(map[string]fileID)
	r, err := os.OpenRoot(root)
	if err != nil {
		slog.Error("open root to record the protected paths", "root", root, "err", err)
		return m
	}
	defer r.Close()
	for _, p := range protect.Paths {
		walk(r, p, func(name string, fi os.FileInfo) bool {
			m[name] = idOf(fi)
			return true
		})
	}
	return m
}

// removeCreated removes the protected paths under root that did not exist in
// before and do now, whatever they are: a file, a symlink (removed itself, never
// followed), a directory with its content. A parent the command created
// (.github) goes too, but only when it is an empty directory. A parent that is
// a symlink the command made (or replaced) is removed instead of the path below
// it, and nothing below any symlink is looked at or touched: the link could lead
// anywhere, inside the root or out of it. All of it goes through an os.Root, so
// even a race could not take it out of the root. It returns the slash-separated
// names removed, the parents that went with them included; one that could not
// be removed carries the error.
func removeCreated(root string, before map[string]fileID) []string {
	var removed []string
	r, err := os.OpenRoot(root)
	if err != nil {
		slog.Error("open root to remove protected paths created by a sandboxed command", "root", root, "err", err)
		return []string{fmt.Sprintf("%s (could not be checked: %v)", filepath.Base(root), err)}
	}
	defer r.Close()
	rm := func(q string, remove func(string) error) {
		if err := remove(q); err != nil {
			slog.Error("remove protected path created by a sandboxed command", "root", root, "path", q, "err", err)
			removed = append(removed, fmt.Sprintf("%s (could not be removed: %v)", q, err))
			return
		}
		removed = append(removed, q)
	}
	for _, p := range protect.Paths {
		var madeDirs []string // parents the command created, outermost first
		walk(r, p, func(name string, fi os.FileInfo) bool {
			was, had := before[name]
			switch {
			case name == p:
				if !had {
					rm(p, r.RemoveAll)
				}
				return false
			case fi.Mode()&os.ModeSymlink != 0:
				if !had || was != idOf(fi) {
					rm(name, r.Remove)
				}
				return false
			case !had && fi.IsDir():
				madeDirs = append(madeDirs, name)
			}
			return true
		})
		for i := len(madeDirs) - 1; i >= 0; i-- {
			// Fails while the parent holds something else: then it stays.
			if r.Remove(madeDirs[i]) == nil {
				removed = append(removed, madeDirs[i])
			}
		}
	}
	return removed
}

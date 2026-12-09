//go:build linux

package shell

import (
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"

	"github.com/edunavata/torno/internal/protect"
)

// bwrapArgs binds a protected path read-only only when it exists, so a command
// could create one that is missing (CLAUDE.md, .githooks/pre-push) and the host
// would later run or load it outside the sandbox. protectedBefore and
// removeCreated close that: what a command created at a protected path did not
// exist before, so removing it loses nothing of the user's. Only the paths at
// the root are covered; the permission layer decides the nested ones for the
// edit and write tools.

// protectedBefore records, for every protected path under root and every parent
// of a nested one (.github for .github/workflows), whether it exists now.
func protectedBefore(root string) map[string]bool {
	m := make(map[string]bool)
	for _, p := range protect.Paths {
		for q := p; q != "."; q = path.Dir(q) {
			_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(q)))
			m[q] = err == nil
		}
	}
	return m
}

// removeCreated removes the protected paths under root that did not exist in
// before and do now, whatever they are: a file, a symlink (removed itself, never
// followed), a directory with its content. A parent the command created
// (.github) goes too, but only when it is an empty directory; a parent that is
// a symlink the command made is removed instead of the path below it, which
// would reach into the link's target. It returns the slash-separated names
// removed, the parents that went with them included; one that could not be
// removed carries the error.
func removeCreated(root string, before map[string]bool) []string {
	var removed []string
	abs := func(q string) string { return filepath.Join(root, filepath.FromSlash(q)) }
	// created reports whether q did not exist before and does now.
	created := func(q string) (os.FileInfo, bool) {
		fi, err := os.Lstat(abs(q))
		return fi, err == nil && !before[q]
	}
	rm := func(q string, remove func(string) error) {
		if err := remove(abs(q)); err != nil {
			slog.Error("remove protected path created by a sandboxed command", "path", abs(q), "err", err)
			removed = append(removed, fmt.Sprintf("%s (could not be removed: %v)", q, err))
			return
		}
		removed = append(removed, q)
	}
	for _, p := range protect.Paths {
		var parents []string // outermost first
		for q := path.Dir(p); q != "."; q = path.Dir(q) {
			parents = append([]string{q}, parents...)
		}
		linked := false
		for _, q := range parents {
			if fi, ok := created(q); ok && fi.Mode()&os.ModeSymlink != 0 {
				rm(q, os.Remove)
				linked = true
				break
			}
		}
		if linked {
			continue
		}
		if _, ok := created(p); ok {
			rm(p, os.RemoveAll)
		}
		for i := len(parents) - 1; i >= 0; i-- {
			// Fails while the parent holds something else: then it stays.
			if fi, ok := created(parents[i]); ok && fi.IsDir() && os.Remove(abs(parents[i])) == nil {
				removed = append(removed, parents[i])
			}
		}
	}
	return removed
}

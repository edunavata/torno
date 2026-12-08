// Package instructions finds and loads AGENTS.md files for the system prompt.
package instructions

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// MaxBytes caps the total loaded text.
const MaxBytes = 32 << 10

const name = "AGENTS.md"

// Load returns the global file (if any) followed by every AGENTS.md from the
// repository root down to cwd, so the closest file comes last and wins.
// The root is the first directory holding .git (file or dir); without one, only cwd is read.
// Missing files are skipped. Output beyond MaxBytes is cut with a warning.
//
// Each file opens with a header naming it: the global file is "(user)" and every
// other one by its path relative to cwd. No absolute path reaches the text, so
// the same tree yields the same bytes in a worktree, a clone or another user's
// home (C8): the system prompt the provider caches stays byte-stable.
func Load(ctx context.Context, cwd, global string) (string, error) {
	paths := []string{}
	if global != "" {
		paths = append(paths, global)
	}
	paths = append(paths, chain(cwd)...)

	var b strings.Builder
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		data, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("read instructions %s: %w", p, err)
		}
		fmt.Fprintf(&b, "# %s (%s)\n\n%s\n\n", name, label(cwd, global, p), strings.TrimSpace(string(data)))
	}
	out := strings.TrimSpace(b.String())
	if len(out) > MaxBytes {
		cut := MaxBytes
		for cut > 0 && !utf8.RuneStart(out[cut]) {
			cut--
		}
		slog.Warn("instructions truncated", "bytes", len(out), "limit", MaxBytes)
		out = out[:cut]
	}
	return out, nil
}

// label is how the header names the file at p: "user" for the global file, else
// the path relative to cwd. A path that cannot be made relative (another
// volume on Windows) falls back to its base name.
func label(cwd, global, p string) string {
	if global != "" && p == global {
		return "user"
	}
	rel, err := filepath.Rel(cwd, p)
	if err != nil || filepath.IsAbs(rel) {
		return filepath.Base(p)
	}
	return rel
}

// chain lists cwd/AGENTS.md and its ancestors' up to the repo root, root first.
func chain(cwd string) []string {
	var up []string
	dir := cwd
	for {
		up = append(up, filepath.Join(dir, name))
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir { // no repo found
			return up[:1]
		}
		dir = parent
	}
	for i, j := 0, len(up)-1; i < j; i, j = i+1, j-1 {
		up[i], up[j] = up[j], up[i]
	}
	return up
}

// Package scratch is the per-session scratch directory that sandboxed bash sees
// as /tmp. The file tools map the model's /tmp paths onto it, so a file written
// by write is visible to bash and the other way round, and the permission
// checker decides those paths through the same mapping.
package scratch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/edunavata/torno/internal/tool"
)

const tmp = "/tmp"

// Dir is a host directory, created 0700, that stands for /tmp in the session.
type Dir struct {
	host string   // the directory, symlinks resolved
	skip []string // roots whose /tmp paths are real paths, not scratch
}

// New creates the directory. Paths under any of skip (the working directory and
// the --add-dir roots) are never mapped: they are what they say they are.
func New(skip ...string) (*Dir, error) {
	h, err := os.MkdirTemp("", "torno-tmp-")
	if err != nil {
		return nil, fmt.Errorf("create scratch directory: %w", err)
	}
	real, err := filepath.EvalSymlinks(h)
	if err != nil {
		_ = os.RemoveAll(h)
		return nil, fmt.Errorf("resolve scratch directory: %w", err)
	}
	d := &Dir{host: real}
	for _, s := range skip {
		d.skip = append(d.skip, filepath.Clean(s))
		if r, err := filepath.EvalSymlinks(s); err == nil {
			d.skip = append(d.skip, r)
		}
	}
	return d, nil
}

// Host is the directory on the host: what bash gets bound at /tmp.
func (d *Dir) Host() string { return d.host }

// Close removes the directory and everything in it. Symlinks inside are removed,
// never followed.
func (d *Dir) Close() error {
	if err := os.RemoveAll(d.host); err != nil {
		return fmt.Errorf("remove scratch directory: %w", err)
	}
	return nil
}

// Maps reports whether p, an absolute path as the model wrote it, is /tmp or
// under it and not inside the working directory or an --add-dir. A relative
// path never maps.
func (d *Dir) Maps(p string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	p = filepath.Clean(p)
	if p != tmp && !strings.HasPrefix(p, tmp+"/") {
		return false
	}
	for _, s := range d.skip {
		if within(s, p) {
			return false
		}
	}
	return true
}

// Resolve returns the host path a mapped p stands for, with every symlink
// resolved, and refuses a path that leaves the directory: a link planted by bash
// (to ~/.bashrc, to .git/hooks/...), in the file or in any parent, or a link
// that dangles. The tail that does not exist yet is joined unchanged.
//
// shortcut: check then use. The tools open the returned path afterwards, so a
// link swapped in between would be followed. Nothing can swap one: tool calls
// run one at a time and the sandbox, with its pid namespace, ends every process
// of a bash command with the command. Same window as the working directory has.
// Upgrade to os.Root if a tool call ever runs beside bash.
func (d *Dir) Resolve(p string) (string, error) {
	p = filepath.Clean(p)
	cur, tail := filepath.Join(d.host, strings.TrimPrefix(p, tmp)), ""
	for {
		real, err := filepath.EvalSymlinks(cur)
		if err == nil {
			real = filepath.Join(real, tail)
			if !within(d.host, real) {
				return "", d.escapes(p)
			}
			return real, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("cannot resolve %s in the scratch directory", p)
		}
		if _, lerr := os.Lstat(cur); lerr == nil { // there, yet unresolvable: a dangling link
			return "", d.escapes(p)
		}
		if cur == d.host {
			return "", fmt.Errorf("the scratch directory for %s is gone", tmp)
		}
		tail = filepath.Join(filepath.Base(cur), tail)
		cur = filepath.Dir(cur)
	}
}

func (d *Dir) escapes(p string) error {
	return fmt.Errorf("%s leads outside the session scratch directory (a symlink?); not followed", p)
}

// Show turns host paths in s back into /tmp paths, so the model never sees where
// the directory lives.
func (d *Dir) Show(s string) string { return strings.ReplaceAll(s, d.host, tmp) }

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Wrap returns t with its "path" argument mapped: a path under /tmp (see Maps)
// is resolved into the scratch directory before t runs, and the host path is
// hidden again in what t returns. Anything else goes through untouched.
func Wrap(t tool.Tool, d *Dir) tool.Tool { return wrapped{t, d} }

type wrapped struct {
	tool.Tool
	d *Dir
}

func (w wrapped) Run(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var m map[string]json.RawMessage
	var p string
	if json.Unmarshal(input, &m) != nil || json.Unmarshal(m["path"], &p) != nil || !w.d.Maps(p) {
		return w.Tool.Run(ctx, input)
	}
	real, err := w.d.Resolve(p)
	if err != nil {
		return tool.Result{Content: err.Error(), IsError: true}, nil
	}
	m["path"], _ = json.Marshal(real)
	in, err := json.Marshal(m)
	if err != nil {
		return tool.Result{Content: "invalid input: " + err.Error(), IsError: true}, nil
	}
	res, err := w.Tool.Run(ctx, in)
	res.Content = w.d.Show(res.Content)
	return res, err
}

package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

const globSchema = `{"type":"object","properties":{"pattern":{"type":"string","description":"Glob relative to path, e.g. **/*.go or src/*.ts; ** spans directories"},"path":{"type":"string","description":"Base directory (default: working directory)"}},"required":["pattern"]}`

// Glob lists files matching a pattern, newest first. It uses rg --files when
// available (honours .gitignore) and falls back to a pure-Go walk that only
// skips .git.
type Glob struct {
	root  string
	useRg bool
}

// NewGlob returns a glob tool rooted at root; rg is used if found in PATH.
func NewGlob(root string) *Glob {
	_, err := exec.LookPath("rg")
	return &Glob{root: root, useRg: err == nil}
}

type globInput struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

func (*Glob) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: "glob", Description: "Find files by glob pattern, newest first. Skips .git. Paths are relative to the base directory.", Schema: json.RawMessage(globSchema)}
}

func (*Glob) ReadOnly() bool { return true }

// PermissionKey is the clean absolute base directory.
func (g *Glob) PermissionKey(input json.RawMessage) string {
	var in globInput
	_ = json.Unmarshal(input, &in)
	return resolve(g.root, in.Path)
}

func (g *Glob) Run(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var in globInput
	if err := parse(input, &in); err != nil {
		return errResult("%v", err)
	}
	if in.Pattern == "" {
		return errResult("pattern is required")
	}
	if err := validGlob(in.Pattern); err != nil {
		return errResult("%v", err)
	}
	base := resolve(g.root, in.Path)
	var rels []string
	var err error
	if g.useRg {
		rels, err = globRg(ctx, in.Pattern, base)
	} else {
		rels, err = globGo(ctx, in.Pattern, base)
	}
	if ctx.Err() != nil {
		return tool.Result{}, ctx.Err()
	}
	if err != nil {
		return errResult("%v", err)
	}
	if len(rels) == 0 {
		return tool.Result{Content: "no files matched"}, nil
	}
	mod := make(map[string]time.Time, len(rels))
	for _, r := range rels {
		if info, err := os.Stat(filepath.Join(base, r)); err == nil {
			mod[r] = info.ModTime()
		}
	}
	sort.SliceStable(rels, func(i, j int) bool { return mod[rels[i]].After(mod[rels[j]]) })
	return tool.Result{Content: tool.Truncate(strings.Join(rels, "\n"), tool.MaxOutput)}, nil
}

// globRg lists files with rg. rg's --glob has gitignore semantics ("*.go"
// matches at any depth), so results are re-filtered with matchGlob to keep
// the same semantics as the fallback.
func globRg(ctx context.Context, pattern, base string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "rg", "--files", "--no-require-git", "--glob", pattern)
	cmd.Dir = base
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee) && ee.ExitCode() == 1: // no files
	case errors.As(err, &ee):
		return nil, fmt.Errorf("rg: %s", strings.TrimSpace(stderr.String()))
	default:
		return nil, fmt.Errorf("rg: %w", err)
	}
	var rels []string
	for _, l := range strings.Split(stdout.String(), "\n") {
		if l != "" && matchGlob(pattern, filepath.ToSlash(l)) {
			rels = append(rels, filepath.ToSlash(l))
		}
	}
	return rels, nil
}

func globGo(ctx context.Context, pattern, base string) ([]string, error) {
	var rels []string
	err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if err != nil {
			if p == base {
				return err
			}
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(base, p)
		if rel = filepath.ToSlash(rel); matchGlob(pattern, rel) {
			rels = append(rels, rel)
		}
		return nil
	})
	return rels, err
}

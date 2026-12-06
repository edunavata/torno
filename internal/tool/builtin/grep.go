package builtin

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

// maxMatches caps grep results; the search stops once it is reached.
const maxMatches = 200

const grepSchema = `{"type":"object","properties":{"pattern":{"type":"string","description":"Regular expression to search for"},"path":{"type":"string","description":"File or directory to search (default: working directory)"},"glob":{"type":"string","description":"Only search files matching this glob, e.g. *.go or **/*_test.go"}},"required":["pattern"]}`

// Grep searches file contents. It uses rg when available (honours .gitignore)
// and falls back to a pure-Go walk that only skips .git and binary files.
type Grep struct {
	root  string
	useRg bool
}

// NewGrep returns a grep tool rooted at root; rg is used if found in PATH.
func NewGrep(root string) *Grep {
	_, err := exec.LookPath("rg")
	return &Grep{root: root, useRg: err == nil}
}

type grepInput struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
	Glob    string `json:"glob"`
}

func (*Grep) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: "grep", Description: "Search file contents by regex. Output is path:line:text. Skips .git and binary files.", Schema: json.RawMessage(grepSchema)}
}

func (*Grep) ReadOnly() bool { return true }

// PermissionKey is the clean absolute base path.
func (g *Grep) PermissionKey(input json.RawMessage) string {
	var in grepInput
	_ = json.Unmarshal(input, &in)
	return resolve(g.root, in.Path)
}

func (g *Grep) Run(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var in grepInput
	if err := parse(input, &in); err != nil {
		return errResult("%v", err)
	}
	if in.Pattern == "" {
		return errResult("pattern is required")
	}
	if in.Glob != "" {
		if err := validGlob(in.Glob); err != nil {
			return errResult("%v", err)
		}
	}
	base := resolve(g.root, in.Path)
	var out string
	var err error
	if g.useRg {
		out, err = grepRg(ctx, in, base)
	} else {
		out, err = grepGo(ctx, in, base, g.root)
	}
	if ctx.Err() != nil {
		return tool.Result{}, ctx.Err()
	}
	if err != nil {
		return errResult("%v", err)
	}
	if out == "" {
		return tool.Result{Content: "no matches"}, nil
	}
	return tool.Result{Content: tool.Truncate(out, tool.MaxOutput)}, nil
}

func capNote(out []string) string {
	if len(out) <= maxMatches {
		return strings.Join(out, "\n")
	}
	return strings.Join(out[:maxMatches], "\n") +
		fmt.Sprintf("\n[truncated: first %d matches; use a more specific pattern or glob]", maxMatches)
}

func grepRg(ctx context.Context, in grepInput, base string) (string, error) {
	args := []string{"--line-number", "--no-heading", "--color", "never", "--with-filename", "--max-columns", "500", "--no-require-git", "--max-count", fmt.Sprint(maxMatches)}
	if in.Glob != "" {
		args = append(args, "--glob", in.Glob)
	}
	args = append(args, "-e", in.Pattern, "--", base)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "rg", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", fmt.Errorf("rg: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("rg: %w", err)
	}
	var out []string
	sc := bufio.NewScanner(pipe)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		out = append(out, sc.Text())
		if len(out) > maxMatches {
			cancel() // enough: stop rg early
			break
		}
	}
	werr := cmd.Wait()
	if len(out) > maxMatches {
		return capNote(out), nil
	}
	var ee *exec.ExitError
	switch {
	case werr == nil:
	case errors.As(werr, &ee) && ee.ExitCode() == 1: // no matches
	case errors.As(werr, &ee):
		return "", fmt.Errorf("rg: %s", strings.TrimSpace(stderr.String()))
	default:
		return "", fmt.Errorf("rg: %w", werr)
	}
	return capNote(out), nil
}

func grepGo(ctx context.Context, in grepInput, base, root string) (string, error) {
	re, err := regexp.Compile(in.Pattern)
	if err != nil {
		return "", fmt.Errorf("invalid regex: %w", err)
	}
	// Outside the tool's root an --add-dir can have extended permission: a link
	// there could lead to a file the permission check never saw, so the walk
	// skips it. Inside the root nothing changes.
	outsideBase := !withinRoot(root, base)
	var out []string
	scan := func(file string) {
		if isBinary(file) {
			return
		}
		f, err := os.Open(file)
		if err != nil {
			return
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for n := 1; sc.Scan() && len(out) <= maxMatches; n++ {
			if re.MatchString(sc.Text()) {
				out = append(out, fmt.Sprintf("%s:%d:%s", file, n, sc.Text()))
			}
		}
	}
	err = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if len(out) > maxMatches {
			return filepath.SkipAll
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
		if outsideBase && d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if in.Glob != "" {
			rel, _ := filepath.Rel(base, p)
			rel = filepath.ToSlash(rel)
			if !strings.Contains(in.Glob, "/") {
				rel = d.Name()
			}
			if !matchGlob(in.Glob, rel) {
				return nil
			}
		}
		scan(p)
		return nil
	})
	if err != nil {
		return "", err
	}
	return capNote(out), nil
}

package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/scratch"
	"github.com/edunavata/torno/internal/shell"
	"github.com/edunavata/torno/internal/tool"
)

// scratchTools returns the path tools wrapped as torno wires them, and bash
// when the sandbox runs here.
type scratchEnv struct {
	dir, root                     string
	read, write, edit, grep, glob tool.Tool
	outline, bash                 tool.Tool
}

func newScratchEnv(t *testing.T, withBash bool) scratchEnv {
	t.Helper()
	root := t.TempDir()
	d, err := scratch.New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	files := NewFileState()
	e := scratchEnv{dir: d.Host(), root: root,
		read: scratch.Wrap(NewRead(root, files), d), write: scratch.Wrap(NewWrite(root, files), d),
		edit: scratch.Wrap(NewEdit(root, files), d), grep: scratch.Wrap(NewGrep(root), d),
		glob: scratch.Wrap(NewGlob(root), d), outline: scratch.Wrap(NewOutline(root), d),
	}
	if withBash {
		if runtime.GOOS != "linux" || shell.BwrapUsable(context.Background()) != nil {
			t.Skip("bwrap unusable")
		}
		e.bash = NewBash(root, shell.Bwrap{Root: root, Scratch: d.Host()})
	}
	return e
}

func noLeak(t *testing.T, e scratchEnv, res tool.Result) {
	t.Helper()
	if strings.Contains(res.Content, e.dir) {
		t.Errorf("result leaks the host scratch path: %q", res.Content)
	}
}

// The scratch directory is one place for the file tools and sandboxed bash.
func TestScratchToolsAndBash(t *testing.T) {
	e := newScratchEnv(t, true)

	res := run(t, e.write, `{"path":"/tmp/x/check_test.go","content":"package x\n\nfunc F() {}\n"}`)
	if res.IsError || !strings.Contains(res.Content, "created /tmp/x/check_test.go") {
		t.Fatalf("write = %+v", res)
	}
	noLeak(t, e, res)
	if _, err := os.Stat(filepath.Join(e.dir, "x", "check_test.go")); err != nil {
		t.Fatalf("file not in the scratch dir: %v", err)
	}

	// bash sees what write made, and what bash makes stays for the next command.
	res = run(t, e.bash, `{"command":"cat /tmp/x/check_test.go && cp /tmp/x/check_test.go /tmp/copy.go && echo extra >> /tmp/copy.go"}`)
	if res.IsError || !strings.Contains(res.Content, "func F()") {
		t.Fatalf("bash 1 = %+v", res)
	}
	res = run(t, e.bash, `{"command":"cd /tmp/x && cp check_test.go /tmp/again.go && ls /tmp"}`)
	if res.IsError || !strings.Contains(res.Content, "copy.go") {
		t.Fatalf("bash 2 = %+v", res)
	}

	// the file tools see what bash made, under /tmp names only.
	res = run(t, e.read, `{"path":"/tmp/copy.go"}`)
	if res.IsError || !strings.Contains(res.Content, "extra") {
		t.Fatalf("read = %+v", res)
	}
	noLeak(t, e, res)
	res = run(t, e.edit, `{"path":"/tmp/copy.go","old_string":"extra","new_string":"more"}`)
	if res.IsError || !strings.Contains(res.Content, "edited /tmp/copy.go") {
		t.Fatalf("edit = %+v", res)
	}
	noLeak(t, e, res)
	res = run(t, e.bash, `{"command":"tail -n 1 /tmp/copy.go"}`)
	if strings.TrimSpace(res.Content) != "more" {
		t.Fatalf("bash after edit = %+v", res)
	}
	res = run(t, e.grep, `{"pattern":"func F","path":"/tmp"}`)
	if res.IsError || !strings.Contains(res.Content, "/tmp/copy.go:3:") || !strings.Contains(res.Content, "/tmp/x/check_test.go:3:") {
		t.Fatalf("grep = %+v", res)
	}
	noLeak(t, e, res)
	res = run(t, e.glob, `{"pattern":"**/*.go","path":"/tmp"}`)
	if res.IsError || !strings.Contains(res.Content, "x/check_test.go") {
		t.Fatalf("glob = %+v", res)
	}
	res = run(t, e.outline, `{"path":"/tmp/copy.go"}`)
	if res.IsError || !strings.Contains(res.Content, "F") {
		t.Fatalf("outline = %+v", res)
	}
	noLeak(t, e, res)

	// an error shows the /tmp path too
	res = run(t, e.read, `{"path":"/tmp/missing.go"}`)
	if !res.IsError || !strings.Contains(res.Content, "/tmp/missing.go") {
		t.Fatalf("read missing = %+v", res)
	}
	noLeak(t, e, res)
}

// bash plants links in /tmp; the tools do not follow them out of the directory.
func TestScratchToolsRefuseLinks(t *testing.T) {
	e := newScratchEnv(t, false)
	outside := t.TempDir()
	victim := filepath.Join(outside, "bashrc")
	if err := os.WriteFile(victim, []byte("safe\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	hooks := filepath.Join(e.root, ".git", "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(hooks, "pre-commit")
	if err := os.WriteFile(hook, []byte("safe\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"file": victim, "dir": outside, "hook": hook, "hooks": hooks, "dangling": filepath.Join(outside, "new")} {
		if err := os.Symlink(target, filepath.Join(e.dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name string
		tool tool.Tool
		in   string
	}{
		{"write through a file link", e.write, `{"path":"/tmp/file","content":"pwned"}`},
		{"write through a parent link", e.write, `{"path":"/tmp/dir/new.go","content":"pwned"}`},
		{"write over a hook", e.write, `{"path":"/tmp/hook","content":"pwned"}`},
		{"write under a hooks link", e.write, `{"path":"/tmp/hooks/post-commit","content":"pwned"}`},
		{"write through a dangling link", e.write, `{"path":"/tmp/dangling","content":"pwned"}`},
		{"edit through a link", e.edit, `{"path":"/tmp/file","old_string":"safe","new_string":"pwned"}`},
		{"read through a link", e.read, `{"path":"/tmp/file"}`},
		{"read the hook", e.read, `{"path":"/tmp/hook"}`},
		{"grep a link to a directory", e.grep, `{"pattern":"safe","path":"/tmp/dir"}`},
		{"glob a link to a directory", e.glob, `{"pattern":"*","path":"/tmp/dir"}`},
		{"outline through a link", e.outline, `{"path":"/tmp/file"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, tt.tool, tt.in)
			if !res.IsError || !strings.Contains(res.Content, "outside the session scratch directory") {
				t.Fatalf("got %+v, want the link refused", res)
			}
			noLeak(t, e, res)
			if strings.Contains(res.Content, outside) || strings.Contains(res.Content, e.root) {
				t.Errorf("error leaks a host path: %q", res.Content)
			}
		})
	}
	for _, f := range []string{victim, hook} {
		if data, _ := os.ReadFile(f); string(data) != "safe\n" {
			t.Errorf("%s changed to %q", f, data)
		}
	}
	for _, f := range []string{filepath.Join(outside, "new.go"), filepath.Join(outside, "new"), filepath.Join(hooks, "post-commit")} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s was created through a link", f)
		}
	}
	// grep over the scratch directory does not read what a link inside points at
	res := run(t, e.grep, `{"pattern":"safe","path":"/tmp"}`)
	if strings.Contains(res.Content, "safe") {
		t.Errorf("grep followed a link out: %q", res.Content)
	}
}

// A path under the working directory or relative is not touched, even when the
// working directory is under /tmp.
func TestScratchLeavesWorkingDirectory(t *testing.T) {
	e := newScratchEnv(t, false)
	abs := filepath.Join(e.root, "f.go")
	res := run(t, e.write, `{"path":`+quote(abs)+`,"content":"a"}`)
	if res.IsError || !strings.Contains(res.Content, abs) {
		t.Fatalf("write in the working directory = %+v", res)
	}
	if _, err := os.Stat(abs); err != nil {
		t.Fatal(err)
	}
	if res = run(t, e.write, `{"path":"rel.go","content":"a"}`); res.IsError {
		t.Fatalf("relative write = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(e.root, "rel.go")); err != nil {
		t.Fatal(err)
	}
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

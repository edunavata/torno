package builtin

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/tool"
)

func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"a.go":         "package a\nfunc Foo() {}\n",
		"sub/b.go":     "package b\nfunc Foo() {}\nfunc Bar() {}\n",
		"sub/c.txt":    "Foo in text\n",
		".git/config":  "Foo in git\n",
		"ignored/x.go": "Foo ignored\n",
		".gitignore":   "ignored/\n",
		"bin.dat":      "Foo\x00binary",
	}
	for name, content := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func run(t *testing.T, tl tool.Tool, in string) tool.Result {
	t.Helper()
	res, err := tl.Run(context.Background(), json.RawMessage(in))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestRead(t *testing.T) {
	root := fixture(t)
	var big strings.Builder
	for i := 1; i <= 2500; i++ {
		big.WriteString("line\n")
	}
	os.WriteFile(filepath.Join(root, "big.txt"), []byte(big.String()), 0o644)
	os.WriteFile(filepath.Join(root, "empty.txt"), nil, 0o644)
	r := NewRead(root, nil)
	tests := []struct {
		name, in, contains string
		isErr              bool
	}{
		{"numbered", `{"path":"a.go"}`, "     2\tfunc Foo() {}", false},
		{"offset limit", `{"path":"sub/b.go","offset":2,"limit":1}`, "     2\tfunc Foo() {}\n[truncated: 1 of 3 lines", false},
		{"cap 2000", `{"path":"big.txt","offset":1}`, "[truncated: 2000 of 2500 lines; use offset/limit", false},
		{"empty", `{"path":"empty.txt"}`, "empty", false},
		{"binary", `{"path":"bin.dat"}`, "binary", true},
		{"missing", `{"path":"nope"}`, "no such file", true},
		{"offset past end", `{"path":"a.go","offset":9}`, "past the end", true},
		{"bad json", `{`, "invalid input", true},
		{"no path", `{}`, "path is required", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, r, tt.in)
			if res.IsError != tt.isErr || !strings.Contains(res.Content, tt.contains) {
				t.Errorf("got %+v", res)
			}
		})
	}
}

func TestPermissionKey(t *testing.T) {
	root := "/work"
	tests := []struct {
		name string
		tl   tool.Tool
		in   string
		want string
	}{
		{"read rel", NewRead(root, nil), `{"path":"a/../b.go"}`, "/work/b.go"},
		{"read abs", NewRead(root, nil), `{"path":"/etc/passwd"}`, "/etc/passwd"},
		{"glob default", NewGlob(root), `{"pattern":"*"}`, "/work"},
		{"glob path", NewGlob(root), `{"pattern":"*","path":"sub/"}`, "/work/sub"},
		{"grep outside", NewGrep(root), `{"pattern":"x","path":"../x"}`, "/x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.tl.PermissionKey(json.RawMessage(tt.in)); got != tt.want {
				t.Errorf("got %q want %q", got, tt.want)
			}
		})
	}
}

func TestGlob(t *testing.T) {
	_, rgErr := exec.LookPath("rg")
	for _, useRg := range []bool{false, true} {
		name := "go"
		if useRg {
			name = "rg"
		}
		t.Run(name, func(t *testing.T) {
			if useRg && rgErr != nil {
				t.Skip("rg not in PATH")
			}
			testGlob(t, &Glob{root: fixture(t), useRg: useRg}, useRg)
		})
	}
}

func testGlob(t *testing.T, g *Glob, useRg bool) {
	tests := []struct {
		name, in string
		want     []string
		notWant  []string
		isErr    bool
	}{
		{"recursive", `{"pattern":"**/*.go"}`, []string{"a.go", "sub/b.go"}, []string{".git", "c.txt"}, false},
		{"top only", `{"pattern":"*.go"}`, []string{"a.go"}, []string{"sub/b.go"}, false},
		{"base path", `{"pattern":"*.txt","path":"sub"}`, []string{"c.txt"}, []string{"a.go"}, false},
		{"skips .git", `{"pattern":"**/config"}`, []string{"no files matched"}, nil, false},
		{"bad pattern", `{"pattern":"[a"}`, []string{"invalid glob"}, nil, true},
		{"gitignore", `{"pattern":"ignored/*.go"}`, []string{map[bool]string{true: "no files matched", false: "ignored/x.go"}[useRg]}, nil, false},
		{"bad base", `{"pattern":"*","path":"nope"}`, []string{"no such file"}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, g, tt.in)
			if res.IsError != tt.isErr {
				t.Fatalf("got %+v", res)
			}
			for _, w := range tt.want {
				if !strings.Contains(res.Content, w) {
					t.Errorf("missing %q in %q", w, res.Content)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(res.Content, w) {
					t.Errorf("unexpected %q in %q", w, res.Content)
				}
			}
		})
	}
}

func TestGlobNewestFirst(t *testing.T) {
	root := t.TempDir()
	old, recent := filepath.Join(root, "old.go"), filepath.Join(root, "new.go")
	os.WriteFile(old, nil, 0o644)
	os.WriteFile(recent, nil, 0o644)
	os.Chtimes(old, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour))
	if got := run(t, NewGlob(root), `{"pattern":"*.go"}`).Content; got != "new.go\nold.go" {
		t.Errorf("got %q", got)
	}
}

func TestGrep(t *testing.T) {
	_, rgErr := exec.LookPath("rg")
	for _, useRg := range []bool{false, true} {
		name := "go"
		if useRg {
			name = "rg"
		}
		t.Run(name, func(t *testing.T) {
			if useRg && rgErr != nil {
				t.Skip("rg not in PATH")
			}
			root := fixture(t)
			g := &Grep{root: root, useRg: useRg}
			tests := []struct {
				name, in string
				want     []string
				notWant  []string
				isErr    bool
			}{
				{"matches", `{"pattern":"func Foo"}`, []string{filepath.Join(root, "a.go") + ":2:", filepath.Join(root, "sub/b.go") + ":2:"}, []string{"Bar", ".git", "bin.dat"}, false},
				{"glob", `{"pattern":"Foo","glob":"*.txt"}`, []string{"c.txt:1:Foo in text"}, []string{"a.go"}, false},
				{"path file", `{"pattern":"Bar","path":"sub/b.go"}`, []string{"b.go:3:func Bar"}, nil, false},
				{"no match", `{"pattern":"zzz"}`, []string{"no matches"}, nil, false},
				{"bad regex", `{"pattern":"("}`, []string{"("}, nil, true},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					res := run(t, g, tt.in)
					if res.IsError != tt.isErr {
						t.Fatalf("got %+v", res)
					}
					for _, w := range tt.want {
						if !strings.Contains(res.Content, w) {
							t.Errorf("missing %q in %q", w, res.Content)
						}
					}
					for _, w := range tt.notWant {
						if strings.Contains(res.Content, w) {
							t.Errorf("unexpected %q in %q", w, res.Content)
						}
					}
				})
			}
			if useRg && strings.Contains(run(t, g, `{"pattern":"Foo"}`).Content, "ignored") {
				t.Error("rg path must respect .gitignore")
			}
		})
	}
}

func TestCanceled(t *testing.T) {
	root := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tl := range []tool.Tool{NewRead(root, nil), NewGlob(root), &Grep{root: root}} {
		if _, err := tl.Run(ctx, json.RawMessage(`{"path":"a.go","pattern":"a"}`)); err == nil {
			t.Errorf("%s: want ctx error", tl.Spec().Name)
		}
	}
}

func TestGrepCap(t *testing.T) {
	_, rgErr := exec.LookPath("rg")
	root := t.TempDir()
	var b strings.Builder
	for i := 0; i < 500; i++ {
		b.WriteString("hit\n")
	}
	os.WriteFile(filepath.Join(root, "f.txt"), []byte(b.String()), 0o644)
	os.WriteFile(filepath.Join(root, "g.txt"), []byte(b.String()), 0o644)
	for _, useRg := range []bool{false, true} {
		t.Run(map[bool]string{false: "go", true: "rg"}[useRg], func(t *testing.T) {
			if useRg && rgErr != nil {
				t.Skip("rg not in PATH")
			}
			got := run(t, &Grep{root: root, useRg: useRg}, `{"pattern":"hit"}`).Content
			lines := strings.Split(got, "\n")
			if len(lines) != maxMatches+1 || !strings.Contains(lines[maxMatches], "[truncated: first 200") {
				t.Errorf("got %d lines, last %q", len(lines), lines[len(lines)-1])
			}
		})
	}
}

func TestReadLarge(t *testing.T) {
	root := t.TempDir()
	big := filepath.Join(root, "big.txt")
	f, _ := os.Create(big)
	f.Truncate(maxUnboundedRead + 1) // sparse: NULs, so write real text instead
	f.Close()
	line := strings.Repeat("x", 99) + "\n"
	os.WriteFile(big, []byte(strings.Repeat(line, (maxUnboundedRead/100)+10)), 0o644)
	r := NewRead(root, nil)
	if res := run(t, r, `{"path":"big.txt"}`); !res.IsError || !strings.Contains(res.Content, "offset/limit") {
		t.Errorf("no offset: got %+v", res)
	}
	res := run(t, r, `{"path":"big.txt","offset":3,"limit":2}`)
	if res.IsError || !strings.HasPrefix(res.Content, "     3\t") || !strings.Contains(res.Content, "[truncated: 2 of ") {
		t.Errorf("with offset: got %q", res.Content)
	}
}

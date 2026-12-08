package scratch

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

func TestNewClose(t *testing.T) {
	d, err := New()
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(d.Host())
	if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("scratch dir = %v, %v; want a directory, mode 0700", fi, err)
	}
	if !strings.HasPrefix(filepath.Base(d.Host()), "torno-tmp-") {
		t.Errorf("scratch dir %q is not named torno-tmp-*", d.Host())
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(d.Host(), "link")); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	marker := filepath.Join(other, "keep")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(d.Host(), "link2")); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(d.Host()); !os.IsNotExist(err) {
		t.Errorf("scratch dir still there after Close: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("Close followed a symlink: %v", err)
	}
}

func TestMaps(t *testing.T) {
	d, err := New("/tmp/torno-eval-X", "/tmp/extra/dir")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	tests := []struct {
		path string
		want bool
	}{
		{"/tmp", true},
		{"/tmp/a/b.go", true},
		{"/tmp/a/../b.go", true},
		{"/tmp/torno-eval-X-other/f.go", true},
		{"/tmp/torno-eval-X", false},
		{"/tmp/torno-eval-X/f.go", false},
		{"/tmp/extra/dir/f.go", false},
		{"/tmp/extra/other.go", true},
		{"/tmpfoo", false},
		{"/tmpfoo/a", false},
		{"/tmp/../etc/passwd", false},
		{"/tmp/a/../../etc/passwd", false},
		{"/home/u/x", false},
		{"a/b.go", false},
		{"tmp/a", false},
		{"./tmp/a", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := d.Maps(tt.path); got != tt.want {
			t.Errorf("Maps(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

func TestMapsSkipsResolvedRoot(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "proj")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	d, err := New(link)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// Both spellings of the working directory stay unmapped when they sit under /tmp.
	for _, p := range []string{link, real} {
		if strings.HasPrefix(p, "/tmp/") && d.Maps(filepath.Join(p, "f.go")) {
			t.Errorf("Maps(%q) = true inside the working directory", p)
		}
	}
}

func TestResolve(t *testing.T) {
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, ".git", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "bashrc"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := New(work)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	h := d.Host()
	for _, l := range []struct{ name, target string }{
		{"file-out", filepath.Join(outside, "bashrc")},
		{"dir-out", outside},
		{"hook", filepath.Join(work, ".git", "hooks", "pre-commit")},
		{"hooks-dir", filepath.Join(work, ".git", "hooks")},
		{"dangling-out", filepath.Join(outside, "new")},
		{"rel-out", "../../../../../.." + outside},
		{"rel-in", "sub/real.txt"},
		{"abs-in", filepath.Join(h, "sub", "real.txt")},
		{"chain", "file-out"},
	} {
		if err := os.Symlink(l.target, filepath.Join(h, l.name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(h, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h, "sub", "real.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		path    string
		want    string // host path relative to the scratch dir, "" when refused
		wantErr string
	}{
		{"root", "/tmp", ".", ""},
		{"new file in new dirs", "/tmp/a/b/c.go", "a/b/c.go", ""},
		{"existing file", "/tmp/sub/real.txt", "sub/real.txt", ""},
		{"link inside, relative", "/tmp/rel-in", "sub/real.txt", ""},
		{"link inside, absolute host target", "/tmp/abs-in", "sub/real.txt", ""},
		{"dotdot after a link is lexical", "/tmp/dir-out/../x", "x", ""},
		{"file link out", "/tmp/file-out", "", "leads outside"},
		{"chain of links out", "/tmp/chain", "", "leads outside"},
		{"parent link out, existing", "/tmp/dir-out/bashrc", "", "leads outside"},
		{"parent link out, new file", "/tmp/dir-out/new.go", "", "leads outside"},
		{"parent link out, new dirs", "/tmp/dir-out/a/b/new.go", "", "leads outside"},
		{"link to a git hook", "/tmp/hook", "", "leads outside"},
		{"new file under a link to hooks", "/tmp/hooks-dir/pre-push", "", "leads outside"},
		{"dangling link out", "/tmp/dangling-out", "", "leads outside"},
		{"relative link climbing out", "/tmp/rel-out/bashrc", "", "leads outside"},
	}
	for _, tt := range tests {
		got, err := d.Resolve(tt.path)
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("%s: Resolve(%q) = %q, %v; want an error containing %q", tt.name, tt.path, got, err, tt.wantErr)
			} else if strings.Contains(err.Error(), h) || strings.Contains(err.Error(), outside) {
				t.Errorf("%s: error leaks a host path: %v", tt.name, err)
			}
			continue
		}
		if err != nil || got != filepath.Join(h, tt.want) {
			t.Errorf("%s: Resolve(%q) = %q, %v; want %q", tt.name, tt.path, got, err, filepath.Join(h, tt.want))
		}
	}
}

type fakeTool struct{ got json.RawMessage }

func (*fakeTool) Spec() llm.ToolSpec                      { return llm.ToolSpec{Name: "fake"} }
func (*fakeTool) ReadOnly() bool                          { return false }
func (*fakeTool) PermissionKey(in json.RawMessage) string { return "key" }
func (f *fakeTool) Run(_ context.Context, in json.RawMessage) (tool.Result, error) {
	f.got = in
	var m struct{ Path string }
	_ = json.Unmarshal(in, &m)
	return tool.Result{Content: "wrote " + m.Path + " (host)"}, nil
}

func TestWrap(t *testing.T) {
	outside := t.TempDir()
	d, err := New("/tmp/torno-eval-X")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := os.Symlink(outside, filepath.Join(d.Host(), "out")); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, input, wantIn, wantOut string
		wantErr                      bool
	}{
		{"mapped", `{"path":"/tmp/a/b.go","n":1}`, `{"n":1,"path":"` + d.Host() + `/a/b.go"}`, "wrote /tmp/a/b.go (host)", false},
		{"mapped root", `{"path":"/tmp"}`, `{"path":"` + d.Host() + `"}`, "wrote /tmp (host)", false},
		{"working directory", `{"path":"/tmp/torno-eval-X/f.go"}`, `{"path":"/tmp/torno-eval-X/f.go"}`, "wrote /tmp/torno-eval-X/f.go (host)", false},
		{"relative", `{"path":"a.go"}`, `{"path":"a.go"}`, "wrote a.go (host)", false},
		{"no path", `{"x":1}`, `{"x":1}`, "wrote  (host)", false},
		{"not json", `nope`, `nope`, "", false},
		{"escaping link", `{"path":"/tmp/out/x"}`, "", "leads outside", true},
	}
	for _, tt := range tests {
		f := &fakeTool{}
		w := Wrap(f, d)
		res, err := w.Run(context.Background(), json.RawMessage(tt.input))
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if string(f.got) != tt.wantIn {
			t.Errorf("%s: tool input = %s, want %s", tt.name, f.got, tt.wantIn)
		}
		if res.IsError != tt.wantErr || !strings.Contains(res.Content, tt.wantOut) {
			t.Errorf("%s: result = %+v, want error=%v containing %q", tt.name, res, tt.wantErr, tt.wantOut)
		}
		if strings.Contains(res.Content, d.Host()) || strings.Contains(res.Content, outside) {
			t.Errorf("%s: result leaks a host path: %q", tt.name, res.Content)
		}
		if w.PermissionKey(nil) != "key" || w.Spec().Name != "fake" || w.ReadOnly() {
			t.Errorf("%s: Wrap changed the tool's own methods", tt.name)
		}
	}
}

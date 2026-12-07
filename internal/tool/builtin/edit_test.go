package builtin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/tool"
)

func put(t *testing.T, root, name, content string) string {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func get(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func j(v map[string]any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestEdit(t *testing.T) {
	tests := []struct {
		name    string
		content string
		read    bool           // read the file first
		mutate  func(p string) // change the file after the read
		in      map[string]any
		want    string   // expected content afterwards
		wantErr string   // substring of the error; empty means success
		wantMsg []string // further substrings of the result
	}{
		{name: "single replacement", content: "a\nb\nc\n", read: true,
			in: map[string]any{"old_string": "b", "new_string": "B"}, want: "a\nB\nc\n"},
		{name: "not read", content: "a\n", in: map[string]any{"old_string": "a", "new_string": "b"},
			want: "a\n", wantErr: "has not been read"},
		{name: "no match", content: "a\n", read: true, in: map[string]any{"old_string": "zz", "new_string": "b"},
			want: "a\n", wantErr: "not found"},
		{name: "ambiguous", content: "x\nx\n", read: true, in: map[string]any{"old_string": "x", "new_string": "y"},
			want: "x\nx\n", wantErr: "2 matches"},
		{name: "ambiguous hint", content: "x\nx\n", read: true, in: map[string]any{"old_string": "x", "new_string": "y"},
			want: "x\nx\n", wantErr: "add more context or use replace_all"},
		{name: "replace_all", content: "x\nx\n", read: true,
			in: map[string]any{"old_string": "x", "new_string": "y", "replace_all": true}, want: "y\ny\n"},
		{name: "identical strings", content: "a\n", read: true, in: map[string]any{"old_string": "a", "new_string": "a"},
			want: "a\n", wantErr: "identical"},
		{name: "empty old_string", content: "a\n", read: true, in: map[string]any{"old_string": "", "new_string": "a"},
			want: "a\n", wantErr: "must not be empty"},
		{name: "stale: content changed", content: "a\n", read: true,
			mutate: func(p string) { _ = os.WriteFile(p, []byte("a changed\n"), 0o644) },
			in:     map[string]any{"old_string": "a", "new_string": "b"}, want: "a changed\n", wantErr: "changed on disk"},
		{name: "touch without change is fine", content: "a\n", read: true,
			mutate: func(p string) { _ = os.Chtimes(p, time.Now().Add(time.Hour), time.Now().Add(time.Hour)) },
			in:     map[string]any{"old_string": "a", "new_string": "b"}, want: "b\n"},
		{name: "CRLF kept", content: "a\r\nb\r\nc\r\n", read: true,
			in: map[string]any{"old_string": "a\nb", "new_string": "a\nB\nB2"}, want: "a\r\nB\r\nB2\r\nc\r\n"},
		{name: "CRLF kept with a tolerant match", content: "a\r\nx   \r\nb\r\n", read: true,
			in:   map[string]any{"old_string": "x\nb", "new_string": "X\nY"},
			want: "a\r\nX\r\nY\r\n", wantMsg: []string{"whitespace-tolerant match"}},
		{name: "CRLF single line gets CRLF new text", content: "a\r\nb\r\n", read: true,
			in: map[string]any{"old_string": "b", "new_string": "x\ny"}, want: "a\r\nx\r\ny\r\n"},
		{name: "LF kept", content: "a\nb\n", read: true,
			in: map[string]any{"old_string": "a\nb", "new_string": "a\nB"}, want: "a\nB\n"},
		{name: "trailing whitespace only, applied once", content: "x\na   \nb\n", read: true,
			in:   map[string]any{"old_string": "a\nb", "new_string": "A\nB"},
			want: "x\nA\nB\n", wantMsg: []string{"whitespace-tolerant match", "(1 replacement"}},
		{name: "indentation only, the file's indentation is kept", content: "func f() {\n    if x {\n        y()\n    }\n}\n", read: true,
			in:   map[string]any{"old_string": "if x {\n    y()\n}", "new_string": "if x {\n    z()\n}"},
			want: "func f() {\n    if x {\n        z()\n    }\n}\n", wantMsg: []string{"whitespace-tolerant match"}},
		{name: "tolerant match ambiguous", content: "a  \nb\na  \nb\n", read: true,
			in:   map[string]any{"old_string": "a\nb", "new_string": "A\nB"},
			want: "a  \nb\na  \nb\n", wantErr: "regions match ignoring trailing whitespace"},
		{name: "near miss, one changed token is only reported", content: "one\ntwo three four\nfive\n", read: true,
			in:      map[string]any{"old_string": "two THREE four", "new_string": "TWO"},
			want:    "one\ntwo three four\nfive\n",
			wantErr: "closest match (similarity 0.64), lines 2-2",
			wantMsg: []string{"\n     2\ttwo three four\n", "\n     3\tfive"}},
		{name: "new_string already applied", content: "alpha\nbeta\ngamma\n", read: true,
			in:   map[string]any{"old_string": "betaX", "new_string": "alpha"},
			want: "alpha\nbeta\ngamma\n", wantErr: "new_string already appears in the file"},
		{name: "nothing above the threshold", content: "aaaa\nbbbb\ncccc\ndddd\neeee\n", read: true,
			in:   map[string]any{"old_string": "vvvvv", "new_string": "w"},
			want: "aaaa\nbbbb\ncccc\ndddd\neeee\n", wantErr: "no similar lines found"},
		{name: "large file skips the similarity search", content: strings.Repeat("line\n", 2001), read: true,
			in:      map[string]any{"old_string": "zzz", "new_string": "w"},
			want:    strings.Repeat("line\n", 2001),
			wantErr: "similarity search skipped: the file is 2001 lines (over 2000)"},
		{name: "long old_string skips the similarity search", content: "a\nb\n", read: true,
			in:   map[string]any{"old_string": strings.Repeat("x\n", 201), "new_string": "w"},
			want: "a\nb\n", wantErr: "similarity search skipped: old_string is 201 lines (over 200)"},
		{name: "big old_string skips the similarity search", content: "a\nb\n", read: true,
			in:   map[string]any{"old_string": strings.Repeat("x", 4097), "new_string": "w"},
			want: "a\nb\n", wantErr: "similarity search skipped: old_string is 4097 bytes (over 4096)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			p := put(t, root, "f.txt", tc.content)
			st := NewFileState()
			if tc.read {
				run(t, NewRead(root, st), j(map[string]any{"path": "f.txt"}))
			}
			if tc.mutate != nil {
				tc.mutate(p)
			}
			tc.in["path"] = "f.txt"
			res := run(t, NewEdit(root, st), j(tc.in))
			if (tc.wantErr != "") != res.IsError || !strings.Contains(res.Content, tc.wantErr) {
				t.Errorf("result = %+v, want error containing %q", res, tc.wantErr)
			}
			for _, sub := range tc.wantMsg {
				if !strings.Contains(res.Content, sub) {
					t.Errorf("result = %q, want it to contain %q", res.Content, sub)
				}
			}
			if got := get(t, p); got != tc.want {
				t.Errorf("content = %q, want %q", got, tc.want)
			}
			if entries, _ := os.ReadDir(root); len(entries) != 1 {
				t.Errorf("stray files left behind: %v", entries)
			}
		})
	}
}

func TestEditMissingAndDir(t *testing.T) {
	root := t.TempDir()
	put(t, root, "d/x", "x")
	e := NewEdit(root, NewFileState())
	if res := run(t, e, `{"path":"nope","old_string":"a","new_string":"b"}`); !res.IsError || !strings.Contains(res.Content, "does not exist") {
		t.Errorf("missing: %+v", res)
	}
	if res := run(t, e, `{"path":"d","old_string":"a","new_string":"b"}`); !res.IsError || !strings.Contains(res.Content, "directory") {
		t.Errorf("dir: %+v", res)
	}
}

func TestWriteNewFileInSymlinkedDirThenEdit(t *testing.T) {
	root, real := t.TempDir(), t.TempDir()
	if err := os.Symlink(real, filepath.Join(root, "link")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	st := NewFileState()
	if res := run(t, NewWrite(root, st), `{"path":"link/new.txt","content":"one"}`); res.IsError {
		t.Fatal(res.Content)
	}
	if res := run(t, NewEdit(root, st), `{"path":"link/new.txt","old_string":"one","new_string":"two"}`); res.IsError {
		t.Fatal(res.Content)
	}
	if got := get(t, filepath.Join(real, "new.txt")); got != "two" {
		t.Errorf("content = %q", got)
	}
}

func TestEditChainsWithoutReread(t *testing.T) {
	root := t.TempDir()
	p := put(t, root, "f.txt", "one two three")
	st := NewFileState()
	run(t, NewRead(root, st), `{"path":"f.txt"}`)
	e := NewEdit(root, st)
	for _, in := range []string{
		`{"path":"f.txt","old_string":"one","new_string":"1"}`,
		`{"path":"f.txt","old_string":"two","new_string":"2"}`,
	} {
		if res := run(t, e, in); res.IsError {
			t.Fatalf("%s: %s", in, res.Content)
		}
	}
	if got := get(t, p); got != "1 2 three" {
		t.Errorf("content = %q", got)
	}
}

func TestEditAfterPartialRead(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f.txt", "l1\nl2\nl3\nl4\n")
	st := NewFileState()
	run(t, NewRead(root, st), `{"path":"f.txt","offset":2,"limit":1}`)
	if res := run(t, NewEdit(root, st), `{"path":"f.txt","old_string":"l4","new_string":"L4"}`); res.IsError {
		t.Errorf("partial read should count as read: %s", res.Content)
	}
}

func TestStateIsPerInstance(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f.txt", "a")
	run(t, NewRead(root, NewFileState()), `{"path":"f.txt"}`)
	res := run(t, NewEdit(root, NewFileState()), `{"path":"f.txt","old_string":"a","new_string":"b"}`)
	if !res.IsError {
		t.Error("a read in one state must not count in another")
	}
}

func TestEditKeepsModeAndSymlink(t *testing.T) {
	root := t.TempDir()
	target := put(t, root, "real.sh", "echo a\n")
	if err := os.Chmod(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.sh")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	st := NewFileState()
	run(t, NewRead(root, st), `{"path":"link.sh"}`)
	if res := run(t, NewEdit(root, st), `{"path":"link.sh","old_string":"a","new_string":"b"}`); res.IsError {
		t.Fatal(res.Content)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("link was replaced: %v %v", fi, err)
	}
	if got := get(t, target); got != "echo b\n" {
		t.Errorf("target = %q", got)
	}
	if fi, _ := os.Stat(target); fi.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v", fi.Mode().Perm())
	}
}

func TestEditWriteFailureLeavesOriginal(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "ro")
	p := put(t, dir, "f.txt", "keep")
	st := NewFileState()
	run(t, NewRead(root, st), `{"path":"ro/f.txt"}`)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if res := run(t, NewEdit(root, st), `{"path":"ro/f.txt","old_string":"keep","new_string":"lost"}`); !res.IsError {
		t.Fatal("want error")
	}
	if got := get(t, p); got != "keep" {
		t.Errorf("content = %q", got)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("temp file left: %v", entries)
	}
}

func TestWrite(t *testing.T) {
	t.Run("new file creates parents without a read", func(t *testing.T) {
		root := t.TempDir()
		res := run(t, NewWrite(root, NewFileState()), `{"path":"a/b/new.txt","content":"hi\n"}`)
		if res.IsError {
			t.Fatal(res.Content)
		}
		if got := get(t, filepath.Join(root, "a/b/new.txt")); got != "hi\n" {
			t.Errorf("content = %q", got)
		}
	})
	t.Run("existing file must be read first", func(t *testing.T) {
		root := t.TempDir()
		p := put(t, root, "f.txt", "old")
		res := run(t, NewWrite(root, NewFileState()), `{"path":"f.txt","content":"new"}`)
		if !res.IsError || !strings.Contains(res.Content, "has not been read") {
			t.Errorf("result = %+v", res)
		}
		if get(t, p) != "old" {
			t.Error("file modified")
		}
	})
	t.Run("overwrite after read, CRLF adopted", func(t *testing.T) {
		root := t.TempDir()
		p := put(t, root, "f.txt", "a\r\nb\r\n")
		st := NewFileState()
		run(t, NewRead(root, st), `{"path":"f.txt"}`)
		if res := run(t, NewWrite(root, st), `{"path":"f.txt","content":"x\ny\n"}`); res.IsError {
			t.Fatal(res.Content)
		}
		if got := get(t, p); got != "x\r\ny\r\n" {
			t.Errorf("content = %q", got)
		}
	})
	t.Run("stale", func(t *testing.T) {
		root := t.TempDir()
		p := put(t, root, "f.txt", "old")
		st := NewFileState()
		run(t, NewRead(root, st), `{"path":"f.txt"}`)
		_ = os.WriteFile(p, []byte("someone else"), 0o644)
		res := run(t, NewWrite(root, st), `{"path":"f.txt","content":"new"}`)
		if !res.IsError || !strings.Contains(res.Content, "changed on disk") {
			t.Errorf("result = %+v", res)
		}
	})
	t.Run("directory", func(t *testing.T) {
		root := t.TempDir()
		put(t, root, "d/x", "x")
		if res := run(t, NewWrite(root, NewFileState()), `{"path":"d","content":"x"}`); !res.IsError {
			t.Error("want error")
		}
	})
	t.Run("empty file counts as read", func(t *testing.T) {
		root := t.TempDir()
		put(t, root, "e.txt", "")
		st := NewFileState()
		run(t, NewRead(root, st), `{"path":"e.txt"}`)
		if res := run(t, NewWrite(root, st), `{"path":"e.txt","content":"x"}`); res.IsError {
			t.Error(res.Content)
		}
	})
}

// TestUnreadErrorShowsHeaderAndContent checks the error a model gets when it
// changes a file the session never read with the read tool: it must say so, then
// show the current content under a header that tells the model the file is now
// marked as read and the change can be retried without another read call. The
// content is last, so a model that only skims the tail still sees the file.
func TestUnreadErrorShowsHeaderAndContent(t *testing.T) {
	const want = "Current content (now marked as read; retry the change without reading it again):\n     1\told"
	tests := []struct {
		name string
		tool func(root string) tool.Tool
		in   string
	}{
		{"edit", func(root string) tool.Tool { return NewEdit(root, NewFileState()) },
			`{"path":"f.txt","old_string":"old","new_string":"new"}`},
		{"write", func(root string) tool.Tool { return NewWrite(root, NewFileState()) },
			`{"path":"f.txt","content":"new"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			p := put(t, root, "f.txt", "old")
			res := run(t, tc.tool(root), tc.in)
			if !res.IsError {
				t.Fatalf("result = %+v, want an error", res)
			}
			if !strings.Contains(res.Content, "has not been read in this session") || !strings.HasSuffix(res.Content, want) {
				t.Errorf("result = %q, want it to end with %q", res.Content, want)
			}
			if got := get(t, p); got != "old" {
				t.Errorf("file = %q, want it untouched", got)
			}
		})
	}
}

func TestEditWritePermissionKey(t *testing.T) {
	for _, tl := range []tool.Tool{NewEdit("/work", nil), NewWrite("/work", nil)} {
		if got := tl.PermissionKey(json.RawMessage(`{"path":"a/../b.go"}`)); got != "/work/b.go" {
			t.Errorf("%s key = %q", tl.Spec().Name, got)
		}
		if tl.ReadOnly() {
			t.Errorf("%s must not be read-only", tl.Spec().Name)
		}
	}
}

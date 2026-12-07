package builtin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// readSymbolGoSrc has a doc comment, a struct, a func, two methods and a footer
// line outside every symbol.
const readSymbolGoSrc = "package a\n" +
	"\n" +
	"// Server is a server.\n" +
	"type Server struct {\n" +
	"\tAddr string\n" +
	"}\n" +
	"\n" +
	"// New returns a Server.\n" +
	"func New() *Server {\n" +
	"\treturn &Server{}\n" +
	"}\n" +
	"\n" +
	"// Start listens.\n" +
	"func (s *Server) Start() {\n" +
	"\ts.Addr = \"x\"\n" +
	"}\n" +
	"\n" +
	"// Stop ends it.\n" +
	"func (s *Server) Stop() {}\n" +
	"\n" +
	"// footer line\n"

const readSymbolPySrc = "class Greeter:\n" +
	"    \"\"\"A greeter.\"\"\"\n" +
	"\n" +
	"    def hello(self):\n" +
	"        \"\"\"Say hello.\"\"\"\n" +
	"        pass\n" +
	"\n" +
	"def main():\n" +
	"    pass\n"

const readSymbolRustSrc = "pub struct Foo {\n" +
	"    x: i32,\n" +
	"}\n" +
	"\n" +
	"impl Foo {\n" +
	"    /// Bar it.\n" +
	"    pub fn bar(&self) {\n" +
	"        self.x += 1;\n" +
	"    }\n" +
	"}\n"

// readSymbolBrokenSrc parses with an error but keeps the symbol before it.
const readSymbolBrokenSrc = "package a\n" +
	"\n" +
	"// Foo does nothing.\n" +
	"func Foo() {}\n" +
	"\n" +
	"func Bar( {\n"

func writeSymbolFile(t *testing.T, root, name, src string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadSymbol(t *testing.T) {
	root := t.TempDir()
	writeSymbolFile(t, root, "a.go", readSymbolGoSrc)
	writeSymbolFile(t, root, "greeter.py", readSymbolPySrc)
	writeSymbolFile(t, root, "foo.rs", readSymbolRustSrc)
	writeSymbolFile(t, root, "broken.go", readSymbolBrokenSrc)
	r := NewRead(root, nil)
	tests := []struct {
		name, in, want string
		notWant        []string
	}{
		{
			"func", `{"path":"a.go","symbol":"New"}`,
			"     8\t// New returns a Server.\n" +
				"     9\tfunc New() *Server {\n" +
				"    10\t\treturn &Server{}\n" +
				"    11\t}",
			[]string{"Stop", "Start", "type Server"},
		},
		{
			"qualified method", `{"path":"a.go","symbol":"Server.Start"}`,
			"    13\t// Start listens.\n" +
				"    14\tfunc (s *Server) Start() {\n" +
				"    15\t\ts.Addr = \"x\"\n" +
				"    16\t}",
			[]string{"Stop", "func New"},
		},
		{
			"bare method", `{"path":"a.go","symbol":"Start"}`,
			"    13\t// Start listens.\n" +
				"    14\tfunc (s *Server) Start() {\n" +
				"    15\t\ts.Addr = \"x\"\n" +
				"    16\t}",
			[]string{"Stop", "func New"},
		},
		{
			"struct", `{"path":"a.go","symbol":"Server"}`,
			"     3\t// Server is a server.\n" +
				"     4\ttype Server struct {\n" +
				"     5\t\tAddr string\n" +
				"     6\t}",
			[]string{"func New", "Start"},
		},
		{
			"python class", `{"path":"greeter.py","symbol":"Greeter"}`,
			"     1\tclass Greeter:\n" +
				"     2\t    \"\"\"A greeter.\"\"\"\n" +
				"     3\t\n" +
				"     4\t    def hello(self):\n" +
				"     5\t        \"\"\"Say hello.\"\"\"\n" +
				"     6\t        pass",
			[]string{"def main"},
		},
		{
			"python method", `{"path":"greeter.py","symbol":"Greeter.hello"}`,
			"     4\t    def hello(self):\n" +
				"     5\t        \"\"\"Say hello.\"\"\"\n" +
				"     6\t        pass",
			[]string{"class Greeter:", "def main"},
		},
		{
			"python bare method", `{"path":"greeter.py","symbol":"hello"}`,
			"     4\t    def hello(self):\n" +
				"     5\t        \"\"\"Say hello.\"\"\"\n" +
				"     6\t        pass",
			[]string{"class Greeter:", "def main"},
		},
		{
			"rust impl method", `{"path":"foo.rs","symbol":"Foo.bar"}`,
			"     6\t    /// Bar it.\n" +
				"     7\t    pub fn bar(&self) {\n" +
				"     8\t        self.x += 1;\n" +
				"     9\t    }",
			[]string{"pub struct Foo", "impl Foo"},
		},
		{
			"rust bare method", `{"path":"foo.rs","symbol":"bar"}`,
			"     6\t    /// Bar it.\n" +
				"     7\t    pub fn bar(&self) {\n" +
				"     8\t        self.x += 1;\n" +
				"     9\t    }",
			[]string{"pub struct Foo", "impl Foo"},
		},
		{
			"go syntax error", `{"path":"broken.go","symbol":"Foo"}`,
			"     3\t// Foo does nothing.\n" +
				"     4\tfunc Foo() {}",
			[]string{"note:", "func Bar"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, r, tt.in)
			if res.IsError {
				t.Fatalf("got %+v", res)
			}
			if res.Content != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", res.Content, tt.want)
			}
			for _, s := range tt.notWant {
				if strings.Contains(res.Content, s) {
					t.Errorf("unexpected %q in:\n%s", s, res.Content)
				}
			}
		})
	}

	// A symbol longer than the per-call cap shows its first lines and the marker.
	var big strings.Builder
	big.WriteString("package big\n\n// Big is long.\nfunc Big() {\n")
	for range maxReadLines + 10 {
		big.WriteString("\t_ = 1\n")
	}
	big.WriteString("}\n")
	writeSymbolFile(t, root, "big.go", big.String())
	res := run(t, r, `{"path":"big.go","symbol":"Big"}`)
	if res.IsError {
		t.Fatalf("big symbol: got %+v", res)
	}
	lines := strings.Split(res.Content, "\n")
	if len(lines) != maxReadLines+1 || !strings.Contains(lines[maxReadLines], "[truncated: 2000 of ") {
		t.Errorf("big symbol: got %d lines, last %q", len(lines), lines[len(lines)-1])
	}
	if !strings.HasPrefix(lines[0], "     3\t// Big is long.") {
		t.Errorf("big symbol first line %q", lines[0])
	}
}

func TestReadSymbolAmbiguous(t *testing.T) {
	const goSrc = "package a\n" +
		"\n" +
		"type Client struct{}\n" +
		"\n" +
		"func (c Client) Run() {}\n" +
		"\n" +
		"type Server struct{}\n" +
		"\n" +
		"func (s Server) Run() {}\n"
	const pySrc = "class A:\n" +
		"    def run(self):\n" +
		"        pass\n" +
		"\n" +
		"    def run(self):\n" +
		"        pass\n"
	root := t.TempDir()
	writeSymbolFile(t, root, "a.go", goSrc)
	writeSymbolFile(t, root, "a.py", pySrc)
	writeSymbolFile(t, root, "foo.rs", readSymbolRustSrc)
	r := NewRead(root, nil)
	tests := []struct {
		name, in string
		want     []string
	}{
		{"bare method", `{"path":"a.go","symbol":"Run"}`,
			[]string{`symbol "Run" is ambiguous: Client.Run (L5-L5), Server.Run (L9-L9); use the qualified name`}},
		{"same name twice", `{"path":"a.py","symbol":"A.run"}`,
			[]string{`symbol "A.run" is ambiguous: A.run (L2-L3), A.run (L5-L6); read it with offset and limit`}},
		{"bare python method", `{"path":"a.py","symbol":"run"}`,
			[]string{"is ambiguous", "offset and limit"}},
		{"rust struct and impl", `{"path":"foo.rs","symbol":"Foo"}`,
			[]string{"is ambiguous", "offset and limit"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, r, tt.in)
			if !res.IsError {
				t.Fatalf("got %+v", res)
			}
			for _, w := range tt.want {
				if !strings.Contains(res.Content, w) {
					t.Errorf("missing %q in %q", w, res.Content)
				}
			}
		})
	}
	res := run(t, r, `{"path":"a.go","symbol":"Server.Run"}`)
	if res.IsError || res.Content != "     9\tfunc (s Server) Run() {}" {
		t.Errorf("qualified after ambiguous: got %+v", res)
	}

	// More than maxAmbiguousSymbols matches: the first five, then "...".
	var many strings.Builder
	many.WriteString("package many\n")
	for i := range maxAmbiguousSymbols + 1 {
		fmt.Fprintf(&many, "\ntype T%d struct{}\n\nfunc (T%d) Run() {}\n", i, i)
	}
	writeSymbolFile(t, root, "many.go", many.String())
	res = run(t, r, `{"path":"many.go","symbol":"Run"}`)
	want := "symbol \"Run\" is ambiguous: T0.Run (L5-L5), T1.Run (L9-L9), T2.Run (L13-L13), " +
		"T3.Run (L17-L17), T4.Run (L21-L21), ...; use the qualified name"
	if !res.IsError || res.Content != want {
		t.Errorf("many matches: got %+v want %q", res, want)
	}
}

func TestReadSymbolErrors(t *testing.T) {
	root := t.TempDir()
	writeSymbolFile(t, root, "a.go", readSymbolGoSrc)
	writeSymbolFile(t, root, "notes.txt", "hello\n")
	writeSymbolFile(t, root, "bin.dat", "Foo\x00binary")
	writeSymbolFile(t, root, "empty.go", "")
	r := NewRead(root, nil)
	tests := []struct {
		name, in string
		want     []string
	}{
		{"unknown", `{"path":"a.go","symbol":"Nope"}`, []string{"not found", "outline"}},
		{"offset", `{"path":"a.go","symbol":"New","offset":2}`, []string{"cannot be combined"}},
		{"limit", `{"path":"a.go","symbol":"New","limit":2}`, []string{"cannot be combined"}},
		{"unsupported", `{"path":"notes.txt","symbol":"x"}`, []string{"outline does not support .txt"}},
		{"binary", `{"path":"bin.dat","symbol":"x"}`, []string{"is a binary file"}},
		{"missing", `{"path":"nope.go","symbol":"x"}`, []string{"no such file"}},
		{"empty file", `{"path":"empty.go","symbol":"x"}`, []string{"not found"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, r, tt.in)
			if !res.IsError {
				t.Fatalf("got %+v", res)
			}
			for _, w := range tt.want {
				if !strings.Contains(res.Content, w) {
					t.Errorf("missing %q in %q", w, res.Content)
				}
			}
		})
	}
}

func TestReadSymbolRecordsFileState(t *testing.T) {
	root := t.TempDir()
	writeSymbolFile(t, root, "a.go", readSymbolGoSrc)
	state := NewFileState()
	editIn := `{"path":"a.go","old_string":"// footer line","new_string":"// footer!"}`
	edit := NewEdit(root, state, nil)
	if res := run(t, edit, editIn); !res.IsError || !strings.Contains(res.Content, "has not been read") {
		t.Fatalf("edit without read: got %+v", res)
	}
	if res := run(t, NewRead(root, state), `{"path":"a.go","symbol":"New"}`); res.IsError {
		t.Fatalf("read symbol: got %+v", res)
	}
	if res := run(t, edit, editIn); res.IsError {
		t.Fatalf("edit after symbol read: got %+v", res)
	}
	writeSymbolFile(t, root, "a.go", readSymbolGoSrc+"\n// changed\n")
	if res := run(t, edit, editIn); !res.IsError || !strings.Contains(res.Content, "changed on disk") {
		t.Fatalf("edit after change: got %+v", res)
	}
}

func TestReadSymbolPermissionKey(t *testing.T) {
	got := NewRead("/work", nil).PermissionKey(json.RawMessage(`{"path":"a/../b.go","symbol":"X"}`))
	if got != "/work/b.go" {
		t.Errorf("got %q want %q", got, "/work/b.go")
	}
}

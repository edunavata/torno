package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const outlineGoSrc = `package example

// Server is the HTTP front end.
type Server struct {
	Addr string
}

// Start listens until ctx ends.
func (s *Server[T]) Start() {}

// Handler handles a request.
type Handler interface {
	Serve()
}

// Alias is a type alias.
type Alias = Server

type (
	// Grouped is documented inside the group.
	Grouped struct{}
	Other   int
)

const max = 3

var x = 1

// New returns a Server.
func New() *Server { return nil }
`

func writeOutlineFile(t *testing.T, name, src string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestOutlineGo(t *testing.T) {
	root := writeOutlineFile(t, "server.go", outlineGoSrc)
	res := run(t, NewOutline(root), `{"path":"server.go"}`)
	if res.IsError {
		t.Fatalf("got %+v", res)
	}
	want := `server.go (30 lines)
L3-L6 struct Server: Server is the HTTP front end.
L8-L9 method Server.Start: Start listens until ctx ends.
L11-L14 interface Handler: Handler handles a request.
L16-L17 type Alias: Alias is a type alias.
L20-L21 struct Grouped: Grouped is documented inside the group.
L22-L22 type Other
L29-L30 func New: New returns a Server.`
	if res.Content != want {
		t.Errorf("got:\n%s\nwant:\n%s", res.Content, want)
	}
	if strings.Contains(res.Content, "max") || strings.Contains(res.Content, "var x") {
		t.Errorf("const or var listed: %s", res.Content)
	}
}

func TestOutlineGoSyntaxError(t *testing.T) {
	const broken = `package broken

// Foo does nothing.
func Foo() {}

func Bar( {
`
	root := writeOutlineFile(t, "broken.go", broken)
	res := run(t, NewOutline(root), `{"path":"broken.go"}`)
	if res.IsError {
		t.Fatalf("got %+v", res)
	}
	if !strings.HasPrefix(res.Content, "note: syntax errors, outline may be incomplete\n") {
		t.Errorf("no note: %q", res.Content)
	}
	if !strings.Contains(res.Content, "L3-L4 func Foo: Foo does nothing.") {
		t.Errorf("partial outline lost the good func: %q", res.Content)
	}
}

func TestOutlineRegex(t *testing.T) {
	python := `class Greeter:
    """A greeter."""

    def hello(self):
        """Say hello."""
        pass

    async def bye(self):
        pass

def main():
    pass
`
	typescript := `export function hello() {
  return 1;
}
export default class Greeter {
  greet() {}
}
interface Point {
  x: number;
}
enum Color {
  Red,
}
type Alias = Point;
const arrow = (a: number) => a;
const named = function () {};
`
	rust := `// A point in space.
pub struct Point {
    x: i32,
}

impl Point {
    /// Move it.
    pub fn translate(&mut self) {
        self.x += 1;
    }
}

pub trait Draw {
    fn draw(&self);
}

pub fn main() {}

mod inner {}

enum Kind {
    A,
}

type Alias = Point;
`
	shell := `#!/bin/sh

greet() {
  echo hi
}

# Says bye.
function bye {
  echo bye
}
`
	tests := []struct {
		name, file, src, want string
	}{
		{"python", "greeter.py", python, `greeter.py (12 lines)
L1-L9 class Greeter: A greeter.
L4-L6 method Greeter.hello: Say hello.
L8-L9 method Greeter.bye
L11-L12 func main`},
		{"typescript", "point.ts", typescript, `point.ts (15 lines)
L1-L3 func hello
L4-L6 class Greeter
L7-L9 interface Point
L10-L12 enum Color
L13-L13 type Alias
L14-L14 func arrow
L15-L15 func named`},
		{"rust", "point.rs", rust, `point.rs (25 lines)
L1-L4 struct Point: A point in space.
L6-L11 impl Point
L7-L10 method Point.translate: Move it.
L13-L15 trait Draw
L14-L14 method Draw.draw
L17-L17 func main
L19-L19 mod inner
L21-L23 enum Kind
L25-L25 type Alias`},
		{"shell", "run.sh", shell, `run.sh (10 lines)
L3-L5 func greet
L7-L10 func bye: Says bye.`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := writeOutlineFile(t, tt.file, tt.src)
			res := run(t, NewOutline(root), `{"path":"`+tt.file+`"}`)
			if res.IsError {
				t.Fatalf("got %+v", res)
			}
			if res.Content != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", res.Content, tt.want)
			}
		})
	}
}

func TestOutlineErrors(t *testing.T) {
	root := writeOutlineFile(t, "a.go", "package a\n")
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin.go"), []byte("package a\n\x00\x01binary\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, in, contains string }{
		{"missing", `{"path":"nope.go"}`, "no such file"},
		{"directory", `{"path":"sub"}`, "is a directory"},
		{"binary", `{"path":"bin.go"}`, "is a binary file"},
		{"extension", `{"path":"notes.txt"}`, "outline does not support .txt; supported: .go .py .ts .tsx .js .jsx .mjs .cjs .rs .sh .bash; use grep or read"},
		{"no path", `{}`, "path is required"},
		{"bad json", `{`, "invalid input"},
	}
	o := NewOutline(root)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, o, tt.in)
			if !res.IsError || !strings.Contains(res.Content, tt.contains) {
				t.Errorf("got %+v", res)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := o.Run(ctx, json.RawMessage(`{"path":"a.go"}`)); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled context: got %v, want context.Canceled", err)
	}
}

func TestOutlineEmpty(t *testing.T) {
	root := writeOutlineFile(t, "empty.go", "")
	res := run(t, NewOutline(root), `{"path":"empty.go"}`)
	if res.IsError || res.Content != "empty.go (0 lines)\n(no symbols found)" {
		t.Errorf("got %+v", res)
	}
}

func TestOutlineCap(t *testing.T) {
	var b strings.Builder
	b.WriteString("package cap\n")
	for i := 0; i < 600; i++ {
		fmt.Fprintf(&b, "func F%d() {}\n", i)
	}
	root := writeOutlineFile(t, "cap.go", b.String())
	res := run(t, NewOutline(root), `{"path":"cap.go"}`)
	if res.IsError {
		t.Fatalf("got %+v", res)
	}
	lines := strings.Split(res.Content, "\n")
	if len(lines) != maxOutlineSymbols+2 {
		t.Fatalf("got %d lines: %q", len(lines), res.Content)
	}
	if lines[0] != "cap.go (601 lines)" {
		t.Errorf("header %q", lines[0])
	}
	if lines[1] != "L2-L2 func F0" {
		t.Errorf("first symbol %q", lines[1])
	}
	if lines[maxOutlineSymbols+1] != "[truncated: 500 of 600 symbols; use grep for the rest]" {
		t.Errorf("last %q", lines[maxOutlineSymbols+1])
	}
}

func TestOutlineDoesNotMarkFileRead(t *testing.T) {
	root := writeOutlineFile(t, "a.go", "package a\n")
	state := NewFileState()
	if res := run(t, NewOutline(root), `{"path":"a.go"}`); res.IsError {
		t.Fatalf("outline: got %+v", res)
	}
	edit := NewEdit(root, state, nil)
	in := `{"path":"a.go","old_string":"package a","new_string":"package b"}`
	if res := run(t, edit, in); !res.IsError || !strings.Contains(res.Content, "has not been read") {
		t.Fatalf("edit after outline: got %+v", res)
	}
	run(t, NewRead(root, state), `{"path":"a.go"}`)
	if res := run(t, edit, in); res.IsError {
		t.Fatalf("edit after read: got %+v", res)
	}
}

func TestOutlinePermissionKey(t *testing.T) {
	root := "/work"
	tests := []struct {
		name, in, want string
	}{
		{"outline rel", `{"path":"a/../x.go"}`, "/work/x.go"},
		{"outline abs", `{"path":"/etc/passwd"}`, "/etc/passwd"},
	}
	o := NewOutline(root)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := o.PermissionKey(json.RawMessage(tt.in)); got != tt.want {
				t.Errorf("got %q want %q", got, tt.want)
			}
		})
	}
}

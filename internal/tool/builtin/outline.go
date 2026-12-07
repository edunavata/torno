package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

const (
	maxOutlineSymbols = 500
	maxOutlineScan    = 2000 // lines a brace body may span before outline gives up
	maxOutlineDoc     = 100  // bytes of a doc line kept in the result
	outlineSchema     = `{"type":"object","properties":{"path":{"type":"string","description":"File path, absolute or relative to the working directory"}},"required":["path"]}`
	outlineSyntaxNote = "note: syntax errors, outline may be incomplete"
)

// outlineExts are the extensions outline understands, matched case-insensitively.
var outlineExts = []string{".go", ".py", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".rs", ".sh", ".bash"}

// Outline lists the symbols of a source file (functions, methods and types)
// with their line ranges and first doc line, without showing its content.
type Outline struct {
	root string
}

// NewOutline returns an outline tool resolving relative paths against root.
func NewOutline(root string) *Outline { return &Outline{root: root} }

type outlineInput struct {
	Path string `json:"path"`
}

func (*Outline) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: "outline", Description: "List the functions, methods and types of a source file with their line ranges and first doc line. Use it before reading a source file longer than about 200 lines, or to find where a function or type is defined in a file you have not read, for example outline path=internal/agent/agent.go. Then read only that part with read symbol=<name> or offset/limit.", Schema: json.RawMessage(outlineSchema)}
}

func (*Outline) ReadOnly() bool { return true }

// PermissionKey is the clean absolute path of the file, like Read.
func (o *Outline) PermissionKey(input json.RawMessage) string {
	var in outlineInput
	_ = json.Unmarshal(input, &in)
	return resolve(o.root, in.Path)
}

// Run lists the symbols of one file. It never records the file as read: an
// outline shows no content, so edit and write must still ask for a read.
func (o *Outline) Run(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var in outlineInput
	if err := parse(input, &in); err != nil {
		return errResult("%v", err)
	}
	if in.Path == "" {
		return errResult("path is required")
	}
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	file := resolve(o.root, in.Path)
	info, err := os.Stat(file)
	if err != nil {
		return errResult("%v", err)
	}
	if info.Size() > maxUnboundedRead {
		return errResult("%s is %d bytes; use grep to find something in it", file, info.Size())
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return errResult("%v", err)
	}
	if isBinary(file) {
		return errResult("%s is a binary file; outline only handles text files", file)
	}
	ext := strings.ToLower(filepath.Ext(file))
	if !slices.Contains(outlineExts, ext) {
		if ext == "" {
			ext = "(no extension)"
		}
		return errResult("outline does not support %s; supported: %s; use grep or read", ext, strings.Join(outlineExts, " "))
	}
	syms, bad, err := outlineFile(file, data)
	if err != nil {
		return errResult("%v", err)
	}
	var b strings.Builder
	if bad && len(data) > 0 {
		b.WriteString(outlineSyntaxNote + "\n")
	}
	fmt.Fprintf(&b, "%s (%d lines)\n", in.Path, countLines(data))
	if len(syms) == 0 {
		b.WriteString("(no symbols found)")
		return tool.Result{Content: tool.Truncate(b.String(), tool.MaxOutput)}, nil
	}
	shown := syms
	if len(shown) > maxOutlineSymbols {
		shown = shown[:maxOutlineSymbols]
	}
	for _, s := range shown {
		fmt.Fprintf(&b, "L%d-L%d %s %s", s.Start, s.End, s.Kind, s.Name)
		if s.Doc != "" {
			b.WriteString(": " + s.Doc)
		}
		b.WriteString("\n")
	}
	if len(shown) < len(syms) {
		fmt.Fprintf(&b, "[truncated: %d of %d symbols; use grep for the rest]\n", len(shown), len(syms))
	}
	return tool.Result{Content: tool.Truncate(strings.TrimSuffix(b.String(), "\n"), tool.MaxOutput)}, nil
}

// symbol is one declaration found by outline.
type symbol struct {
	Kind  string // func, method, type, struct, interface, class, enum, trait, impl, mod
	Name  string // "Foo", or "Recv.Foo" for a method (pointer and type parameters dropped)
	Start int    // 1-based first line, including the leading doc comment
	End   int    // 1-based last line
	Doc   string // first non-empty doc line, at most 100 bytes, "" if none
}

// outlineSymbols lists the symbols of data, the content of file, in source
// order. The language comes from the extension of file.
func outlineSymbols(file string, data []byte) ([]symbol, error) {
	syms, _, err := outlineFile(file, data)
	return syms, err
}

// outlineFile is outlineSymbols plus whether the source has syntax errors, so
// the result can warn that a Go outline may be incomplete.
func outlineFile(file string, data []byte) ([]symbol, bool, error) {
	switch ext := strings.ToLower(filepath.Ext(file)); ext {
	case ".go":
		return outlineGo(file, data)
	case ".py":
		return outlinePython(sourceLines(data)), false, nil
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs":
		return outlineLines(sourceLines(data), tsPatterns), false, nil
	case ".rs":
		return outlineLines(sourceLines(data), rustPatterns), false, nil
	case ".sh", ".bash":
		return outlineLines(sourceLines(data), shPatterns), false, nil
	default:
		return nil, false, fmt.Errorf("outline does not support %s", ext)
	}
}

// sourceLines splits data into lines with "\r" dropped, so the patterns do not
// have to allow it. Line numbers count "\n", the same as read.
func sourceLines(data []byte) []string {
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	return lines
}

// countLines counts the lines of data the way read does: every "\n" ends a line
// and a last line without one still counts.
func countLines(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	n := bytes.Count(data, []byte("\n"))
	if data[len(data)-1] != '\n' {
		n++
	}
	return n
}

// cutDoc cuts a doc line to at most 100 bytes.
func cutDoc(s string) string {
	if len(s) > maxOutlineDoc {
		return s[:maxOutlineDoc]
	}
	return s
}

// outlineGo lists the top-level symbols of Go source. A syntax error still
// leaves a partial file: its symbols are returned with bad set, and only a file
// the parser cannot build at all is an error.
func outlineGo(file string, data []byte) ([]symbol, bool, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, data, parser.ParseComments|parser.SkipObjectResolution)
	if f == nil {
		return nil, false, err
	}
	var syms []symbol
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			kind, name := "func", d.Name.Name
			if recv := receiverName(d); recv != "" {
				kind, name = "method", recv+"."+d.Name.Name
			}
			syms = append(syms, goSymbol(kind, name, fset, d.Doc, d.Pos(), d.End()))
		case *ast.GenDecl:
			if d.Tok != token.TYPE {
				continue
			}
			for _, spec := range d.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				kind := "type"
				switch ts.Type.(type) {
				case *ast.StructType:
					kind = "struct"
				case *ast.InterfaceType:
					kind = "interface"
				}
				if d.Lparen.IsValid() { // type ( ... ): each spec has its own doc
					syms = append(syms, goSymbol(kind, ts.Name.Name, fset, ts.Doc, ts.Pos(), ts.End()))
					continue
				}
				doc := d.Doc
				if doc == nil {
					doc = ts.Doc
				}
				syms = append(syms, goSymbol(kind, ts.Name.Name, fset, doc, d.Pos(), d.End()))
			}
		}
	}
	return syms, err != nil, nil
}

// goSymbol builds the symbol of a Go declaration whose range ends at end.
func goSymbol(kind, name string, fset *token.FileSet, doc *ast.CommentGroup, pos, end token.Pos) symbol {
	start := fset.Position(pos).Line
	if doc != nil {
		start = fset.Position(doc.Pos()).Line
	}
	return symbol{Kind: kind, Name: name, Start: start, End: fset.Position(end).Line, Doc: docText(doc)}
}

// receiverName returns the receiver type name of a method, with the pointer and
// the type parameters dropped: (s *Server[T]) -> Server.
func receiverName(d *ast.FuncDecl) string {
	if d.Recv == nil || len(d.Recv.List) == 0 {
		return ""
	}
	return typeName(d.Recv.List[0].Type)
}

func typeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return typeName(t.X)
	case *ast.IndexExpr: // Server[T]
		return typeName(t.X)
	case *ast.IndexListExpr: // Server[T, U]
		return typeName(t.X)
	case *ast.ParenExpr:
		return typeName(t.X)
	}
	return ""
}

// docText returns the first non-empty line of a Go doc comment, cut to 100 bytes.
func docText(doc *ast.CommentGroup) string {
	if doc == nil {
		return ""
	}
	for _, line := range strings.Split(doc.Text(), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return cutDoc(line)
		}
	}
	return ""
}

// linePattern is one declaration form of a regex language: the first capture
// group is the symbol name.
type linePattern struct {
	kind string
	re   *regexp.Regexp
}

var (
	pyClassRe = regexp.MustCompile(`^(\s*)class\s+(\w+)`)
	pyDefRe   = regexp.MustCompile(`^(\s*)(?:async\s+)?def\s+(\w+)`)
	// The first capture group is the quote of the docstring opener.
	pyDocRe = regexp.MustCompile(`^[rR]?("""|''')`)

	tsPatterns = []linePattern{
		{"func", regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:declare\s+)?(?:async\s+)?function\s+(\w+)`)},
		{"class", regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:declare\s+)?(?:abstract\s+)?class\s+(\w+)`)},
		{"interface", regexp.MustCompile(`^(?:export\s+)?(?:declare\s+)?interface\s+(\w+)`)},
		{"type", regexp.MustCompile(`^(?:export\s+)?(?:declare\s+)?type\s+(\w+)\s*=`)},
		{"enum", regexp.MustCompile(`^(?:export\s+)?(?:declare\s+)?enum\s+(\w+)`)},
		{"func", regexp.MustCompile(`^(?:export\s+)?(?:declare\s+)?(?:const|let|var)\s+(\w+)\s*=\s*(?:async\s+)?(?:function\b|\([^)]*\)\s*=>|\w+\s*=>)`)},
	}
	rustPatterns = []linePattern{
		{"impl", regexp.MustCompile(`^\s*(?:pub\s+)?impl(?:<[^>]*>)?\s+(?:.+?\s+for\s+)?(\w+)`)},
		{"func", regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?(?:const\s+)?(?:unsafe\s+)?fn\s+(\w+)`)},
		{"struct", regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?struct\s+(\w+)`)},
		{"enum", regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?enum\s+(\w+)`)},
		{"trait", regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:unsafe\s+)?trait\s+(\w+)`)},
		{"type", regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?type\s+(\w+)`)},
		{"mod", regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?mod\s+(\w+)`)},
	}
	shPatterns = []linePattern{
		{"func", regexp.MustCompile(`^(\w+)\s*\(\)\s*\{`)},
		{"func", regexp.MustCompile(`^function\s+(\w+)`)},
	}
)

// outlineLines lists the symbols of a brace or shell language: every line is
// matched against the patterns in order, End balances its braces, and a function
// inside a class, impl or trait becomes a method.
func outlineLines(lines []string, pats []linePattern) []symbol {
	var syms []symbol
	for i, line := range lines {
		for _, p := range pats {
			m := p.re.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			doc, start := aboveDoc(lines, i+1)
			if start == 0 {
				start = i + 1
			}
			syms = append(syms, symbol{Kind: p.kind, Name: m[1], Start: start, End: braceEnd(lines, i+1), Doc: doc})
			break
		}
	}
	nestMethods(syms)
	return syms
}

// outlinePython lists the classes and functions of Python source, with a
// docstring as the doc.
func outlinePython(lines []string) []symbol {
	var syms []symbol
	for i, line := range lines {
		if m := pyClassRe.FindStringSubmatch(line); m != nil {
			indent := pyIndent(m[1])
			syms = append(syms, symbol{Kind: "class", Name: m[2], Start: i + 1, End: pyEnd(lines, i+1, indent), Doc: pyDoc(lines, i+1)})
			continue
		}
		if m := pyDefRe.FindStringSubmatch(line); m != nil {
			indent := pyIndent(m[1])
			syms = append(syms, symbol{Kind: "func", Name: m[2], Start: i + 1, End: pyEnd(lines, i+1, indent), Doc: pyDoc(lines, i+1)})
		}
	}
	nestMethods(syms)
	return syms
}

// pyIndent counts the leading blanks of a Python line.
func pyIndent(s string) int {
	n := 0
	for _, r := range s {
		if r != ' ' && r != '\t' {
			break
		}
		n++
	}
	return n
}

// pyEnd returns the last line of a Python block starting at line with the given
// indentation: the last non-blank line before a line indented the same or less,
// or the end of the file.
func pyEnd(lines []string, line, indent int) int {
	end := line
	for i := line; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		if pyIndent(lines[i]) <= indent {
			break
		}
		end = i + 1
	}
	return end
}

// pyDoc returns the first line of the docstring that opens the Python block at
// line: the text after the quotes of the opener, or the next non-empty line when
// the opener carries no text.
func pyDoc(lines []string, line int) string {
	for i := line; i < len(lines); i++ {
		text := strings.TrimSpace(lines[i])
		if text == "" {
			continue
		}
		m := pyDocRe.FindStringSubmatch(text)
		if m == nil {
			return ""
		}
		quote := m[1]
		if rest := strings.TrimSpace(strings.TrimSuffix(text[len(m[0]):], quote)); rest != "" {
			return cutDoc(rest)
		}
		for j := i + 1; j < len(lines); j++ {
			body := strings.TrimSpace(lines[j])
			if body == "" {
				continue
			}
			return cutDoc(strings.TrimSpace(strings.TrimSuffix(body, quote)))
		}
		return ""
	}
	return ""
}

// braceEnd returns the last line of a brace-delimited declaration starting at
// line: braces are counted from there until they balance. A first line without a
// "{" before a ";" or its end has no body (type X = Y;). A declaration still
// open after maxOutlineScan lines gives up and ends where it starts.
//
// shortcut: braces inside strings and comments are counted too.
func braceEnd(lines []string, line int) int {
	first := lines[line-1]
	open := strings.IndexByte(first, '{')
	if open < 0 {
		return line
	}
	if semi := strings.IndexByte(first, ';'); semi >= 0 && semi < open {
		return line
	}
	bal := 0
	for i := line - 1; i < len(lines); i++ {
		if i >= line-1+maxOutlineScan {
			return line
		}
		for _, c := range lines[i] {
			switch c {
			case '{':
				bal++
			case '}':
				bal--
			}
		}
		if bal <= 0 {
			return i + 1
		}
	}
	return len(lines)
}

// commentMarkers open (or, for "*/", close) a comment line of a brace or shell
// language; the longest is tried first.
var commentMarkers = []string{"///", "//!", "/**", "*/", "/*", "//", "*", "#"}

// aboveDoc returns the stripped text of the comment block directly above line
// (no blank line between) and the first line of that block, or 0 when there is
// none.
func aboveDoc(lines []string, line int) (string, int) {
	var block []string
	first := 0
	for i := line - 2; i >= 0; i-- {
		text := strings.TrimSpace(lines[i])
		if text == "" || !hasCommentMarker(text) {
			break
		}
		block = append([]string{stripCommentMarker(text)}, block...)
		first = i + 1
	}
	for _, text := range block {
		if text != "" {
			return cutDoc(text), first
		}
	}
	return "", 0
}

func hasCommentMarker(s string) bool {
	return slices.ContainsFunc(commentMarkers, func(m string) bool { return strings.HasPrefix(s, m) })
}

func stripCommentMarker(s string) string {
	for _, m := range commentMarkers {
		if strings.HasPrefix(s, m) {
			s = s[len(m):]
			break
		}
	}
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "*/"))
}

// ownerKinds are the symbols a function inside them is a method of.
var ownerKinds = []string{"class", "impl", "trait"}

// nestMethods turns every function inside an earlier class, impl or trait into a
// method named after its owner.
func nestMethods(syms []symbol) {
	for i := range syms {
		if syms[i].Kind != "func" {
			continue
		}
		for j := 0; j < i; j++ {
			owner := syms[j]
			if !slices.Contains(ownerKinds, owner.Kind) ||
				syms[i].Start < owner.Start || syms[i].Start > owner.End {
				continue
			}
			syms[i].Kind = "method"
			syms[i].Name = owner.Name + "." + syms[i].Name
			break
		}
	}
}

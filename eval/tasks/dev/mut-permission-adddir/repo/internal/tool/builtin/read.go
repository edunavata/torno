package builtin

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

const (
	maxReadLines        = 2000
	maxLineChars        = 2000
	maxUnboundedRead    = 10 << 20 // bytes; larger files need offset/limit
	maxAmbiguousSymbols = 5        // matches listed before an ambiguous symbol error says "..."
	readSchema          = `{"type":"object","properties":{"path":{"type":"string","description":"File path, absolute or relative to the working directory"},"offset":{"type":"integer","description":"First line to read, 1-based (default 1)"},"limit":{"type":"integer","description":"Max lines to read (default and max 2000)"},"symbol":{"type":"string","description":"Name of a function, method (Recv.Name) or type, as listed by outline; reads only its lines"}},"required":["path"]}`
)

// Read returns numbered lines of a text file.
type Read struct {
	root  string
	state *FileState
}

// NewRead returns a read tool resolving relative paths against root. Every file
// it reads is recorded in state (may be nil) so edit and write can detect changes.
func NewRead(root string, state *FileState) *Read { return &Read{root: root, state: state} }

type readInput struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
	Symbol string `json:"symbol"`
}

func (*Read) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: "read", Description: "Read a text file with numbered lines. Use offset and limit for large files (max 2000 lines per call). Pass symbol (a name from outline) to read only that declaration.", Schema: json.RawMessage(readSchema)}
}

func (*Read) ReadOnly() bool { return true }

// PermissionKey is the clean absolute path of the file.
func (r *Read) PermissionKey(input json.RawMessage) string {
	var in readInput
	_ = json.Unmarshal(input, &in)
	return resolve(r.root, in.Path)
}

func (r *Read) Run(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var in readInput
	if err := parse(input, &in); err != nil {
		return errResult("%v", err)
	}
	if in.Path == "" {
		return errResult("path is required")
	}
	if in.Symbol != "" && (in.Offset > 0 || in.Limit > 0) {
		return errResult("symbol cannot be combined with offset or limit")
	}
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	file := resolve(r.root, in.Path)
	f, err := os.Open(file)
	if err != nil {
		return errResult("%v", err)
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > maxUnboundedRead && in.Offset <= 0 && in.Limit <= 0 {
		if in.Symbol != "" {
			return errResult("%s is %d bytes; outline and symbol are not available for it; use grep", file, info.Size())
		}
		return errResult("%s is %d bytes; pass offset/limit to read part of it or use grep", file, info.Size())
	}
	if isBinary(file) {
		return errResult("%s is a binary file; read only handles text files", file)
	}
	if in.Symbol != "" {
		data, err := io.ReadAll(f)
		if err != nil {
			return errResult("%v", err)
		}
		r.state.recordData(realFile(file), data)
		return r.symbolResult(file, data, in.Symbol)
	}
	offset := max(in.Offset, 1)
	limit := in.Limit
	if limit <= 0 || limit > maxReadLines {
		limit = maxReadLines
	}
	var b strings.Builder
	total, shown := 0, 0
	h := sha256.New()
	br := bufio.NewReader(io.TeeReader(f, h)) // the loop below reads to EOF
	for {
		line, rerr := br.ReadString('\n')
		if line != "" || rerr == nil {
			total++
			if total >= offset && shown < limit {
				b.WriteString(numberedLine(total, line))
				shown++
			}
			if total&0xfff == 0 {
				if err := ctx.Err(); err != nil {
					return tool.Result{}, err
				}
			}
		}
		if rerr != nil {
			if rerr != io.EOF {
				return errResult("%v", rerr)
			}
			break
		}
	}
	r.state.record(realFile(file), h.Sum(nil))
	if total == 0 {
		return tool.Result{Content: "(empty file)"}, nil
	}
	if offset > total {
		return errResult("offset %d is past the end of the file (%d lines)", offset, total)
	}
	out := strings.TrimSuffix(b.String(), "\n")
	if offset-1+shown < total {
		out += "\n" + tool.Marker(shown, total)
	}
	return tool.Result{Content: tool.Truncate(out, tool.MaxOutput)}, nil
}

// symbolResult returns the numbered lines of the one symbol named name in data,
// the whole content of file.
func (r *Read) symbolResult(file string, data []byte, name string) (tool.Result, error) {
	syms, err := outlineSymbols(file, data)
	if err != nil {
		return errResult("%v", err)
	}
	matches := matchSymbols(syms, name)
	switch {
	case len(matches) == 0:
		return notFound(name, file)
	case len(matches) > 1:
		return errResult("%s", ambiguousSymbol(name, matches))
	}
	lines := splitLines(data)
	start, end := max(matches[0].Start, 1), min(matches[0].End, len(lines))
	if end < start {
		return notFound(name, file)
	}
	total := end - start + 1
	shown := min(total, maxReadLines)
	var b strings.Builder
	for i := range shown {
		b.WriteString(numberedLine(start+i, lines[start-1+i]))
	}
	out := strings.TrimSuffix(b.String(), "\n")
	if shown < total {
		out += "\n" + tool.Marker(shown, total)
	}
	return tool.Result{Content: tool.Truncate(out, tool.MaxOutput)}, nil
}

func notFound(name, file string) (tool.Result, error) {
	return errResult("symbol %q not found in %s; run outline to list its symbols", name, file)
}

// matchSymbols returns the symbols a symbol name matches: a name with a dot is
// matched against Name exactly (Server.Start), and a bare name against Name or
// the part of a method name after its last dot (Start finds Server.Start).
func matchSymbols(syms []symbol, name string) []symbol {
	qualified := strings.Contains(name, ".")
	var matches []symbol
	for _, s := range syms {
		base := s.Name
		if i := strings.LastIndexByte(base, '.'); i >= 0 {
			base = base[i+1:]
		}
		if s.Name == name || (!qualified && base == name) {
			matches = append(matches, s)
		}
	}
	return matches
}

// ambiguousSymbol explains an ambiguous symbol name: the first matches in source
// order and how to tell them apart.
func ambiguousSymbol(name string, matches []symbol) string {
	unique, seen := true, map[string]bool{}
	for _, m := range matches {
		if seen[m.Name] {
			unique = false
		}
		seen[m.Name] = true
	}
	hint := "use the qualified name"
	if !unique {
		hint = "read it with offset and limit"
	}
	shown := matches
	if len(shown) > maxAmbiguousSymbols {
		shown = shown[:maxAmbiguousSymbols]
	}
	var b strings.Builder
	for i, m := range shown {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%s (L%d-L%d)", m.Name, m.Start, m.End)
	}
	if len(shown) < len(matches) {
		b.WriteString(", ...")
	}
	return fmt.Sprintf("symbol %q is ambiguous: %s; %s", name, b.String(), hint)
}

// readContent renders data the way the read tool shows a file read without
// offset or limit: numbered lines, at most maxReadLines of them, cut at
// maxLineChars, and the same byte cap. When lines are left out it ends with a
// note saying how many and how to read them. It is used to show a file in an
// error message; read itself streams the file instead.
func readContent(data []byte) string {
	if len(data) == 0 {
		return "(empty file)"
	}
	lines := splitLines(data)
	shown := min(len(lines), maxReadLines)
	var b strings.Builder
	for i := range shown {
		b.WriteString(numberedLine(i+1, lines[i]))
	}
	out := strings.TrimSuffix(b.String(), "\n")
	if shown < len(lines) {
		out += fmt.Sprintf("\n[%d of %d lines shown, %d left out; read with offset/limit shows the rest]", shown, len(lines), len(lines)-shown)
	}
	return tool.Truncate(out, tool.MaxOutput)
}

// numberedLine formats one line the way read shows it: its real line number, a
// tab and its text, cut at maxLineChars. line may end in "\n".
func numberedLine(n int, line string) string {
	line = strings.TrimSuffix(line, "\n")
	if len(line) > maxLineChars {
		line = line[:maxLineChars] + "…"
	}
	return fmt.Sprintf("%6d\t%s\n", n, line)
}

// splitLines splits data into lines the way read numbers them: every "\n" ends a
// line, a last line without one still counts, and a trailing "\n" adds none.
func splitLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	lines := strings.Split(string(data), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

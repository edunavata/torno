package watch

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/edunavata/torno/internal/llm"
)

// ANSI codes, only ever written when colors are on.
const (
	ansiReset     = "\033[0m"
	ansiDim       = "\033[2m"
	ansiGreen     = "\033[32m"
	ansiRed       = "\033[31m"
	ansiBoldGreen = "\033[1;32m"
)

// painter wraps text in ANSI colors when the output is styled.
type painter struct{ color bool }

func (p painter) paint(code, s string) string {
	if !p.color {
		return s
	}
	return code + s + ansiReset
}

func (p painter) dim(s string) string       { return p.paint(ansiDim, s) }
func (p painter) green(s string) string     { return p.paint(ansiGreen, s) }
func (p painter) red(s string) string       { return p.paint(ansiRed, s) }
func (p painter) boldGreen(s string) string { return p.paint(ansiBoldGreen, s) }

// maxToolJSON is how much of an unknown tool's arguments one line shows.
const maxToolJSON = 100

// splitLines splits s into lines without a trailing empty one.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimRight(s, "\n"), "\n")
}

// head returns the first n lines of s and how many were left out.
func head(s string, n int) (shown []string, extra int) {
	ls := splitLines(s)
	if len(ls) <= n {
		return ls, 0
	}
	return ls[:n], len(ls) - n
}

// cut shortens s to at most n runes, marking the cut with an ellipsis.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// compactJSON returns the compact form of raw, or its raw text when it is not
// valid JSON (a malformed tool call keeps its arguments as a JSON string).
func compactJSON(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		return string(raw)
	}
	return b.String()
}

// toolSummary is the one-line argument summary of a tool call: the command for
// bash, the path for the file tools, and compact JSON cut to maxToolJSON
// otherwise.
func toolSummary(c llm.ToolCall) string {
	switch c.Name {
	case "bash":
		var v struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(c.Input, &v) == nil && v.Command != "" {
			return v.Command
		}
	case "read", "edit", "write":
		var v struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(c.Input, &v) == nil && v.Path != "" {
			return v.Path
		}
	}
	return cut(compactJSON(c.Input), maxToolJSON)
}

// blockLines writes lines with prefix on the first one and an indent of the
// same width after.
func blockLines(w io.Writer, prefix string, ls []string) {
	indent := strings.Repeat(" ", len(prefix))
	for i, l := range ls {
		if i == 0 {
			io.WriteString(w, prefix+l+"\n")
			continue
		}
		io.WriteString(w, indent+l+"\n")
	}
}

// lineStream streams text line by line, styling it and stopping after max
// lines (0 means no limit). A partial last line is written as it comes, so the
// text appears live; max is only checked at the start of a new line.
type lineStream struct {
	w     io.Writer
	style func(string) string
	max   int
	lines int
	over  bool // a partial line is already on screen
}

func newLineStream(w io.Writer, style func(string) string, max int) *lineStream {
	return &lineStream{w: w, style: style, max: max}
}

// write streams text, cutting the block once max lines have been completed.
func (s *lineStream) write(text string) {
	for len(text) > 0 && !s.done() {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			io.WriteString(s.w, s.style(text))
			s.over = true
			return
		}
		io.WriteString(s.w, s.style(text[:i]))
		io.WriteString(s.w, "\n")
		s.lines++
		s.over = false
		text = text[i+1:]
	}
}

// done reports whether the block is cut and no line is in progress.
func (s *lineStream) done() bool {
	return s.max > 0 && s.lines >= s.max && !s.over
}

// flush ends any line in progress so the next block starts on its own line.
func (s *lineStream) flush() {
	if s.over {
		io.WriteString(s.w, "\n")
		s.lines++
		s.over = false
	}
}

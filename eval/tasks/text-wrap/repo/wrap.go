// Package wrap wraps text to a display width.
package wrap

import "strings"

// Wrap wraps s so that every line is at most width bytes long, splitting it
// at spaces.
func Wrap(s string, width int, opts Opts) string {
	// TODO(T225): Wrap only splits on spaces and counts bytes; the display
	// width, new lines, tabs, indentation, long words and justification are
	// not handled yet.
	words := strings.Fields(s)
	if len(words) == 0 {
		return ""
	}
	var b strings.Builder
	line := ""
	for _, w := range words {
		switch {
		case line == "":
			line = w
		case len(line)+1+len(w) <= width:
			line += " " + w
		default:
			b.WriteString(line)
			b.WriteByte('\n')
			line = w
		}
	}
	b.WriteString(line)
	return b.String()
}

package tool

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxOutput is the maximum number of bytes of tool output shown to the model.
const MaxOutput = 30000

// Marker is the actionable truncation notice: shown of total lines.
func Marker(shown, total int) string {
	return fmt.Sprintf("[truncated: %d of %d lines; use offset/limit or a more specific pattern]", shown, total)
}

// Truncate cuts s to at most max bytes on a line boundary and appends Marker.
func Truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := s[:max]
	if i := strings.LastIndexByte(cut, '\n'); i > 0 {
		cut = cut[:i]
	} else {
		for len(cut) > 0 && !utf8.RuneStart(s[len(cut)]) {
			cut = cut[:len(cut)-1]
		}
	}
	total := strings.Count(strings.TrimSuffix(s, "\n"), "\n") + 1
	return cut + "\n" + Marker(strings.Count(cut, "\n")+1, total)
}

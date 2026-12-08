package diff

import "strings"

// splitLines splits text into lines at each newline. Every line keeps its
// terminator, and the last line has none when text does not end with a
// newline. The empty text has no lines.
func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	var lines []string
	for {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			return append(lines, text)
		}
		lines = append(lines, text[:i+1])
		text = text[i+1:]
		if text == "" {
			return lines
		}
	}
}

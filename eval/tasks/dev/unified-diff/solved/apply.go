package diff

import (
	"fmt"
	"strconv"
	"strings"
)

// hunkLine is one line of a hunk body: its prefix, its text without the
// terminator, and whether its text ends with a newline.
type hunkLine struct {
	prefix byte
	text   string
	eol    bool
}

// patchHunk is one parsed hunk of a patch.
type patchHunk struct {
	oldStart int
	oldCount int
	newStart int
	newCount int
	lines    []hunkLine
}

// Apply applies the unified diff patch to original and returns the result.
// It returns an error when the patch is not a unified diff, and ErrMismatch
// wrapped in an error that names the hunk when a hunk does not apply to
// original. The result is empty whenever it returns an error.
func Apply(original, patch string) (string, error) {
	hunks, err := parsePatch(patch)
	if err != nil {
		return "", err
	}
	old := splitLines(original)
	var b strings.Builder
	pos := 0
	for i, h := range hunks {
		var oldSide, newSide []hunkLine
		for _, l := range h.lines {
			if l.prefix != '+' {
				oldSide = append(oldSide, l)
			}
			if l.prefix != '-' {
				newSide = append(newSide, l)
			}
		}
		if len(oldSide) != h.oldCount || len(newSide) != h.newCount {
			return "", fmt.Errorf("diff: hunk %d: the header says %d,%d lines, the body has %d,%d",
				i+1, h.oldCount, h.newCount, len(oldSide), len(newSide))
		}
		at := h.oldStart
		if h.oldCount > 0 {
			at = h.oldStart - 1
		}
		if at < pos || at+len(oldSide) > len(old) {
			return "", mismatchError(i + 1)
		}
		for k, l := range oldSide {
			if old[at+k] != lineText(l) {
				return "", mismatchError(i + 1)
			}
		}
		b.WriteString(strings.Join(old[pos:at], ""))
		for _, l := range newSide {
			b.WriteString(lineText(l))
		}
		pos = at + len(oldSide)
	}
	b.WriteString(strings.Join(old[pos:], ""))
	return b.String(), nil
}

// mismatchError returns the error of a hunk that does not apply to the text
// it is applied to.
func mismatchError(n int) error {
	return fmt.Errorf("diff: hunk %d: %w", n, ErrMismatch)
}

// lineText returns the line as it appears in a text.
func lineText(l hunkLine) string {
	if l.eol {
		return l.text + "\n"
	}
	return l.text
}

// parsePatch parses the hunks of a patch.
func parsePatch(patch string) ([]patchHunk, error) {
	if patch == "" {
		return nil, nil
	}
	var hunks []patchHunk
	for _, raw := range splitLines(patch) {
		line := strings.TrimSuffix(raw, "\n")
		switch {
		case strings.HasPrefix(line, "@@"):
			h, err := parseHunkHeader(line)
			if err != nil {
				return nil, err
			}
			hunks = append(hunks, h)
		case line == noNewline:
			if len(hunks) == 0 || len(hunks[len(hunks)-1].lines) == 0 {
				return nil, fmt.Errorf("diff: %q without a line before it", noNewline)
			}
			last := len(hunks) - 1
			hunks[last].lines[len(hunks[last].lines)-1].eol = false
		case line != "" && (line[0] == ' ' || line[0] == '-' || line[0] == '+'):
			if len(hunks) == 0 {
				return nil, fmt.Errorf("diff: line %q before the first hunk", line)
			}
			last := len(hunks) - 1
			hunks[last].lines = append(hunks[last].lines,
				hunkLine{prefix: line[0], text: line[1:], eol: true})
		default:
			return nil, fmt.Errorf("diff: unknown line %q", line)
		}
	}
	return hunks, nil
}

// parseHunkHeader parses a hunk header line, "@@ -a,b +c,d @@", where ",b"
// and ",d" may be missing for a count of 1.
func parseHunkHeader(line string) (patchHunk, error) {
	bad := func() (patchHunk, error) {
		return patchHunk{}, fmt.Errorf("diff: bad hunk header %q", line)
	}
	rest, ok := strings.CutPrefix(line, "@@ -")
	if !ok {
		return bad()
	}
	oldStart, oldCount, rest, err := parseHeaderRange(rest)
	if err != nil {
		return bad()
	}
	rest, ok = strings.CutPrefix(rest, " +")
	if !ok {
		return bad()
	}
	newStart, newCount, rest, err := parseHeaderRange(rest)
	if err != nil {
		return bad()
	}
	rest, ok = strings.CutPrefix(rest, " @@")
	if !ok || rest != "" {
		return bad()
	}
	return patchHunk{oldStart: oldStart, oldCount: oldCount, newStart: newStart, newCount: newCount}, nil
}

// parseHeaderRange parses "start", "start,count" or "start," and returns the
// rest of the header.
func parseHeaderRange(s string) (start, count int, rest string, err error) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, 0, "", fmt.Errorf("diff: no line number in %q", s)
	}
	start, err = strconv.Atoi(s[:i])
	if err != nil {
		return 0, 0, "", err
	}
	rest = s[i:]
	count = 1
	if strings.HasPrefix(rest, ",") {
		j := 1
		for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
			j++
		}
		if j == 1 {
			return 0, 0, "", fmt.Errorf("diff: no line count in %q", s)
		}
		count, err = strconv.Atoi(rest[1:j])
		if err != nil {
			return 0, 0, "", err
		}
		rest = rest[j:]
	}
	return start, count, rest, nil
}

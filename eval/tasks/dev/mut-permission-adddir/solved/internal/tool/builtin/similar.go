package builtin

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// Limits of the closest-match hint a failed edit returns.
const (
	similarThreshold    = 0.6  // a window below this ratio is not reported
	similarContext      = 5    // lines of context shown around the window
	maxSimilarSnippet   = 40   // lines shown at most
	maxSimilarFileLines = 2000 // a file with more lines skips the search
	maxSimilarOldLines  = 200  // an old_string with more lines skips the search
	maxSimilarOldBytes  = 4096 // a longer old_string skips the search
	maxSimilarWindows   = 64   // windows whose ratio is computed at most
)

// ratio scores how similar a and b are, from 0 to 1, like Python's difflib
// SequenceMatcher.ratio(): twice the characters in matching blocks over the
// total number of characters. Two empty strings are identical.
func ratio(a, b string) float64 {
	total := len(a) + len(b)
	if total == 0 {
		return 1
	}
	return 2 * float64(matchingChars(a, b)) / float64(total)
}

// matchingChars counts the characters difflib's matching blocks pair up: the
// longest common substring, then the same on both sides of it.
func matchingChars(a, b string) int {
	i, j, n := longestMatch(a, b)
	if n == 0 {
		return 0
	}
	return n + matchingChars(a[:i], b[:j]) + matchingChars(a[i+n:], b[j+n:])
}

// longestMatch returns the start in a, the start in b and the length of the
// longest common substring of a and b.
func longestMatch(a, b string) (int, int, int) {
	prev, cur := make([]int32, len(b)+1), make([]int32, len(b)+1)
	best, bestA, bestB := 0, 0, 0
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			if a[i-1] != b[j-1] {
				cur[j] = 0
				continue
			}
			n := prev[j-1] + 1
			cur[j] = n
			if int(n) > best {
				best, bestA, bestB = int(n), i-int(n), j-int(n)
			}
		}
		prev, cur = cur, prev
		if best == len(b) {
			break // the whole of b matched; nothing longer exists
		}
	}
	return bestA, bestB, best
}

// textLine is one line of a file: its text without the line terminator, and its
// raw bytes as they appear in the file, terminator included.
type textLine struct {
	text string
	raw  string
}

// linesOf splits s into lines the way read numbers them: every "\n" ends a
// line, a last line without one still counts, and a trailing "\n" adds none.
func linesOf(s string) []textLine {
	if s == "" {
		return nil
	}
	parts := strings.SplitAfter(s, "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	out := make([]textLine, len(parts))
	for i, p := range parts {
		out[i] = textLine{text: strings.TrimSuffix(strings.TrimSuffix(p, "\n"), "\r"), raw: p}
	}
	return out
}

func trimTrailing(s string) string { return strings.TrimRight(s, " \t\r\v\f") }

// splitIndent splits a line into its text and its leading whitespace.
func splitIndent(s string) (string, string) {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return s[i:], s[:i]
}

// lineDelta reports whether a file line differs from the old_string line only
// in trailing whitespace and indentation, and returns the indentation
// difference: dir 1 means the file line is indented deeper by extra, dir -1
// means it is shallower by extra.
func lineDelta(want, got string) (extra string, dir int, ok bool) {
	want, got = trimTrailing(want), trimTrailing(got)
	if want == got {
		return "", 0, true
	}
	wantBody, wantIndent := splitIndent(want)
	gotBody, gotIndent := splitIndent(got)
	if wantBody != gotBody {
		return "", 0, false
	}
	switch {
	case strings.HasPrefix(gotIndent, wantIndent):
		return gotIndent[len(wantIndent):], 1, true
	case strings.HasPrefix(wantIndent, gotIndent):
		return wantIndent[len(gotIndent):], -1, true
	}
	return "", 0, false
}

// regionDelta reports whether a region of the file matches oldLines when only
// trailing whitespace and one uniform indentation difference are ignored, and
// returns that difference. A blank line only has to be blank: its indentation
// never contributes to the difference.
func regionDelta(region []textLine, oldLines []string) (extra string, dir int, ok bool) {
	first := true
	for i, want := range oldLines {
		got := region[i].text
		if trimTrailing(want) == "" {
			if trimTrailing(got) != "" {
				return "", 0, false
			}
			continue
		}
		e, d, lineOK := lineDelta(want, got)
		if !lineOK {
			return "", 0, false
		}
		if first {
			extra, dir, first = e, d, false
			continue
		}
		if e != extra || d != dir {
			return "", 0, false
		}
	}
	return extra, dir, true
}

// reindent keeps the file's own indentation: it adds extra to every non-blank
// line of s (dir 1) or removes it (dir -1).
func reindent(s, extra string, dir int) string {
	if extra == "" || dir == 0 {
		return s
	}
	lines := strings.SplitAfter(s, "\n")
	for i, l := range lines {
		if strings.TrimRight(l, " \t\r\v\f\n") == "" {
			continue
		}
		if dir > 0 {
			lines[i] = extra + l
		} else if strings.HasPrefix(l, extra) {
			lines[i] = l[len(extra):]
		}
	}
	return strings.Join(lines, "")
}

// tolerantEdit is a region of a file that matches old_string when only trailing
// whitespace on each line and one uniform difference in leading indentation are
// ignored.
type tolerantEdit struct {
	start, end int    // byte range of the region in the file
	extra      string // the indentation difference
	dir        int    // 1: the file is deeper by extra; -1: it is shallower
	regions    int    // regions of the file that match this way
}

// findTolerant looks for the regions of content that match old when only
// trailing whitespace and a uniform indentation difference are ignored. It
// stops counting at two regions, which is all edit needs to distinguish "one
// region" from "ambiguous".
func findTolerant(ctx context.Context, content, old string) (tolerantEdit, error) {
	fileLines := linesOf(content)
	oldLines := splitLines([]byte(toStyle(old, false)))
	if len(oldLines) == 0 || len(fileLines) < len(oldLines) {
		return tolerantEdit{}, nil
	}
	offsets := make([]int, len(fileLines)+1)
	for i, l := range fileLines {
		offsets[i+1] = offsets[i] + len(l.raw)
	}
	var found tolerantEdit
	for i := 0; i+len(oldLines) <= len(fileLines); i++ {
		if i&0xff == 0 {
			if err := ctx.Err(); err != nil {
				return tolerantEdit{}, err
			}
		}
		extra, dir, ok := regionDelta(fileLines[i:i+len(oldLines)], oldLines)
		if !ok {
			continue
		}
		found.regions++
		if found.regions == 1 {
			found.start, found.end, found.extra, found.dir = offsets[i], offsets[i+len(oldLines)], extra, dir
		}
		if found.regions == 2 {
			break
		}
	}
	return found, nil
}

// apply replaces the matched region of content with newString re-indented like
// the file, keeping the line ending the region ended with.
func (t tolerantEdit) apply(content, newString string, crlf bool) string {
	repl := reindent(toStyle(newString, crlf), t.extra, t.dir)
	if strings.HasSuffix(content[:t.end], "\n") && !strings.HasSuffix(repl, "\n") {
		repl += toStyle("\n", crlf)
	}
	return content[:t.start] + repl + content[t.end:]
}

// containsText reports whether content already holds s, in the file's own line
// ending style or as it was sent.
func containsText(content, s string, crlf bool) bool {
	if s == "" {
		return false
	}
	if strings.Contains(content, s) {
		return true
	}
	if styled := toStyle(s, crlf); styled != s {
		return strings.Contains(content, styled)
	}
	return false
}

// editNotFound is the error of an edit whose old_string was not found. Its
// first sentence never changes; the rest says whether new_string already occurs
// in the file and which lines come closest to old_string.
func editNotFound(ctx context.Context, file, content, old, newString string, crlf bool, tolerantRegions int) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "old_string not found in %s; it must match exactly, whitespace and indentation included", file)
	if tolerantRegions > 1 {
		fmt.Fprintf(&b, "; %d or more regions match ignoring trailing whitespace and indentation, so none was applied", tolerantRegions)
	}
	if containsText(content, newString, crlf) {
		b.WriteString("; new_string already appears in the file, so the edit may already be applied")
	}
	hint, err := closestHint(ctx, content, old)
	if err != nil {
		return "", err
	}
	b.WriteString(hint)
	return b.String(), nil
}

// closestHint names the lines of content most similar to old, or says why no
// similar lines were found.
func closestHint(ctx context.Context, content, old string) (string, error) {
	fileLines := linesOf(content)
	oldLines := splitLines([]byte(toStyle(old, false)))
	switch {
	case len(fileLines) > maxSimilarFileLines:
		return fmt.Sprintf("\nsimilarity search skipped: the file is %d lines (over %d)", len(fileLines), maxSimilarFileLines), nil
	case len(oldLines) > maxSimilarOldLines:
		return fmt.Sprintf("\nsimilarity search skipped: old_string is %d lines (over %d)", len(oldLines), maxSimilarOldLines), nil
	case len(old) > maxSimilarOldBytes:
		return fmt.Sprintf("\nsimilarity search skipped: old_string is %d bytes (over %d)", len(old), maxSimilarOldBytes), nil
	case len(oldLines) == 0 || len(fileLines) < len(oldLines):
		return "\nno similar lines found: the file has fewer lines than old_string", nil
	}
	start, score, found, err := closestWindow(ctx, fileLines, strings.Join(oldLines, "\n"), len(oldLines))
	if err != nil {
		return "", err
	}
	if !found {
		return "\nno similar lines found", nil
	}
	if score < similarThreshold {
		return fmt.Sprintf("\nno similar lines found (best similarity %.2f, below %.2f)", score, similarThreshold), nil
	}
	return fmt.Sprintf("\nclosest match (similarity %.2f), lines %d-%d:\n%s",
		score, start+1, start+len(oldLines), snippet(fileLines, start, len(oldLines))), nil
}

// snippet returns the numbered lines of fileLines around the window that
// starts at start and is n lines long, with context, at most maxSimilarSnippet
// lines in total.
func snippet(fileLines []textLine, start, n int) string {
	from := max(start-similarContext, 0)
	to := min(start+n+similarContext, len(fileLines))
	if to-from > maxSimilarSnippet {
		to = from + maxSimilarSnippet
	}
	var b strings.Builder
	for i := from; i < to; i++ {
		b.WriteString(numberedLine(i+1, fileLines[i].raw))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// windowBound is a window of fileLines that may be similar to old_string,
// with the cheap upper bound on its ratio.
type windowBound struct {
	line  int
	bound float64
}

// closestWindow returns the 0-based line index, the ratio and whether any
// window was scored for the window of n consecutive lines of fileLines most
// similar to oldNorm, the LF-normalized old_string.
//
// Scoring a window exactly costs a comparison of every byte of the window
// with every byte of oldNorm, so the cheap byte-count bound of every window
// is computed first, and only the maxSimilarWindows highest bounds are scored,
// in bound order, stopping as soon as no bound can beat the best ratio. Windows
// below the threshold are never scored: for a byte, at most the smaller of the
// two counts can be matched.
func closestWindow(ctx context.Context, fileLines []textLine, oldNorm string, n int) (int, float64, bool, error) {
	if n <= 0 || len(fileLines) < n {
		return 0, 0, false, nil
	}
	oldCount := byteCounts(oldNorm)
	var win [256]int
	sum := 0
	for i := range n {
		sum += addLine(&win, fileLines[i])
	}
	win['\n'] = n - 1
	windows := make([]windowBound, 0, len(fileLines)-n+1)
	for i := 0; ; i++ {
		if i&0xff == 0 {
			if err := ctx.Err(); err != nil {
				return 0, 0, false, err
			}
		}
		bound := 2 * float64(matchedBound(&oldCount, &win)) / float64(len(oldNorm)+sum+n-1)
		if bound >= similarThreshold {
			windows = append(windows, windowBound{line: i, bound: bound})
		}
		if i+n >= len(fileLines) {
			break
		}
		sum -= subLine(&win, fileLines[i])
		sum += addLine(&win, fileLines[i+n])
	}
	sort.Slice(windows, func(a, b int) bool {
		if windows[a].bound != windows[b].bound {
			return windows[a].bound > windows[b].bound
		}
		return windows[a].line < windows[b].line
	})
	if len(windows) > maxSimilarWindows {
		windows = windows[:maxSimilarWindows]
	}
	start, score, found := 0, 0.0, false
	for _, w := range windows {
		if err := ctx.Err(); err != nil {
			return 0, 0, false, err
		}
		// The bound is an upper bound on the ratio, so once it is below the
		// best ratio the later windows, which have no higher bound, cannot
		// beat it either.
		if w.bound < score {
			break
		}
		// A window that can only tie the best ratio is not scored: the lowest
		// line wins a tie, and this one starts later.
		if w.bound == score && w.line > start {
			continue
		}
		texts := make([]string, n)
		for k := range n {
			texts[k] = fileLines[w.line+k].text
		}
		r := ratio(oldNorm, strings.Join(texts, "\n"))
		if r > score || (r == score && r > 0 && w.line < start) {
			start, score, found = w.line, r, true
		}
	}
	return start, score, found, nil
}

// byteCounts counts the bytes of s.
func byteCounts(s string) [256]int {
	var f [256]int
	for i := 0; i < len(s); i++ {
		f[s[i]]++
	}
	return f
}

// matchedBound is an upper bound on the characters that two byte counts can
// match: per byte, at most the smaller of the two counts.
func matchedBound(a, b *[256]int) int {
	n := 0
	for c := range a {
		n += min(a[c], b[c])
	}
	return n
}

// addLine counts the text of line in f and returns the bytes it added.
func addLine(f *[256]int, line textLine) int {
	for i := 0; i < len(line.text); i++ {
		f[line.text[i]]++
	}
	return len(line.text)
}

// subLine removes the text of line from f and returns the bytes it removed.
func subLine(f *[256]int, line textLine) int {
	for i := 0; i < len(line.text); i++ {
		f[line.text[i]]--
	}
	return len(line.text)
}

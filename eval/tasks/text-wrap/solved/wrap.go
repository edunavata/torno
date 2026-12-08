// Package wrap wraps text to a display width.
package wrap

import "strings"

// Wrap wraps s to lines of at most width columns, honoring opts. It returns
// the wrapped lines joined with "\n".
func Wrap(s string, width int, opts Opts) string {
	lines := strings.Split(expandTabs(s, tabWidth(opts)), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if isBlank(line) {
			out = append(out, "")
			continue
		}
		line = strings.Trim(line, " ")
		words, gaps := splitWords(line)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		if width <= 0 {
			out = append(out, joinWords(opts.Indent, words, gaps))
			continue
		}
		wrapped := wrapWords(words, gaps, width, opts)
		for i, wl := range wrapped {
			prefix := opts.Indent
			if i > 0 {
				prefix += opts.Hanging
			}
			last := i == len(wrapped)-1
			out = append(out, renderLine(wl, prefix, width, opts, last))
		}
	}
	return strings.Join(out, "\n")
}

// tabWidth returns the tab stop of opts, or the default when it is not
// positive.
func tabWidth(opts Opts) int {
	if opts.TabWidth <= 0 {
		return DefaultTabWidth
	}
	return opts.TabWidth
}

// expandTabs replaces every tab of s with the spaces that reach the next tab
// stop, counting columns from the start of each input line.
func expandTabs(s string, tabw int) string {
	if !strings.ContainsRune(s, '\t') {
		return s
	}
	var b strings.Builder
	col := 0
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteRune(r)
			col = 0
		case r == '\t':
			n := tabw - col%tabw
			b.WriteString(strings.Repeat(" ", n))
			col += n
		default:
			b.WriteRune(r)
			col += RuneWidth(r)
		}
	}
	return b.String()
}

// isBlank reports whether line holds no character other than spaces and tabs.
func isBlank(line string) bool {
	for i := 0; i < len(line); i++ {
		if line[i] != ' ' && line[i] != '\t' {
			return false
		}
	}
	return true
}

// splitWords splits a line that has no leading or trailing space into its
// words and the runs of spaces between them. len(gaps) is len(words)-1.
func splitWords(line string) (words, gaps []string) {
	i := 0
	for i < len(line) {
		j := i
		for j < len(line) && line[j] != ' ' {
			j++
		}
		words = append(words, line[i:j])
		i = j
		k := i
		for k < len(line) && line[k] == ' ' {
			k++
		}
		if k < len(line) {
			gaps = append(gaps, line[i:k])
		}
		i = k
	}
	return words, gaps
}

// joinWords joins words with gaps, after prefix.
func joinWords(prefix string, words, gaps []string) string {
	var b strings.Builder
	b.WriteString(prefix)
	for i, w := range words {
		if i > 0 {
			b.WriteString(gaps[i-1])
		}
		b.WriteString(w)
	}
	return b.String()
}

// line is one output line: its words and the original gaps between them.
type line struct {
	words []string
	gaps  []string
}

// wrapWords greedily packs words into output lines. A line never starts with a
// gap, so the gap that a break falls on is dropped. A word wider than the
// available width is broken into pieces, one per line, when opts.BreakLong is
// set and the available width is positive.
func wrapWords(words, gaps []string, width int, opts Opts) []line {
	var lines []line
	cur := line{}
	curWidth := 0
	avail := width - StringWidth(opts.Indent)

	i := 0
	for i < len(words) {
		w := words[i]
		ww := StringWidth(w)

		gap := ""
		if len(cur.words) > 0 {
			gap = gaps[i-1]
		}
		gapW := StringWidth(gap)

		if len(cur.words) > 0 && curWidth+gapW+ww > avail {
			lines = append(lines, cur)
			cur = line{}
			curWidth = 0
			avail = width - StringWidth(opts.Indent) - StringWidth(opts.Hanging)
			continue
		}

		if len(cur.words) == 0 && ww > avail && opts.BreakLong && avail > 0 {
			pieces := breakWord(w, avail)
			cur.words = append(cur.words, pieces[0])
			curWidth = StringWidth(pieces[0])
			for _, p := range pieces[1:] {
				lines = append(lines, cur)
				cur = line{words: []string{p}}
				curWidth = StringWidth(p)
				avail = width - StringWidth(opts.Indent) - StringWidth(opts.Hanging)
			}
			i++
			continue
		}

		if len(cur.words) == 0 {
			cur.words = append(cur.words, w)
			curWidth = ww
		} else {
			cur.gaps = append(cur.gaps, gap)
			cur.words = append(cur.words, w)
			curWidth += gapW + ww
		}
		i++
	}
	if len(cur.words) > 0 {
		lines = append(lines, cur)
	}
	return lines
}

// breakWord splits w into pieces no wider than avail, breaking only between
// runes. A combining mark stays with the rune before it, and a rune wider
// than avail goes on a line of its own.
func breakWord(w string, avail int) []string {
	if StringWidth(w) <= avail {
		return []string{w}
	}
	var pieces []string
	var b strings.Builder
	cur := 0
	for _, r := range w {
		rw := RuneWidth(r)
		if cur > 0 && cur+rw > avail {
			pieces = append(pieces, b.String())
			b.Reset()
			cur = 0
		}
		b.WriteRune(r)
		cur += rw
	}
	if b.Len() > 0 {
		pieces = append(pieces, b.String())
	}
	return pieces
}

// renderLine renders one output line, spreading extra spaces over its gaps
// when opts.Justify is set and the line is not the last of its paragraph.
func renderLine(l line, prefix string, width int, opts Opts, last bool) string {
	gaps := l.gaps
	if opts.Justify && !last && len(gaps) > 0 && width > 0 {
		content := StringWidth(prefix)
		for _, w := range l.words {
			content += StringWidth(w)
		}
		for _, g := range gaps {
			content += StringWidth(g)
		}
		if extra := width - content; extra > 0 {
			gaps = append([]string(nil), gaps...)
			q := extra / len(gaps)
			r := extra % len(gaps)
			for i := range gaps {
				add := q
				if i < r {
					add++
				}
				if add > 0 {
					gaps[i] += strings.Repeat(" ", add)
				}
			}
		}
	}
	return joinWords(prefix, l.words, gaps)
}

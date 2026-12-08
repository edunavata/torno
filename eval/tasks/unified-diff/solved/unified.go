package diff

import (
	"fmt"
	"strconv"
	"strings"
)

// Unified returns the unified diff of original and updated, with
// DefaultContext lines of context around each change. It returns the empty
// string when the two texts are equal.
func Unified(original, updated string) string {
	return UnifiedContext(original, updated, DefaultContext)
}

// UnifiedContext is Unified with an explicit number of context lines. It
// returns the empty string when the two texts are equal.
func UnifiedContext(original, updated string, context int) string {
	if context < 0 {
		context = 0
	}
	old := splitLines(original)
	new := splitLines(updated)
	if len(old) == 0 && len(new) == 0 {
		return ""
	}
	entries := diffEntries(old, new)
	hunks := hunkRanges(entries, context)
	var b strings.Builder
	for _, h := range hunks {
		writeHunk(&b, entries, h, len(old), len(new))
	}
	return b.String()
}

// noNewline is the marker that follows a line whose text has no newline at
// the end of the file it comes from.
const noNewline = `\ No newline at end of file`

// entryKind tells whether a line of the diff is common to both texts or
// belongs to one of them.
type entryKind int

const (
	entryCommon entryKind = iota
	entryDelete
	entryInsert
)

// entry is one line of the diff: the line without its terminator, whether its
// text ends with a newline, and where it sits in each text. For an insertion
// oldPos is the index it is inserted before, and for a deletion newPos is the
// index it is deleted before.
type entry struct {
	kind   entryKind
	text   string
	eol    bool
	oldPos int
	newPos int
}

// diffEntries returns the lines of a shortest edit script from old to new.
// Every line appears as one entry: the common lines keep their order, the
// deleted lines carry their original position and the inserted lines their
// updated one.
func diffEntries(old, new []string) []entry {
	table := lcsTable(old, new)
	entries := make([]entry, 0, len(old)+len(new))
	i, j := 0, 0
	for i < len(old) && j < len(new) {
		switch {
		case old[i] == new[j]:
			text, eol := splitLine(old[i])
			entries = append(entries, entry{entryCommon, text, eol, i, j})
			i++
			j++
		case table[i+1][j] >= table[i][j+1]:
			text, eol := splitLine(old[i])
			entries = append(entries, entry{entryDelete, text, eol, i, j})
			i++
		default:
			text, eol := splitLine(new[j])
			entries = append(entries, entry{entryInsert, text, eol, i, j})
			j++
		}
	}
	for ; i < len(old); i++ {
		text, eol := splitLine(old[i])
		entries = append(entries, entry{entryDelete, text, eol, i, j})
	}
	for ; j < len(new); j++ {
		text, eol := splitLine(new[j])
		entries = append(entries, entry{entryInsert, text, eol, i, j})
	}
	return entries
}

// lcsTable returns the lengths of the longest common subsequences of every
// suffix of old and new.
func lcsTable(old, new []string) [][]int {
	table := make([][]int, len(old)+1)
	table[len(old)] = make([]int, len(new)+1)
	for i := len(old) - 1; i >= 0; i-- {
		row := make([]int, len(new)+1)
		for j := len(new) - 1; j >= 0; j-- {
			switch {
			case old[i] == new[j]:
				row[j] = table[i+1][j+1] + 1
			case table[i+1][j] >= row[j+1]:
				row[j] = table[i+1][j]
			default:
				row[j] = row[j+1]
			}
		}
		table[i] = row
	}
	return table
}

// splitLine returns the line without its terminator and whether it had one.
func splitLine(line string) (string, bool) {
	if strings.HasSuffix(line, "\n") {
		return strings.TrimSuffix(line, "\n"), true
	}
	return line, false
}

// hunkRange is a range of entries of the diff that one hunk holds.
type hunkRange struct {
	start int
	end   int
}

// group is a maximal run of changed entries.
type group struct {
	start   int
	end     int
	oldFrom int
	oldTo   int
	newFrom int
	newTo   int
}

// hunkRanges groups the changed entries into hunks. A hunk keeps context
// entries around its changes and joins two runs of changes when they are
// separated by at most 2*context common lines.
func hunkRanges(entries []entry, context int) []hunkRange {
	groups := changeGroups(entries)
	if len(groups) == 0 {
		return nil
	}
	last := groups[0]
	hunks := []hunkRange{{
		start: max(0, last.start-context),
		end:   min(len(entries), last.end+context),
	}}
	for _, g := range groups[1:] {
		if g.oldFrom-last.oldTo <= 2*context {
			hunks[len(hunks)-1].end = min(len(entries), g.end+context)
		} else {
			hunks = append(hunks, hunkRange{
				start: max(0, g.start-context),
				end:   min(len(entries), g.end+context),
			})
		}
		last = g
	}
	return hunks
}

// changeGroups returns the maximal runs of entries that are not common to
// both texts, with the ranges of lines they cover on each side.
func changeGroups(entries []entry) []group {
	var groups []group
	for i := 0; i < len(entries); {
		if entries[i].kind == entryCommon {
			i++
			continue
		}
		g := group{start: i, oldFrom: entries[i].oldPos, newFrom: entries[i].newPos}
		j := i
		for ; j < len(entries) && entries[j].kind != entryCommon; j++ {
			if entries[j].kind == entryDelete {
				g.oldTo++
			} else {
				g.newTo++
			}
		}
		g.end = j
		g.oldTo += g.oldFrom
		g.newTo += g.newFrom
		groups = append(groups, g)
		i = j
	}
	return groups
}

// writeHunk writes the header and the lines of one hunk.
func writeHunk(b *strings.Builder, entries []entry, h hunkRange, oldLen, newLen int) {
	oldFrom := oldPosAt(entries, h.start, oldLen)
	oldTo := oldPosAt(entries, h.end, oldLen)
	newFrom := newPosAt(entries, h.start, newLen)
	newTo := newPosAt(entries, h.end, newLen)
	oldStart, oldCount := oldFrom, oldTo-oldFrom
	if oldCount > 0 {
		oldStart++
	}
	newStart, newCount := newFrom, newTo-newFrom
	if newCount > 0 {
		newStart++
	}
	fmt.Fprintf(b, "@@ -%s +%s @@\n",
		headerRange(oldStart, oldCount),
		headerRange(newStart, newCount))
	for i := h.start; i < h.end; {
		if entries[i].kind == entryCommon {
			writeLine(b, ' ', entries[i])
			i++
			continue
		}
		j := i
		for ; j < h.end && entries[j].kind != entryCommon; j++ {
		}
		for k := i; k < j; k++ {
			if entries[k].kind == entryDelete {
				writeLine(b, '-', entries[k])
			}
		}
		for k := i; k < j; k++ {
			if entries[k].kind == entryInsert {
				writeLine(b, '+', entries[k])
			}
		}
		i = j
	}
}

// oldPosAt returns the number of original lines that come before the entry at
// index k, or oldLen when k is past the last entry.
func oldPosAt(entries []entry, k, oldLen int) int {
	if k >= len(entries) {
		return oldLen
	}
	return entries[k].oldPos
}

// newPosAt returns the number of updated lines that come before the entry at
// index k, or newLen when k is past the last entry.
func newPosAt(entries []entry, k, newLen int) int {
	if k >= len(entries) {
		return newLen
	}
	return entries[k].newPos
}

// headerRange formats one side of a hunk header: start,line count, with the
// count left out when it is 1 and written as 0 when the range is empty.
func headerRange(start, count int) string {
	if count == 1 {
		return strconv.Itoa(start)
	}
	return strconv.Itoa(start) + "," + strconv.Itoa(count)
}

// writeLine writes one line of a hunk body, with the marker of a line whose
// text has no newline at the end of the file.
func writeLine(b *strings.Builder, prefix byte, e entry) {
	b.WriteByte(prefix)
	b.WriteString(e.text)
	b.WriteByte('\n')
	if !e.eol {
		b.WriteString(noNewline)
		b.WriteByte('\n')
	}
}

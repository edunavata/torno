#!/usr/bin/env bash
# Hidden checks for the unified-diff scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > diff_hidden_test.go <<'EOF'
package diff

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// hdLines returns the given lines as a text, each one terminated by a
// newline. Called with no line it returns the empty text.
func hdLines(lines ...string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// hdNumbered returns the text of n lines numbered from 1, or the empty text
// when n is 0.
func hdNumbered(n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = strconv.Itoa(i + 1)
	}
	return hdLines(lines...)
}

// hdNumberedWith returns hdNumbered(n) with the lines at the given 1-based
// positions replaced by the given texts.
func hdNumberedWith(n int, replacements map[int]string) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = strconv.Itoa(i + 1)
	}
	for pos, text := range replacements {
		lines[pos-1] = text
	}
	return hdLines(lines...)
}

// hdCheck fails when UnifiedContext does not return want.
func hdCheck(t *testing.T, original, updated string, context int, want string) {
	t.Helper()
	if got := UnifiedContext(original, updated, context); got != want {
		t.Errorf("UnifiedContext(%q, %q, %d) =\n%q\nwant\n%q", original, updated, context, got, want)
	}
}

// hdCheckMismatch fails when err is not the mismatch of hunk n, or when the
// result of the failing Apply is not the empty string.
func hdCheckMismatch(t *testing.T, got string, err error, n int) {
	t.Helper()
	if err == nil {
		t.Fatalf("Apply returned no error, want the mismatch of hunk %d", n)
	}
	if !errors.Is(err, ErrMismatch) {
		t.Errorf("err = %v, want one wrapping ErrMismatch", err)
	}
	if want := fmt.Sprintf("hunk %d", n); !strings.Contains(err.Error(), want) {
		t.Errorf("err = %q, want %q in it", err.Error(), want)
	}
	if got != "" {
		t.Errorf("Apply returned %q with the error, want the empty string", got)
	}
}

// TestHiddenEqualTexts checks that identical texts, including the empty one,
// give no output at all.
func TestHiddenEqualTexts(t *testing.T) {
	tests := []struct {
		name string
		text string
	}{
		{"both empty", ""},
		{"one line", "a\n"},
		{"one line without a newline", "a"},
		{"many lines", "a\nb\nc\n"},
		{"many lines without the last newline", "a\nb\nc"},
		{"blank lines", "\n\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, context := range []int{0, 1, 3, 10} {
				if got := UnifiedContext(tt.text, tt.text, context); got != "" {
					t.Errorf("UnifiedContext(%q, %q, %d) = %q, want the empty string", tt.text, tt.text, context, got)
				}
			}
			if got := Unified(tt.text, tt.text); got != "" {
				t.Errorf("Unified(%q, %q) = %q, want the empty string", tt.text, tt.text, got)
			}
		})
	}
}

// TestHiddenDefaultContext checks that Unified is UnifiedContext with
// DefaultContext, which is 3.
func TestHiddenDefaultContext(t *testing.T) {
	if DefaultContext != 3 {
		t.Errorf("DefaultContext = %d, want 3", DefaultContext)
	}
	tests := []struct {
		name              string
		original, updated string
	}{
		{"a replacement", hdLines("a", "b", "c"), hdLines("a", "B", "c")},
		{"two hunks", hdNumbered(20), hdNumberedWith(20, map[int]string{2: "X", 18: "Y"})},
		{"no newline at the end", "a\nb", "a\nc"},
		{"the empty text", "", hdLines("a", "b")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Unified(tt.original, tt.updated)
			want := UnifiedContext(tt.original, tt.updated, DefaultContext)
			if got != want {
				t.Errorf("Unified(%q, %q) =\n%q\nwant\n%q", tt.original, tt.updated, got, want)
			}
		})
	}
}

// TestHiddenReplacement checks the plain cases: one change, the window of
// context lines around it, and the clamping at both ends of the texts.
func TestHiddenReplacement(t *testing.T) {
	tests := []struct {
		name              string
		original, updated string
		context           int
		want              string
	}{
		{
			"a one line change with the default context",
			hdNumbered(9),
			hdNumberedWith(9, map[int]string{5: "five"}),
			3,
			"@@ -2,7 +2,7 @@\n 2\n 3\n 4\n-5\n+five\n 6\n 7\n 8\n",
		},
		{
			"the same change without context",
			hdNumbered(9),
			hdNumberedWith(9, map[int]string{5: "five"}),
			0,
			"@@ -5 +5 @@\n-5\n+five\n",
		},
		{
			"a change at the first line",
			hdLines("1", "2", "3", "4"),
			hdLines("x", "2", "3", "4"),
			1,
			"@@ -1,2 +1,2 @@\n-1\n+x\n 2\n",
		},
		{
			"a change at the last line",
			hdLines("1", "2", "3", "4"),
			hdLines("1", "2", "3", "x"),
			1,
			"@@ -3,2 +3,2 @@\n 3\n-4\n+x\n",
		},
		{
			"more context than the file holds",
			hdLines("a", "b"),
			hdLines("x", "b"),
			10,
			"@@ -1,2 +1,2 @@\n-a\n+x\n b\n",
		},
		{
			"a replacement of two lines",
			hdLines("1", "2", "3", "4"),
			hdLines("1", "X", "Y", "4"),
			0,
			"@@ -2,2 +2,2 @@\n-2\n-3\n+X\n+Y\n",
		},
		{
			"a text of three lines, changed in the middle",
			hdLines("a", "b", "c"),
			hdLines("a", "B", "c"),
			3,
			"@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hdCheck(t, tt.original, tt.updated, tt.context, tt.want)
		})
	}
}

// TestHiddenZeroLengthRanges checks the hunks whose header names an empty
// range on one side.
func TestHiddenZeroLengthRanges(t *testing.T) {
	tests := []struct {
		name              string
		original, updated string
		context           int
		want              string
	}{
		{
			"insert at the start without context",
			hdLines("b", "c"), hdLines("a", "b", "c"), 0,
			"@@ -0,0 +1 @@\n+a\n",
		},
		{
			"insert at the start with the default context",
			hdLines("b", "c"), hdLines("a", "b", "c"), 3,
			"@@ -1,2 +1,3 @@\n+a\n b\n c\n",
		},
		{
			"insert at the end without context",
			hdLines("a", "b"), hdLines("a", "b", "c", "d"), 0,
			"@@ -2,0 +3,2 @@\n+c\n+d\n",
		},
		{
			"insert at the end with the default context",
			hdLines("a", "b"), hdLines("a", "b", "c"), 3,
			"@@ -1,2 +1,3 @@\n a\n b\n+c\n",
		},
		{
			"insert in the middle without context",
			hdLines("a", "c"), hdLines("a", "b", "c"), 0,
			"@@ -1,0 +2 @@\n+b\n",
		},
		{
			"insert in the middle with the default context",
			hdLines("a", "c"), hdLines("a", "b", "c"), 3,
			"@@ -1,2 +1,3 @@\n a\n+b\n c\n",
		},
		{
			"delete every line without context",
			hdLines("a", "b"), "", 0,
			"@@ -1,2 +0,0 @@\n-a\n-b\n",
		},
		{
			"a text becomes the empty text with the default context",
			hdLines("a", "b"), "", 3,
			"@@ -1,2 +0,0 @@\n-a\n-b\n",
		},
		{
			"delete the last line without context",
			hdLines("a", "b"), hdLines("a"), 0,
			"@@ -2 +1,0 @@\n-b\n",
		},
		{
			"the empty text becomes two lines without context",
			"", hdLines("a", "b"), 0,
			"@@ -0,0 +1,2 @@\n+a\n+b\n",
		},
		{
			"the empty text becomes two lines with the default context",
			"", hdLines("a", "b"), 3,
			"@@ -0,0 +1,2 @@\n+a\n+b\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hdCheck(t, tt.original, tt.updated, tt.context, tt.want)
		})
	}
}

// TestHiddenCountOneOmitted checks that a range of exactly one line is
// written as a bare number in the header, and that a range of zero lines is
// still written with its count.
func TestHiddenCountOneOmitted(t *testing.T) {
	tests := []struct {
		name              string
		original, updated string
		context           int
		want              string
	}{
		{
			"one line becomes another without context",
			hdLines("a"), hdLines("b"), 0,
			"@@ -1 +1 @@\n-a\n+b\n",
		},
		{
			"one line becomes another with the default context",
			hdLines("a"), hdLines("b"), 3,
			"@@ -1 +1 @@\n-a\n+b\n",
		},
		{
			"a one line range inside a wider hunk",
			hdLines("1", "2", "3", "4", "5"),
			hdLines("1", "2", "X", "4", "5"),
			1,
			"@@ -2,3 +2,3 @@\n 2\n-3\n+X\n 4\n",
		},
		{
			"a one line range next to a two line one",
			hdLines("a", "b"), hdLines("a", "B", "c"), 0,
			"@@ -2 +2,2 @@\n-b\n+B\n+c\n",
		},
		{
			"a deleted last line next to a one line context",
			hdLines("a", "b"), hdLines("a"), 3,
			"@@ -1,2 +1 @@\n a\n-b\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hdCheck(t, tt.original, tt.updated, tt.context, tt.want)
		})
	}
}

// TestHiddenHunkMerging checks when two runs of changes share one hunk and
// when they do not, and that the lines between them are context.
func TestHiddenHunkMerging(t *testing.T) {
	tests := []struct {
		name              string
		original, updated string
		context           int
		want              string
	}{
		{
			"a gap of 2*context common lines joins the hunks",
			hdLines("a", "b", "c", "d", "e"),
			hdLines("a", "B", "c", "d", "E"),
			1,
			"@@ -1,5 +1,5 @@\n a\n-b\n+B\n c\n d\n-e\n+E\n",
		},
		{
			"a gap of 2*context+1 common lines keeps them apart",
			hdLines("a", "b", "c", "d", "e", "f"),
			hdLines("a", "B", "c", "d", "e", "F"),
			1,
			"@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n@@ -5,2 +5,2 @@\n e\n-f\n+F\n",
		},
		{
			"a gap of 3 common lines joins them with 2 context lines",
			hdLines("a", "b", "c", "d", "e", "f"),
			hdLines("a", "B", "c", "d", "e", "F"),
			2,
			"@@ -1,6 +1,6 @@\n a\n-b\n+B\n c\n d\n e\n-f\n+F\n",
		},
		{
			"a gap of 5 common lines joins them with the default context",
			hdLines("a", "b", "c", "d", "e", "f", "g", "h"),
			hdLines("a", "B", "c", "d", "e", "f", "g", "H"),
			3,
			"@@ -1,8 +1,8 @@\n a\n-b\n+B\n c\n d\n e\n f\n g\n-h\n+H\n",
		},
		{
			"a gap of 6 common lines joins them with the default context",
			hdNumbered(11),
			hdNumberedWith(11, map[int]string{2: "X", 9: "Y"}),
			3,
			"@@ -1,11 +1,11 @@\n 1\n-2\n+X\n 3\n 4\n 5\n 6\n 7\n 8\n-9\n+Y\n 10\n 11\n",
		},
		{
			"a gap of 7 common lines keeps them apart with the default context",
			hdNumbered(12),
			hdNumberedWith(12, map[int]string{2: "X", 10: "Y"}),
			3,
			"@@ -1,5 +1,5 @@\n 1\n-2\n+X\n 3\n 4\n 5\n@@ -7,6 +7,6 @@\n 7\n 8\n 9\n-10\n+Y\n 11\n 12\n",
		},
		{
			"adjacent changes are one hunk without context",
			hdNumbered(4),
			hdNumberedWith(4, map[int]string{2: "X", 3: "Y"}),
			0,
			"@@ -2,2 +2,2 @@\n-2\n-3\n+X\n+Y\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hdCheck(t, tt.original, tt.updated, tt.context, tt.want)
		})
	}
}

// TestHiddenNoNewlineMarker checks the marker of a line whose text has no
// newline at the end of its file, and that such a line is not context of the
// same line with a newline.
func TestHiddenNoNewlineMarker(t *testing.T) {
	tests := []struct {
		name              string
		original, updated string
		context           int
		want              string
	}{
		{
			"both texts lose their last newline",
			"a\nb", "a\nc", 3,
			"@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+c\n\\ No newline at end of file\n",
		},
		{
			"the updated text gets a newline",
			"a\nb", "a\nb\n", 3,
			"@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+b\n",
		},
		{
			"the original text loses its newline",
			"a\nb\n", "a\nb", 3,
			"@@ -1,2 +1,2 @@\n a\n-b\n+b\n\\ No newline at end of file\n",
		},
		{
			"a line without a newline is not context of the same line with one",
			"x\nb", "x\nb\nz", 3,
			"@@ -1,2 +1,3 @@\n x\n-b\n\\ No newline at end of file\n+b\n+z\n\\ No newline at end of file\n",
		},
		{
			"the marker without context",
			"a\nb", "a\nc", 0,
			"@@ -2 +2 @@\n-b\n\\ No newline at end of file\n+c\n\\ No newline at end of file\n",
		},
		{
			"a newline added at the end of a longer text",
			"a\nb\nc", "a\nb\nc\n", 3,
			"@@ -1,3 +1,3 @@\n a\n b\n-c\n\\ No newline at end of file\n+c\n",
		},
		{
			"an unterminated line added at the end",
			"a\nb\n", "a\nb\nc", 3,
			"@@ -1,2 +1,3 @@\n a\n b\n+c\n\\ No newline at end of file\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hdCheck(t, tt.original, tt.updated, tt.context, tt.want)
		})
	}
}

// TestHiddenMinimalDiff checks that the hunks hold a shortest edit script,
// not a plain rewrite of the changed region.
func TestHiddenMinimalDiff(t *testing.T) {
	tests := []struct {
		name              string
		original, updated string
		context           int
		want              string
	}{
		{
			"a line moved to the end",
			hdLines("1", "2", "3"),
			hdLines("2", "3", "1"),
			3,
			"@@ -1,3 +1,3 @@\n-1\n 2\n 3\n+1\n",
		},
		{
			"the first of six lines moved to the end",
			hdLines("1", "2", "3", "4", "5", "6"),
			hdLines("2", "3", "4", "5", "6", "1"),
			3,
			"@@ -1,6 +1,6 @@\n-1\n 2\n 3\n 4\n 5\n 6\n+1\n",
		},
		{
			"two lines deleted instead of rewriting the text",
			hdLines("1", "2", "3", "4"),
			hdLines("2", "4"),
			3,
			"@@ -1,4 +1,2 @@\n-1\n 2\n-3\n 4\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hdCheck(t, tt.original, tt.updated, tt.context, tt.want)
		})
	}
}

// TestHiddenApplyRoundTrip checks that a patch written by Unified applies
// back to the updated text, for every kind of change and several context
// sizes.
func TestHiddenApplyRoundTrip(t *testing.T) {
	tests := []struct {
		name              string
		original, updated string
	}{
		{"equal texts", hdLines("a", "b"), hdLines("a", "b")},
		{"equal empty texts", "", ""},
		{"the empty text becomes a text", "", hdLines("a", "b")},
		{"a text becomes the empty text", hdLines("a", "b"), ""},
		{"a simple replacement", hdLines("a", "b", "c"), hdLines("a", "B", "c")},
		{"two hunks", hdNumbered(20), hdNumberedWith(20, map[int]string{2: "X", 18: "Y"})},
		{"a merged hunk", hdLines("a", "b", "c", "d", "e"), hdLines("a", "B", "c", "d", "E")},
		{"both texts lose their last newline", "a\nb", "a\nc"},
		{"the updated text gets a newline", "a\nb", "a\nb\n"},
		{"the original text loses its newline", "a\nb\n", "a\nb"},
		{"an unterminated line added at the end", "a\nb\n", "a\nb\nc"},
		{"a line moved to the end", hdLines("1", "2", "3"), hdLines("2", "3", "1")},
		{"a blank line added", hdLines("a"), hdLines("a", "", "b")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			check := func(context int, patch string) {
				t.Helper()
				got, err := Apply(tt.original, patch)
				if err != nil {
					t.Errorf("Apply(original, patch) with %d context lines: %v\npatch:\n%s", context, err, patch)
					return
				}
				if got != tt.updated {
					t.Errorf("Apply(original, patch) with %d context lines = %q, want %q\npatch:\n%s", context, got, tt.updated, patch)
				}
			}
			for _, context := range []int{0, 1, 3, 7} {
				check(context, UnifiedContext(tt.original, tt.updated, context))
			}
			check(DefaultContext, Unified(tt.original, tt.updated))
		})
	}
}

// TestHiddenApplyPatch checks Apply on patches written by hand, including the
// marker and the headers with a count of 1.
func TestHiddenApplyPatch(t *testing.T) {
	tests := []struct {
		name              string
		original, patch   string
		want              string
	}{
		{
			"a patch with two hunks",
			"one\ntwo\nthree\nfour\nfive\nsix\n",
			"@@ -2 +2 @@\n-two\n+TWO\n@@ -5,2 +5,2 @@\n five\n-six\n+SIX\n",
			"one\nTWO\nthree\nfour\nfive\nSIX\n",
		},
		{
			"a patch that keeps the missing newline",
			"a\nb",
			"@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+c\n\\ No newline at end of file\n",
			"a\nc",
		},
		{
			"a patch that adds the last newline",
			"a\nb",
			"@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+b\n",
			"a\nb\n",
		},
		{
			"a patch that inserts at the start",
			"b\nc\n",
			"@@ -0,0 +1 @@\n+a\n",
			"a\nb\nc\n",
		},
		{
			"a patch that inserts at the end",
			"a\nb\n",
			"@@ -2,0 +3 @@\n+c\n",
			"a\nb\nc\n",
		},
		{
			"a patch that inserts into the empty text",
			"",
			"@@ -0,0 +1 @@\n+a\n",
			"a\n",
		},
		{
			"a patch that deletes the last line",
			"a\nb\n",
			"@@ -2 +1,0 @@\n-b\n",
			"a\n",
		},
		{
			"a patch that deletes every line",
			"a\nb\n",
			"@@ -1,2 +0,0 @@\n-a\n-b\n",
			"",
		},
		{
			"a patch whose header writes the counts of 1",
			"a\n",
			"@@ -1,1 +1,1 @@\n-a\n+b\n",
			"b\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Apply(tt.original, tt.patch)
			if err != nil {
				t.Fatalf("Apply(%q, %q): %v", tt.original, tt.patch, err)
			}
			if got != tt.want {
				t.Errorf("Apply(%q, %q) = %q, want %q", tt.original, tt.patch, got, tt.want)
			}
		})
	}
}

// TestHiddenApplyEmptyPatch checks that applying nothing keeps the text.
func TestHiddenApplyEmptyPatch(t *testing.T) {
	tests := []struct {
		name     string
		original string
	}{
		{"the empty text", ""},
		{"a text", "a\nb\n"},
		{"a text without a last newline", "a\nb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Apply(tt.original, "")
			if err != nil {
				t.Fatalf("Apply(%q, %q): %v, want no error", tt.original, "", err)
			}
			if got != tt.original {
				t.Errorf("Apply(%q, %q) = %q, want the original text", tt.original, "", got)
			}
		})
	}
}

// TestHiddenApplyMismatch checks that a hunk whose lines are not in the text
// it is applied to is rejected with the number of the hunk.
func TestHiddenApplyMismatch(t *testing.T) {
	t.Run("a deleted line that is not there", func(t *testing.T) {
		original := hdLines("one", "two", "three")
		updated := hdLines("one", "TWO", "three")
		got, err := Apply(hdLines("one", "2", "three"), Unified(original, updated))
		hdCheckMismatch(t, got, err, 1)
	})

	t.Run("a hunk that starts past the end", func(t *testing.T) {
		got, err := Apply(hdLines("a", "b"), "@@ -5 +5 @@\n-a\n+b\n")
		hdCheckMismatch(t, got, err, 1)
	})

	t.Run("a deleted line that is not there at all", func(t *testing.T) {
		got, err := Apply(hdLines("a", "b"), "@@ -1 +1 @@\n-x\n+y\n")
		hdCheckMismatch(t, got, err, 1)
	})

	t.Run("the second hunk's context does not match", func(t *testing.T) {
		original := hdNumbered(20)
		updated := hdNumberedWith(20, map[int]string{2: "X", 18: "Y"})
		patch := UnifiedContext(original, updated, 1)
		got, err := Apply(hdNumberedWith(20, map[int]string{19: "Z"}), patch)
		hdCheckMismatch(t, got, err, 2)
	})

	t.Run("the first hunk of two does not match", func(t *testing.T) {
		original := hdNumbered(20)
		updated := hdNumberedWith(20, map[int]string{2: "X", 18: "Y"})
		patch := UnifiedContext(original, updated, 1)
		got, err := Apply(hdNumberedWith(20, map[int]string{2: "Z"}), patch)
		hdCheckMismatch(t, got, err, 1)
	})
}

// TestHiddenApplyMalformed checks that a patch that does not follow the
// format, or whose header counts do not match its body, is an error.
func TestHiddenApplyMalformed(t *testing.T) {
	tests := []struct {
		name  string
		patch string
	}{
		{"a header without its closing @@", "@@ -1,2 +1,2\n a\n-b\n+c\n"},
		{"a header that is not a number", "@@ -x +1 @@\n"},
		{"a header with no number at all", "@@ - +1 @@\n"},
		{"an empty header", "@@\n"},
		{"a line without a prefix", "@@ -1 +1 @@\n?a\n"},
		{"text that is not a patch", "hello\n"},
		{"the marker alone", "\\ No newline at end of file\n"},
		{"a hunk line before the first header", " a\n"},
		{"counts that do not match the body", "@@ -1,2 +1,3 @@\n a\n-b\n"},
		{"a header only hunk with counts", "@@ -1,2 +1,2 @@\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Apply("a\n", tt.patch)
			if err == nil {
				t.Fatalf("Apply(%q) returned no error, want one", tt.patch)
			}
			if got != "" {
				t.Errorf("Apply(%q) = %q with the error, want the empty string", tt.patch, got)
			}
		})
	}
}
EOF

go test ./...

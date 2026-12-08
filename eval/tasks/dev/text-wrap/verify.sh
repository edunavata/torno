#!/usr/bin/env bash
# Hidden checks for the text-wrap scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > wrap_hidden_test.go <<'EOF'
package wrap

import "testing"

// hwCheck compares Wrap with a table entry.
func hwCheck(t *testing.T, in string, width int, opts Opts, want string) {
	t.Helper()
	if got := Wrap(in, width, opts); got != want {
		t.Fatalf("Wrap(%q, %d, %+v) = %q, want %q", in, width, opts, got, want)
	}
}

// TestHiddenBasic checks the plain greedy wrap.
func TestHiddenBasic(t *testing.T) {
	tests := []struct {
		in    string
		width int
		opts  Opts
		want  string
	}{
		{"", 10, Opts{}, ""},
		{"   ", 10, Opts{}, ""},
		{"\n", 10, Opts{}, "\n"},
		{"a", 10, Opts{}, "a"},
		{"a b c", 10, Opts{}, "a b c"},
		{"  a b  ", 10, Opts{}, "a b"},
		{"the quick brown fox jumps over the lazy dog", 10, Opts{},
			"the quick\nbrown fox\njumps over\nthe lazy\ndog"},
		{"one two three", 5, Opts{}, "one\ntwo\nthree"},
		{"one two", 7, Opts{}, "one two"},
		{"one two", 6, Opts{}, "one\ntwo"},
		{"ab cd ef", 5, Opts{}, "ab cd\nef"},
		{"ab cd ef", 6, Opts{}, "ab cd\nef"},
		{"a b c d e f", 3, Opts{}, "a b\nc d\ne f"},
	}
	for _, tt := range tests {
		hwCheck(t, tt.in, tt.width, tt.opts, tt.want)
	}
}

// TestHiddenDisplayWidth checks that combining marks add nothing and wide
// runes count two columns.
func TestHiddenDisplayWidth(t *testing.T) {
	tests := []struct {
		in    string
		width int
		opts  Opts
		want  string
	}{
		{"日本語 go", 6, Opts{}, "日本語\ngo"},
		{"日本語 go", 9, Opts{}, "日本語 go"},
		{"日本語", 4, Opts{}, "日本語"},
		{"中", 1, Opts{}, "中"},
		{"abc中 def", 8, Opts{}, "abc中\ndef"},
		{"中中 中", 5, Opts{}, "中中\n中"},
		{"e\u0301e\u0301 x", 4, Opts{}, "e\u0301e\u0301 x"},
		{"e\u0301e\u0301 x", 3, Opts{}, "e\u0301e\u0301\nx"},
		{"e\u0301 e\u0301", 3, Opts{}, "e\u0301 e\u0301"},
		{"a e\u0301e\u0301 x", 4, Opts{}, "a e\u0301e\u0301\nx"},
	}
	for _, tt := range tests {
		hwCheck(t, tt.in, tt.width, tt.opts, tt.want)
	}
}

// TestHiddenBreakLong checks the words wider than the available width.
func TestHiddenBreakLong(t *testing.T) {
	tests := []struct {
		in    string
		width int
		opts  Opts
		want  string
	}{
		{"abcdefghij", 5, Opts{}, "abcdefghij"},
		{"abcdefghij", 5, Opts{BreakLong: true}, "abcde\nfghij"},
		{"abc", 3, Opts{BreakLong: true}, "abc"},
		{"go abcdefghij go", 5, Opts{}, "go\nabcdefghij\ngo"},
		{"go abcdefghij go", 5, Opts{BreakLong: true}, "go\nabcde\nfghij\ngo"},
		{"abcdefghij xy", 5, Opts{BreakLong: true}, "abcde\nfghij\nxy"},
		{"日本語", 4, Opts{BreakLong: true}, "日本\n語"},
		{"日本語", 3, Opts{BreakLong: true}, "日\n本\n語"},
		{"日本語", 2, Opts{BreakLong: true}, "日\n本\n語"},
		{"中文中", 4, Opts{BreakLong: true}, "中文\n中"},
		{"e\u0301e\u0301e\u0301", 2, Opts{BreakLong: true}, "e\u0301e\u0301\ne\u0301"},
	}
	for _, tt := range tests {
		hwCheck(t, tt.in, tt.width, tt.opts, tt.want)
	}
}

// TestHiddenNewlines checks that existing newlines and blank lines are kept.
func TestHiddenNewlines(t *testing.T) {
	tests := []struct {
		in    string
		width int
		opts  Opts
		want  string
	}{
		{"one two\n\nthree", 20, Opts{}, "one two\n\nthree"},
		{"one two\nthree four", 20, Opts{}, "one two\nthree four"},
		{"\ntext\n", 20, Opts{}, "\ntext\n"},
		{"\ntext\n", 10, Opts{Indent: "> "}, "\n> text\n"},
		{"a\n\n\nb", 20, Opts{}, "a\n\n\nb"},
		{"one\n  \ntwo", 20, Opts{}, "one\n\ntwo"},
		{"a b\nc d", 3, Opts{}, "a b\nc d"},
	}
	for _, tt := range tests {
		hwCheck(t, tt.in, tt.width, tt.opts, tt.want)
	}
}

// TestHiddenIndent checks Indent and Hanging, prefix included in the width.
func TestHiddenIndent(t *testing.T) {
	tests := []struct {
		in    string
		width int
		opts  Opts
		want  string
	}{
		{"alpha beta gamma", 14, Opts{Indent: "> ", Hanging: "  "},
			"> alpha beta\n>   gamma"},
		{"aa bb cc dd", 8, Opts{Indent: "<", Hanging: "--"}, "<aa bb\n<--cc dd"},
		{"one two three four", 10, Opts{Indent: ">> "},
			">> one two\n>> three\n>> four"},
		{"ab cd", 2, Opts{Indent: ">>"}, ">>ab\n>>cd"},
		{"a b", 1, Opts{Indent: ">>"}, ">>a\n>>b"},
		{"one two", 0, Opts{Indent: "> "}, "> one two"},
	}
	for _, tt := range tests {
		hwCheck(t, tt.in, tt.width, tt.opts, tt.want)
	}
}

// TestHiddenSpacesAndTabs checks the preserved gaps and the tab stops.
func TestHiddenSpacesAndTabs(t *testing.T) {
	tests := []struct {
		in    string
		width int
		opts  Opts
		want  string
	}{
		{"a  b", 10, Opts{}, "a  b"},
		{"a b   ", 10, Opts{}, "a b"},
		{"a  b c", 3, Opts{}, "a\nb c"},
		{"a\tb", 20, Opts{TabWidth: 4}, "a   b"},
		{"a\tb", 20, Opts{}, "a       b"},
		{"a\tb", 20, Opts{TabWidth: 8}, "a       b"},
		{"a\tb", 4, Opts{TabWidth: 4}, "a\nb"},
		{"a\tb", 5, Opts{TabWidth: 4}, "a   b"},
		{"ab\tc\nd\te", 20, Opts{TabWidth: 4}, "ab  c\nd   e"},
		{"x\ty", 20, Opts{TabWidth: 2}, "x y"},
		{"\ta", 20, Opts{TabWidth: 4}, "a"},
		{"a\t\tb", 20, Opts{TabWidth: 4}, "a       b"},
	}
	for _, tt := range tests {
		hwCheck(t, tt.in, tt.width, tt.opts, tt.want)
	}
}

// TestHiddenJustify checks the stretched lines and the untouched last line.
func TestHiddenJustify(t *testing.T) {
	tests := []struct {
		in    string
		width int
		opts  Opts
		want  string
	}{
		{"the quick brown fox jumps over", 16, Opts{Justify: true},
			"the  quick brown\nfox jumps over"},
		{"the quick brown", 10, Opts{Justify: true}, "the  quick\nbrown"},
		{"the quick brown", 10, Opts{}, "the quick\nbrown"},
		{"a b c d e", 6, Opts{Justify: true}, "a  b c\nd e"},
		{"a b c XXXXXXXX", 7, Opts{Justify: true}, "a  b  c\nXXXXXXXX"},
		{"a b c d XXXXXXXX", 9, Opts{Justify: true}, "a  b  c d\nXXXXXXXX"},
		{"a b c d", 10, Opts{Justify: true}, "a b c d"},
		{"the quick brown\nfox jumps", 10, Opts{Justify: true},
			"the  quick\nbrown\nfox jumps"},
		{"hello world", 5, Opts{Justify: true}, "hello\nworld"},
		{"ab cd", 5, Opts{Justify: true}, "ab cd"},
	}
	for _, tt := range tests {
		hwCheck(t, tt.in, tt.width, tt.opts, tt.want)
	}
}

// TestHiddenDefaultsAndLimit checks the default tab width and width <= 0.
func TestHiddenDefaultsAndLimit(t *testing.T) {
	tests := []struct {
		in    string
		width int
		opts  Opts
		want  string
	}{
		{"a\tb", 20, Opts{TabWidth: -3}, "a       b"},
		{"a\tb", 20, Opts{TabWidth: 0}, "a       b"},
		{"one  two\nthree", 0, Opts{}, "one  two\nthree"},
		{"one  two", -5, Opts{}, "one  two"},
		{"one two", 0, Opts{Indent: "> "}, "> one two"},
		{"one two three", 0, Opts{Justify: true}, "one two three"},
		{"a\n\nb", 0, Opts{Indent: "> "}, "> a\n\n> b"},
		{"a\n\nb", 0, Opts{}, "a\n\nb"},
	}
	for _, tt := range tests {
		hwCheck(t, tt.in, tt.width, tt.opts, tt.want)
	}
}
EOF

go test ./...

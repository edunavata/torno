#!/usr/bin/env bash
# Hidden checks for the exercism-transpose scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > transpose_hidden_test.go <<'EOF'
package transpose

import (
	"slices"
	"testing"
)

func TestHiddenTranspose(t *testing.T) {
	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			actual := Transpose(tc.input)
			if len(actual) == 0 && len(tc.expected) == 0 {
				return
			}
			if !slices.Equal(actual, tc.expected) {
				// let's make the error more specific and find the row it's on
				smallest := min(len(tc.expected), len(actual))
				for i := range smallest {
					if tc.expected[i] != actual[i] {
						t.Fatalf("Transpose(%#v)\ngot: %#v\nwant: %#v\n row:%d\ngot: %q\nwant: %q", tc.input, actual, tc.expected, i, actual[i], tc.expected[i])
					}
				}
				t.Fatalf("Transpose(%#v)\ngot: %#v\nwant: %#v", tc.input, actual, tc.expected)
			}
		})
	}
}
EOF

cat > cases_hidden_test.go <<'EOF'
package transpose

// This is an auto-generated file. Do not change it manually. Run the generator to update the file.
// See https://github.com/exercism/go#synchronizing-tests-and-instructions
// Source: exercism/problem-specifications
// Commit: 25c2ae5 build(deps): bump fast-uri from 3.1.0 to 3.1.2 (#2653)

type testCase struct {
	description string
	input       []string
	expected    []string
}

var testCases = []testCase{
	{
		description: "empty string",
		input:       []string{},
		expected:    []string{},
	},
	{
		description: "two characters in a row",
		input:       []string{"A1"},
		expected:    []string{"A", "1"},
	},
	{
		description: "two characters in a column",
		input:       []string{"A", "1"},
		expected:    []string{"A1"},
	},
	{
		description: "simple",
		input:       []string{"ABC", "123"},
		expected:    []string{"A1", "B2", "C3"},
	},
	{
		description: "single line",
		input:       []string{"Single line."},
		expected:    []string{"S", "i", "n", "g", "l", "e", " ", "l", "i", "n", "e", "."},
	},
	{
		description: "first line longer than second line",
		input:       []string{"The fourth line.", "The fifth line."},
		expected:    []string{"TT", "hh", "ee", "  ", "ff", "oi", "uf", "rt", "th", "h ", " l", "li", "in", "ne", "e.", "."},
	},
	{
		description: "second line longer than first line",
		input:       []string{"The first line.", "The second line."},
		expected:    []string{"TT", "hh", "ee", "  ", "fs", "ie", "rc", "so", "tn", " d", "l ", "il", "ni", "en", ".e", " ."},
	},
	{
		description: "mixed line length",
		input:       []string{"The longest line.", "A long line.", "A longer line.", "A line."},
		expected:    []string{"TAAA", "h   ", "elll", " ooi", "lnnn", "ogge", "n e.", "glr", "ei ", "snl", "tei", " .n", "l e", "i .", "n", "e", "."},
	},
	{
		description: "square",
		input:       []string{"HEART", "EMBER", "ABUSE", "RESIN", "TREND"},
		expected:    []string{"HEART", "EMBER", "ABUSE", "RESIN", "TREND"},
	},
	{
		description: "rectangle",
		input:       []string{"FRACTURE", "OUTLINED", "BLOOMING", "SEPTETTE"},
		expected:    []string{"FOBS", "RULE", "ATOP", "CLOT", "TIME", "UNIT", "RENT", "EDGE"},
	},
	{
		description: "triangle",
		input:       []string{"T", "EE", "AAA", "SSSS", "EEEEE", "RRRRRR"},
		expected:    []string{"TEASER", " EASER", "  ASER", "   SER", "    ER", "     R"},
	},
	{
		description: "jagged triangle",
		input:       []string{"11", "2", "3333", "444", "555555", "66666"},
		expected:    []string{"123456", "1 3456", "  3456", "  3 56", "    56", "    5"},
	},
}
EOF

go test ./...

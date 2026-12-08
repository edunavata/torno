#!/usr/bin/env bash
# Hidden checks for the large-eval-shorten scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > cmd/torno-eval/shorten_hidden_test.go <<'EOF'
package main

import (
	"testing"
	"unicode/utf8"
)

func TestHiddenShorten(t *testing.T) {
	tests := []struct {
		name string
		in   string
		n    int
		want string
	}{
		{"shorter", "abc", 5, "abc"},
		{"exact", "abcde", 5, "abcde"},
		{"cut", "abcdefgh", 4, "abc…"},
		{"unicode", "héllo wörld", 6, "héllo…"},
		{"unicode exact", "héllo", 5, "héllo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shorten(tt.in, tt.n)
			if got != tt.want {
				t.Errorf("shorten(%q, %d) = %q, want %q", tt.in, tt.n, got, tt.want)
			}
			if size := utf8.RuneCountInString(got); size > tt.n {
				t.Errorf("shorten(%q, %d) = %q: %d runes, want at most %d", tt.in, tt.n, got, size, tt.n)
			}
		})
	}
}
EOF

go test ./...

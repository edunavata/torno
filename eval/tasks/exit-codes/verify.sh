#!/usr/bin/env bash
# Hidden checks for the exit-codes scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > exit_codes_hidden_test.go <<'EOF'
package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestHiddenRunExitCodes(t *testing.T) {
	dir := t.TempDir()
	three := filepath.Join(dir, "three.txt")
	if err := os.WriteFile(three, []byte("a\nb\nc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing.txt")

	tests := []struct {
		name string
		args []string
		want int
	}{
		{"help long", []string{"--help"}, 0},
		{"help short", []string{"-h"}, 0},
		{"unknown flag", []string{"--bogus"}, 64},
		{"missing value", []string{"--limit"}, 64},
		{"not a number", []string{"--limit", "abc"}, 64},
		{"negative limit", []string{"--limit", "-1"}, 64},
		{"no file", nil, 64},
		{"two files", []string{"a", "b"}, 64},
		{"missing file", []string{missing}, 66},
		{"under limit", []string{"--limit", "5", three}, 0},
		{"at limit", []string{"--limit", "3", three}, 0},
		{"over limit", []string{"--limit", "2", three}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := Run(tt.args, &stdout, &stderr)
			if got != tt.want {
				t.Fatalf("Run(%q) = %d, want %d (stderr: %s)", tt.args, got, tt.want, stderr.String())
			}
		})
	}
}
EOF

go test ./...

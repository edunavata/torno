#!/usr/bin/env bash
# Hidden checks for the flag-parser scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > cli_hidden_test.go <<'EOF'
package cli

import (
	"strings"
	"testing"
)

func checkOptions(t *testing.T, got, want Options) {
	t.Helper()
	if got.Count != want.Count {
		t.Errorf("Count = %d, want %d", got.Count, want.Count)
	}
	if got.Name != want.Name {
		t.Errorf("Name = %q, want %q", got.Name, want.Name)
	}
	if got.Verbose != want.Verbose {
		t.Errorf("Verbose = %v, want %v", got.Verbose, want.Verbose)
	}
	if len(got.Args) != len(want.Args) {
		t.Fatalf("Args = %q, want %q", got.Args, want.Args)
	}
	for i := range want.Args {
		if got.Args[i] != want.Args[i] {
			t.Fatalf("Args = %q, want %q", got.Args, want.Args)
		}
	}
}

func TestHiddenParse(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want Options
	}{
		{"no arguments", nil, Options{Count: 1}},
		{"long flags", []string{"--name", "a.txt", "--count", "3", "--verbose"},
			Options{Count: 3, Name: "a.txt", Verbose: true}},
		{"long flags with equals", []string{"--name=a.txt", "--count=3"},
			Options{Count: 3, Name: "a.txt"}},
		{"short flags", []string{"-n", "a.txt", "-c", "3", "-v"},
			Options{Count: 3, Name: "a.txt", Verbose: true}},
		{"short flags with equals", []string{"-n=a.txt", "-c=3"},
			Options{Count: 3, Name: "a.txt"}},
		{"count zero", []string{"--count=0"}, Options{Count: 0}},
		{"terminator", []string{"--", "--name", "-v"},
			Options{Count: 1, Args: []string{"--name", "-v"}}},
		{"terminator alone", []string{"--"}, Options{Count: 1}},
		{"flags between positionals", []string{"a", "--verbose", "b"},
			Options{Count: 1, Verbose: true, Args: []string{"a", "b"}}},
		{"single dash", []string{"-"}, Options{Count: 1, Args: []string{"-"}}},
		{"dash value", []string{"--name", "-v"}, Options{Count: 1, Name: "-v"}},
		{"empty value", []string{"--name="}, Options{Count: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.args)
			if err != nil {
				t.Fatalf("Parse(%q) = %v", tt.args, err)
			}
			checkOptions(t, got, tt.want)
		})
	}
}

func TestHiddenParseErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"unknown long flag", []string{"--nope"}, "--nope"},
		{"unknown short flag", []string{"-x"}, "-x"},
		{"combined short flags", []string{"-vc"}, "-vc"},
		{"abbreviated long flag", []string{"--verb"}, "--verb"},
		{"missing name", []string{"--name"}, "--name"},
		{"missing count", []string{"-c"}, "-c"},
		{"count is not a number", []string{"--count", "abc"}, "--count"},
		{"negative count", []string{"--count=-1"}, "--count"},
		{"value for verbose", []string{"--verbose=1"}, "--verbose"},
		{"value for verbose after a positional", []string{"a", "-v=1"}, "-v"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.args)
			if err == nil {
				t.Fatalf("Parse(%q) = %+v, want an error", tt.args, got)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error %q does not name %q", err, tt.want)
			}
			if got.Count != 1 || got.Name != "" || got.Verbose {
				t.Fatalf("on error Parse returned %+v, want the default options", got)
			}
		})
	}
}
EOF

go test ./...

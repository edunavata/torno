#!/usr/bin/env bash
# Hidden checks for the glob-match scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > glob_hidden_test.go <<'EOF'
package glob

import (
	"fmt"
	"testing"
)

// hiddenCase is one (pattern, name, want) case of the matcher.
type hiddenCase struct {
	pattern string
	name    string
	want    bool
}

// hiddenCheckCases checks every case against Match and against a compiled
// pattern.
func hiddenCheckCases(t *testing.T, cases []hiddenCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(fmt.Sprintf("Match(%q, %q)", c.pattern, c.name), func(t *testing.T) {
			if got := Match(c.pattern, c.name); got != c.want {
				t.Errorf("Match(%q, %q) = %v, want %v", c.pattern, c.name, got, c.want)
			}
			p, err := Compile(c.pattern)
			if err != nil {
				t.Fatalf("Compile(%q) = %v, want no error", c.pattern, err)
			}
			if p == nil {
				t.Fatalf("Compile(%q) returned a nil pattern, want one", c.pattern)
			}
			if got := p.Match(c.name); got != c.want {
				t.Errorf("Compile(%q).Match(%q) = %v, want %v", c.pattern, c.name, got, c.want)
			}
		})
	}
}

// TestHiddenLiteral checks plain patterns: no wildcard, the separators and the
// empty name.
func TestHiddenLiteral(t *testing.T) {
	hiddenCheckCases(t, []hiddenCase{
		{"", "", true},
		{"", "a", false},
		{"a", "a", true},
		{"a", "b", false},
		{"a", "A", false},
		{"abc", "abc", true},
		{"abc", "abcd", false},
		{"abc", "ab", false},
		{"a/b", "a/b", true},
		{"a/b", "a/b/c", false},
		{"a/b", "ab", false},
		{"a/b", "/a/b", false},
		{"a//b", "a//b", true},
		{"/", "/", true},
	})
}

// TestHiddenStar checks '*': zero or more bytes inside one segment, never the
// separator, and consecutive stars are one star.
func TestHiddenStar(t *testing.T) {
	hiddenCheckCases(t, []hiddenCase{
		{"*", "", true},
		{"*", "a", true},
		{"*", "abc", true},
		{"*", "a/b", false},
		{"*.go", "a.go", true},
		{"*.go", "a.txt", false},
		{"*.go", "a/main.go", false},
		{"a*", "a", true},
		{"a*", "abc", true},
		{"a*", "ba", false},
		{"*a", "a", true},
		{"*a", "ba", true},
		{"*a", "ab", false},
		{"a*b", "ab", true},
		{"a*b", "axxb", true},
		{"a*b", "a/b", false},
		{"a*b*c", "aXbYc", true},
		{"a*b*c", "aXcYb", false},
		{"*x*", "x", true},
		{"*x*", "axbxc", true},
		{"*x*", "abc", false},
		{"a**b", "ab", true},
		{"a**b", "axxb", true},
		{"a**b", "a/b", false},
		{"***", "abc", true},
		{"***", "", true},
		{"***", "a/b", false},
		{"a*b", "/", false},
	})
}

// TestHiddenQuestion checks '?': exactly one byte, never the separator.
func TestHiddenQuestion(t *testing.T) {
	hiddenCheckCases(t, []hiddenCase{
		{"?", "a", true},
		{"?", "", false},
		{"?", "ab", false},
		{"?", "/", false},
		{"?", ".", false},
		{"a?c", "abc", true},
		{"a?c", "ac", false},
		{"a?c", "a/c", false},
		{"??", "ab", true},
		{"??", "a", false},
		{"?x", ".x", false},
		{".?", ".a", true},
		{"?", "é", false},
		{"??", "é", true},
		{"*", "é", true},
		{"[!a]", "é", false},
	})
}

// TestHiddenClasses checks the character classes: sets, ranges, negation, the
// literal '-' and a class that never matches the separator.
func TestHiddenClasses(t *testing.T) {
	hiddenCheckCases(t, []hiddenCase{
		{"[abc]", "a", true},
		{"[abc]", "c", true},
		{"[abc]", "d", false},
		{"[abc]", "", false},
		{"[abc]", "ab", false},
		{"[a-z]", "a", true},
		{"[a-z]", "m", true},
		{"[a-z]", "z", true},
		{"[a-z]", "M", false},
		{"[a-z]", "0", false},
		{"[!abc]", "d", true},
		{"[!abc]", "a", false},
		{"[!abc]", "", false},
		{"[!a-z]", "A", true},
		{"[!a-z]", "0", true},
		{"[!a-z]", "m", false},
		{"[a-cx-z]", "b", true},
		{"[a-cx-z]", "y", true},
		{"[a-cx-z]", "d", false},
		{"[a-]", "a", true},
		{"[a-]", "-", true},
		{"[a-]", "b", false},
		{"[-a]", "-", true},
		{"[-a]", "a", true},
		{"[-a]", "b", false},
		{"[a-c-e]", "b", true},
		{"[a-c-e]", "-", true},
		{"[a-c-e]", "e", true},
		{"[a-c-e]", "d", false},
		{"[*]", "*", true},
		{"[*]", "a", false},
		{"[?]", "?", true},
		{"a[.]b", "a.b", true},
		{"[.]x", ".x", false},
		{"[.]x", "ax", false},
		{"x[abc]y", "xby", true},
		{"x[abc]y", "xdy", false},
	})
}

// TestHiddenClassEscapes checks the backslash inside a class: an escaped byte
// is a literal member and is never a range bound.
func TestHiddenClassEscapes(t *testing.T) {
	hiddenCheckCases(t, []hiddenCase{
		{"[\\]]", "]", true},
		{"[\\]]", "a", false},
		{"[\\]a]", "]", true},
		{"[\\]a]", "a", true},
		{"[\\]a]", "b", false},
		{"[a\\-z]", "a", true},
		{"[a\\-z]", "-", true},
		{"[a\\-z]", "z", true},
		{"[a\\-z]", "b", false},
		{"[\\a]", "a", true},
		{"[\\a]", "\\", false},
	})
}

// TestHiddenDoubleStar checks '**' as a whole segment: zero or more segments,
// never an empty one, and the plain rules when it is not a whole segment.
func TestHiddenDoubleStar(t *testing.T) {
	hiddenCheckCases(t, []hiddenCase{
		{"**", "", false},
		{"**", "a", true},
		{"**", "a/b", true},
		{"**", "a/b/c", true},
		{"**", ".x", false},
		{"**", "a/.x", false},
		{"**", "a/", false},
		{"**", "/", false},
		{"**", "a//b", false},
		{"a/**", "a", true},
		{"a/**", "a/b", true},
		{"a/**", "a/b/c", true},
		{"a/**", "ab", false},
		{"a/**", "a/.b", false},
		{"a/**", "a/", false},
		{"a/**", "b/a", false},
		{"**/b", "b", true},
		{"**/b", "a/b", true},
		{"**/b", "a/x/b", true},
		{"**/b", ".a/b", false},
		{"**/b", "a/x", false},
		{"a/**/b", "a/b", true},
		{"a/**/b", "a/x/b", true},
		{"a/**/b", "a/x/y/b", true},
		{"a/**/b", "a", false},
		{"a/**/b", "a/x", false},
		{"a/**/b", "ab", false},
		{"a/**/b", "a//b", false},
		{"a/**/b", "a/.x/b", false},
		{"a/**/b", "a/x/.y/b", false},
		{"a/**/b/**/c", "a/b/c", true},
		{"a/**/b/**/c", "a/x/b/y/z/c", true},
		{"a/**/b/**/c", "a/x/c", false},
		{"**/**/b", "a/b", true},
		{"**/**/b", "a/x/y/b", true},
		{"a**/b", "ax/b", true},
		{"a**/b", "a/x/b", false},
		{"**/*", "a", true},
		{"**/*", "a/b", true},
		{"**/*", ".a", false},
		{"**/.*", ".x", true},
		{"**/.*", "a/.x", true},
		{"**/.*", "a/b", false},
		{"**/.*", ".a/b", false},
	})
}

// TestHiddenLeadingDot checks that a leading dot of a segment is only matched
// by a pattern segment whose first element is a literal dot.
func TestHiddenLeadingDot(t *testing.T) {
	hiddenCheckCases(t, []hiddenCase{
		{"*", ".", false},
		{"*", ".x", false},
		{"*", "x", true},
		{".*", ".", true},
		{".*", ".x", true},
		{".*", "x", false},
		{".*", ".x/y", false},
		{".hidden/*", ".hidden/f", true},
		{"*/f", ".hidden/f", false},
		{"*/*", ".hidden/f", false},
		{".?x", ".ax", true},
		{"?x", ".x", false},
		{"[.]x", ".x", false},
		{"[!a]x", ".x", false},
		{"\\.x", ".x", true},
		{"\\.x", "x", false},
		{"\\.", ".", true},
		{"\\.*", ".x", true},
		{"**/.x", ".x", true},
		{"**/.x", "a/.x", true},
		{"**/.x", "a/x", false},
		{"a/.*", "a/.x", true},
		{"a/*", "a/.x", false},
		{"./x", "./x", true},
		{"./x", "x", false},
	})
}

// TestHiddenEscapes checks the backslash outside a class.
func TestHiddenEscapes(t *testing.T) {
	hiddenCheckCases(t, []hiddenCase{
		{"\\*", "*", true},
		{"\\*", "a", false},
		{"\\*", "**", false},
		{"\\?", "?", true},
		{"\\?", "a", false},
		{"\\[", "[", true},
		{"\\\\", "\\", true},
		{"\\\\", "a", false},
		{"\\a", "a", true},
		{"a\\*b", "a*b", true},
		{"a\\*b", "axb", false},
		{"\\*\\*", "**", true},
		{"\\*\\*", "a*b", false},
		{"\\*\\*", "a/b", false},
	})
}

// hiddenBadPatterns are the patterns Compile has to reject.
var hiddenBadPatterns = []string{
	"[",
	"[a",
	"[!",
	"[!a",
	"[]",
	"[!]",
	"[]a]",
	"[!]a]",
	"[z-a]",
	"a[b",
	"[a-",
	"[a-\\",
	"[\\]",
	"\\",
	"a\\",
	"a/b[",
}

// TestHiddenCompileErrors checks that a malformed pattern is reported by
// Compile and matches nothing.
func TestHiddenCompileErrors(t *testing.T) {
	for _, pattern := range hiddenBadPatterns {
		t.Run(fmt.Sprintf("Compile(%q)", pattern), func(t *testing.T) {
			p, err := Compile(pattern)
			if err == nil {
				t.Fatalf("Compile(%q) = %v, nil; want an error", pattern, p)
			}
		})
	}
}

// TestHiddenMatchMalformed checks that Match reports false, without panicking,
// for every malformed pattern.
func TestHiddenMatchMalformed(t *testing.T) {
	names := []string{"", "a", ".x", "a/b", "[", "\\"}
	for _, pattern := range hiddenBadPatterns {
		for _, name := range names {
			if Match(pattern, name) {
				t.Errorf("Match(%q, %q) = true, want false for a malformed pattern", pattern, name)
			}
		}
	}
}

// TestHiddenCompileValid checks that the patterns that are well formed compile
// without an error.
func TestHiddenCompileValid(t *testing.T) {
	good := []string{
		"",
		"*",
		"***",
		"a/b",
		"**",
		"a/**/b",
		"**/b/**",
		"[a-z]",
		"[!a]",
		"[a-]",
		"[-a]",
		"[a-c-e]",
		"[\\]]",
		"[a\\-z]",
		"\\*",
		"\\.",
		"\\\\",
		".*",
		"a?c",
	}
	for _, pattern := range good {
		t.Run(fmt.Sprintf("Compile(%q)", pattern), func(t *testing.T) {
			p, err := Compile(pattern)
			if err != nil {
				t.Fatalf("Compile(%q) = %v, want no error", pattern, err)
			}
			if p == nil {
				t.Fatalf("Compile(%q) returned a nil pattern, want one", pattern)
			}
		})
	}
}

// TestHiddenCompiledReuse checks that one compiled pattern matches many names
// and that two patterns do not share state.
func TestHiddenCompiledReuse(t *testing.T) {
	p, err := Compile("src/**/*.go")
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	names := []struct {
		name string
		want bool
	}{
		{"src/a.go", true},
		{"src/pkg/a.go", true},
		{"src/pkg/deep/a.go", true},
		{"src/a.txt", false},
		{"src/.a.go", false},
		{"lib/a.go", false},
	}
	for _, tt := range names {
		if got := p.Match(tt.name); got != tt.want {
			t.Errorf("Match(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}

	other, err := Compile("*.txt")
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if !other.Match("a.txt") {
		t.Error("Match(\"a.txt\") = false, want true")
	}
	if p.Match("a.txt") {
		t.Error("the first pattern matches a name of the second one")
	}
}
EOF

go test ./...

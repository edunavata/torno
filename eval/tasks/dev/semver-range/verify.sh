#!/usr/bin/env bash
# Hidden checks for the semver-range scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > semver_hidden_test.go <<'EOF'
package semver

import (
	"slices"
	"testing"
)

// hvParse parses s and fails the test when it is invalid.
func hvParse(t *testing.T, s string) Version {
	t.Helper()
	v, err := Parse(s)
	if err != nil {
		t.Fatalf("Parse(%q): %v, want no error", s, err)
	}
	return v
}

// hvEqual reports whether a and b are the same version.
func hvEqual(a, b Version) bool {
	return a.Major == b.Major && a.Minor == b.Minor && a.Patch == b.Patch &&
		slices.Equal(a.Pre, b.Pre) && slices.Equal(a.Build, b.Build)
}

// hvRange parses expr and fails the test when it is invalid.
func hvRange(t *testing.T, expr string) Range {
	t.Helper()
	r, err := ParseRange(expr)
	if err != nil {
		t.Fatalf("ParseRange(%q): %v, want no error", expr, err)
	}
	return r
}

// TestHiddenParseValid checks the versions Parse accepts, the fields they
// carry and the canonical form String returns.
func TestHiddenParseValid(t *testing.T) {
	tests := []struct {
		in   string
		want Version
	}{
		{"0.0.0", Version{}},
		{"1.2.3", Version{Major: 1, Minor: 2, Patch: 3}},
		{"10.20.30", Version{Major: 10, Minor: 20, Patch: 30}},
		{"18446744073709551615.0.0", Version{Major: 18446744073709551615}},
		{"0.0.18446744073709551615", Version{Patch: 18446744073709551615}},
		{"1.0.0-alpha", Version{Major: 1, Pre: []string{"alpha"}}},
		{"1.0.0-alpha.1", Version{Major: 1, Pre: []string{"alpha", "1"}}},
		{"1.0.0-0.3.7", Version{Major: 1, Pre: []string{"0", "3", "7"}}},
		{"1.0.0-x.7.z.92", Version{Major: 1, Pre: []string{"x", "7", "z", "92"}}},
		{"1.0.0-alpha.beta", Version{Major: 1, Pre: []string{"alpha", "beta"}}},
		{"1.0.0-rc.1", Version{Major: 1, Pre: []string{"rc", "1"}}},
		{"1.0.0--", Version{Major: 1, Pre: []string{"-"}}},
		{"1.0.0-alpha-", Version{Major: 1, Pre: []string{"alpha-"}}},
		{"1.0.0-0A", Version{Major: 1, Pre: []string{"0A"}}},
		{"1.0.0-0A.is.legal", Version{Major: 1, Pre: []string{"0A", "is", "legal"}}},
		{"1.0.0-99999999999999999999", Version{Major: 1, Pre: []string{"99999999999999999999"}}},
		{"1.0.0+20130313144700", Version{Major: 1, Build: []string{"20130313144700"}}},
		{"1.0.0+001", Version{Major: 1, Build: []string{"001"}}},
		{"1.0.0+exp.sha.5114f85", Version{Major: 1, Build: []string{"exp", "sha", "5114f85"}}},
		{"1.0.0-alpha+001", Version{Major: 1, Pre: []string{"alpha"}, Build: []string{"001"}}},
		{"1.0.0-alpha.1+build.1", Version{Major: 1, Pre: []string{"alpha", "1"}, Build: []string{"build", "1"}}},
		{"1.0.0-beta+exp.sha.5114f85", Version{Major: 1, Pre: []string{"beta"}, Build: []string{"exp", "sha", "5114f85"}}},
		{"1.0.0-0+0", Version{Major: 1, Pre: []string{"0"}, Build: []string{"0"}}},
		{"1.0.0-a-b.c-d", Version{Major: 1, Pre: []string{"a-b", "c-d"}}},
		{"1.0.0+20130313144700-alpha", Version{Major: 1, Build: []string{"20130313144700-alpha"}}},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := Parse(tt.in)
			if err != nil {
				t.Fatalf("Parse(%q): %v, want no error", tt.in, err)
			}
			if !hvEqual(got, tt.want) {
				t.Fatalf("Parse(%q) = %+v, want %+v", tt.in, got, tt.want)
			}
			if s := got.String(); s != tt.in {
				t.Fatalf("Parse(%q).String() = %q, want the input back", tt.in, s)
			}
		})
	}
}

// TestHiddenParseInvalid checks the strings Parse rejects.
func TestHiddenParseInvalid(t *testing.T) {
	invalid := []string{
		"",
		"1",
		"1.",
		"1.2",
		"1.2.",
		"1.2.3.4",
		"01.2.3",
		"1.02.3",
		"1.2.03",
		"00.0.0",
		"1.2.3-01",
		"1.2.3-00",
		"1.2.3-alpha.01",
		"1.2.3-alpha.00",
		"1.2.3-",
		"1.2.3+",
		"1.2.3-alpha..1",
		"1.2.3-alpha.",
		"1.2.3-.alpha",
		"1.2.3-.+x",
		"1.2.3-.alpha",
		"1.2.3-alpha+",
		"1.2.3-alpha+beta+gamma",
		"v1.2.3",
		"=1.2.3",
		" 1.2.3",
		"1.2.3 ",
		"1.2.3-alpha ",
		"1.2.3-a b",
		"1.2.3_1",
		"1.2.3-α",
		"1.2.3-alpha!",
		"1.2.3+build ",
		"18446744073709551616.0.0",
		"0.0.18446744073709551616",
		"-1.2.3",
		"+1.2.3",
		"1.2.-3",
		"1.2.3alpha",
		"1.2.3-alpha-beta+",
	}
	for _, s := range invalid {
		t.Run(s, func(t *testing.T) {
			if v, err := Parse(s); err == nil {
				t.Fatalf("Parse(%q) = %+v, want an error", s, v)
			}
		})
	}
}

// TestHiddenCompare checks the precedence rules, pre-release identifiers
// included.
func TestHiddenCompare(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"0.0.0", "0.0.0", 0},
		{"0.0.1", "0.0.0", 1},
		{"1.0.0", "2.0.0", -1},
		{"2.0.0", "2.1.0", -1},
		{"2.1.0", "2.1.1", -1},
		{"1.2.10", "1.2.9", 1},
		{"1.0.0-alpha", "1.0.0", -1},
		{"1.0.0", "1.0.0-alpha", 1},
		{"1.0.0-alpha", "1.0.0-alpha", 0},
		{"1.0.0-alpha", "1.0.0-alpha.1", -1},
		{"1.0.0-alpha.1", "1.0.0-alpha.beta", -1},
		{"1.0.0-alpha.beta", "1.0.0-beta", -1},
		{"1.0.0-beta", "1.0.0-beta.2", -1},
		{"1.0.0-beta.2", "1.0.0-beta.11", -1},
		{"1.0.0-beta.11", "1.0.0-rc.1", -1},
		{"1.0.0-rc.1", "1.0.0", -1},
		{"1.0.0-0", "1.0.0-1", -1},
		{"1.0.0-2", "1.0.0-10", -1},
		{"1.0.0-10", "1.0.0-9", 1},
		{"1.0.0-9", "1.0.0-a", -1},
		{"1.0.0-a", "1.0.0-b", -1},
		{"1.0.0-a.9", "1.0.0-a.10", -1},
		{"1.0.0-a.10", "1.0.0-a.2", 1},
		{"1.0.0-a9", "1.0.0-a10", 1},
		{"1.0.0-a10", "1.0.0-a2", -1},
		{"1.0.0-1", "1.0.0-a", -1},
		{"1.0.0-a.1", "1.0.0-a", 1},
		{"1.0.0-1.a", "1.0.0-a.1", -1},
		{"1.0.0-18446744073709551616", "1.0.0-18446744073709551615", 1},
		{"1.0.0-18446744073709551615", "1.0.0-18446744073709551616", -1},
		{"1.0.0+build.1", "1.0.0", 0},
		{"1.0.0+build.1", "1.0.0+build.2", 0},
		{"1.0.0-alpha+a", "1.0.0-alpha+b", 0},
		{"1.0.0-alpha.1+b", "1.0.0-alpha.1", 0},
		{"1.0.0-alpha.1.2", "1.0.0-alpha.1", 1},
		{"1.0.0-alpha.beta", "1.0.0-alpha.beta", 0},
		{"2.0.0-alpha", "1.0.0", 1},
		{"1.0.0-alpha", "0.9.9", 1},
		{"1.0.0--", "1.0.0---", -1},
		{"1.0.0-a.1.0", "1.0.0-a.1", 1},
	}
	for _, tt := range tests {
		t.Run(tt.a+" vs "+tt.b, func(t *testing.T) {
			a := hvParse(t, tt.a)
			b := hvParse(t, tt.b)
			if got := Compare(a, b); got != tt.want {
				t.Fatalf("Compare(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
			}
			if got := Compare(b, a); got != -tt.want {
				t.Fatalf("Compare(%q, %q) = %d, want %d", tt.b, tt.a, got, -tt.want)
			}
		})
	}
}

// TestHiddenRangeContains checks the range forms and the pre-release rule.
func TestHiddenRangeContains(t *testing.T) {
	tests := []struct {
		expr    string
		version string
		want    bool
	}{
		// The star and empty expressions.
		{"*", "0.0.0", true},
		{"*", "1.2.3", true},
		{"*", "18446744073709551615.0.0", true},
		{"*", "1.2.3+build", true},
		{"*", "1.2.3-alpha", false},
		{"*", "1.2.3-0", false},
		{"", "1.2.3", true},
		{"   ", "1.2.3", true},
		{"\t1.2.3\t", "1.2.3", true},
		{"1.2.3\t||\t2.0.0", "2.0.0", true},
		{"1.2.3\t||\t2.0.0", "1.2.3", true},
		{"x", "5.0.0", true},
		{"X", "1.2.3", true},
		{"x", "1.0.0-rc.1", false},
		{"x.5.2", "1.2.3", true},

		// An exact version.
		{"1.2.3", "1.2.3", true},
		{"1.2.3", "1.2.4", false},
		{"1.2.3", "1.2.2", false},
		{"1.2.3", "1.2.30", false},
		{"1.2.3", "1.2.3-alpha", false},
		{"1.2.3", "1.2.3+build", true},
		{"=1.2.3", "1.2.3", true},
		{"=1.2.3", "2.0.0", false},
		{"=1.2.3-alpha", "1.2.3-alpha", true},
		{"=1.2.3-alpha", "1.2.3-beta", false},
		{"1.2.3-alpha", "1.2.3-alpha", true},
		{"1.2.3-alpha", "1.2.3", false},
		{"1.2.3-alpha", "1.2.3-alpha.1", false},
		{"1.2.3-alpha", "1.2.3-alpha+beta", true},

		// The comparison operators.
		{">=1.2.3", "1.2.3", true},
		{">=1.2.3", "1.9.9", true},
		{">=1.2.3", "1.2.2", false},
		{">=1.2.3", "2.0.0", true},
		{">=1.2.3", "1.2.4-alpha", false},
		{">1.2.3", "1.2.4", true},
		{">1.2.3", "1.2.3", false},
		{">1.2.3", "2.0.0", true},
		{">1.2.3", "2.0.0-alpha", false},
		{">1.2.3-alpha", "1.2.3-beta", true},
		{">1.2.3-alpha", "1.2.3-alpha", false},
		{">1.2.3-alpha", "1.2.3", true},
		{"<=1.2.3", "1.2.3", true},
		{"<=1.2.3", "1.2.4", false},
		{"<=1.2.3", "1.2.2", true},
		{"<1.2.3", "1.2.2", true},
		{"<1.2.3", "1.2.3", false},
		{"<2.0.0", "1.9.9", true},
		{"<1.0.0", "1.0.0-alpha", false},
		{"<1.2.3-beta", "1.2.3-alpha", true},
		{"<1.2.3-beta", "1.2.3-beta", false},
		{"<1.2.3-beta", "1.2.3-beta.0", false},
		{"<=1.2.3-beta", "1.2.3-beta", true},

		// Sets of comparators.
		{">=1.2.3 <2.0.0", "1.2.3", true},
		{">=1.2.3 <2.0.0", "1.9.9", true},
		{">=1.2.3 <2.0.0", "1.9.9+build", true},
		{">=1.2.3 <2.0.0", "2.0.0", false},
		{">=1.2.3 <2.0.0", "1.2.2", false},
		{">=1.2.3 <2.0.0", "1.2.3-alpha", false},
		{">=1.2.3-alpha <2.0.0", "1.2.3-alpha", true},
		{">=1.2.3-alpha <2.0.0", "1.2.3-beta", true},
		{">=1.2.3-alpha <2.0.0", "1.2.3", true},
		{">=1.2.3-alpha <2.0.0", "1.2.4-alpha", false},
		{">=1.2.3-alpha <2.0.0", "1.3.0-beta", false},
		{">=1.2.3-alpha <2.0.0", "1.2.2", false},
		{">=1.0.0-alpha <1.0.0", "1.0.0-beta", true},
		{"=2.0.0 >=1.2.3", "2.0.0", true},
		{"=2.0.0 >=1.2.3", "2.1.0", false},

		// x-ranges.
		{"1.x", "1.0.0", true},
		{"1.x", "1.9.9", true},
		{"1.x", "2.0.0", false},
		{"1.x", "0.9.9", false},
		{"1.x", "1.2.3-alpha", false},
		{"1", "1.9.9", true},
		{"1", "2.0.0", false},
		{"1", "0.9.9", false},
		{"1.2", "1.2.0", true},
		{"1.2", "1.2.9", true},
		{"1.2", "1.3.0", false},
		{"1.2", "1.1.9", false},
		{"1.2.x", "1.2.9", true},
		{"1.2.x", "1.3.0", false},
		{"1.*", "1.5.0", true},
		{"1.x.5", "1.9.9", true},
		{"1.x.5", "2.0.0", false},
		{"=1.2", "1.2.5", true},
		{"=1.x", "1.9.9", true},
		{"=1.2.x", "1.2.9", true},
		{"=1.2.x", "1.3.0", false},

		// Caret.
		{"^1.2.3", "1.2.3", true},
		{"^1.2.3", "1.2.9", true},
		{"^1.2.3", "1.9.9", true},
		{"^1.2.3", "2.0.0", false},
		{"^1.2.3", "1.2.2", false},
		{"^1.2.3", "1.2.3-alpha", false},
		{"^0.2.3", "0.2.3", true},
		{"^0.2.3", "0.2.9", true},
		{"^0.2.3", "0.3.0", false},
		{"^0.2.3", "0.2.2", false},
		{"^0.0.3", "0.0.3", true},
		{"^0.0.3", "0.0.4", false},
		{"^0.0.3", "0.1.0", false},
		{"^1.2", "1.2.0", true},
		{"^1.2", "1.2.9", true},
		{"^1.2", "1.3.0", true},
		{"^1.2", "2.0.0", false},
		{"^1", "1.0.0", true},
		{"^1", "1.9.9", true},
		{"^1", "2.0.0", false},
		{"^1", "0.9.9", false},
		{"^0", "0.0.0", true},
		{"^0", "0.9.9", true},
		{"^0", "1.0.0", false},
		{"^0.0", "0.0.0", true},
		{"^0.0", "0.0.9", true},
		{"^0.0", "0.1.0", false},
		{"^0.x", "0.5.0", true},
		{"^0.x", "1.0.0", false},
		{"^1.2.x", "1.2.9", true},
		{"^1.2.x", "1.3.0", true},
		{"^1.2.x", "2.0.0", false},
		{"^x", "9.9.9", true},
		{"^x", "1.0.0-rc.1", false},
		{"^1.2.3-alpha", "1.2.3-alpha", true},
		{"^1.2.3-alpha", "1.2.3-beta", true},
		{"^1.2.3-alpha", "1.2.3", true},
		{"^1.2.3-alpha", "1.3.0-beta", false},
		{"^1.2.3-alpha", "1.2.4-alpha", false},
		{"^1.2.3-alpha", "2.0.0", false},
		{"^0.0.3-alpha", "0.0.3-beta", true},
		{"^0.0.3-alpha", "0.0.3", true},
		{"^0.0.3-alpha", "0.0.4-beta", false},
		{"^0.0.3-alpha", "0.0.2", false},

		// Tilde.
		{"~1.2.3", "1.2.3", true},
		{"~1.2.3", "1.2.9", true},
		{"~1.2.3", "1.3.0", false},
		{"~1.2.3", "1.2.2", false},
		{"~1.2", "1.2.0", true},
		{"~1.2", "1.2.9", true},
		{"~1.2", "1.3.0", false},
		{"~1.2", "2.0.0", false},
		{"~1", "1.0.0", true},
		{"~1", "1.9.9", true},
		{"~1", "2.0.0", false},
		{"~1", "0.9.9", false},
		{"~0.2.3", "0.2.3", true},
		{"~0.2.3", "0.2.9", true},
		{"~0.2.3", "0.3.0", false},
		{"~0.0.3", "0.0.3", true},
		{"~0.0.3", "0.0.4", true},
		{"~0.0.3", "0.0.9", true},
		{"~0.0.3", "0.1.0", false},
		{"~1.2.x", "1.2.9", true},
		{"~1.2.x", "1.3.0", false},
		{"~x", "1.2.3", true},
		{"~1.2.3-beta", "1.2.3-beta", true},
		{"~1.2.3-beta", "1.2.3", true},
		{"~1.2.3-beta", "1.2.3-alpha", false},
		{"~1.2.3-beta", "1.2.4-beta", false},
		{"~1.2.3-beta", "1.3.0-beta", false},

		// Alternatives.
		{">=1.2.3 <2.0.0 || >=3.0.0", "1.2.3", true},
		{">=1.2.3 <2.0.0 || >=3.0.0", "1.9.9", true},
		{">=1.2.3 <2.0.0 || >=3.0.0", "3.0.0", true},
		{">=1.2.3 <2.0.0 || >=3.0.0", "2.5.0", false},
		{">=1.2.3 <2.0.0 || >=3.0.0", "1.2.3-alpha", false},
		{">=1.2.3 <2.0.0 || >=3.0.0", "3.0.0-alpha", false},
		{">=1.2.3 <2.0.0 || >=3.0.0-beta", "3.0.0-beta", true},
		{">=1.2.3 <2.0.0 || >=3.0.0-beta", "3.0.0", true},
		{">=1.2.3 <2.0.0 || >=3.0.0-beta", "3.0.1-beta", false},
		{"1.2.3-alpha || 1.2.4-beta", "1.2.3-alpha", true},
		{"1.2.3-alpha || 1.2.4-beta", "1.2.4-beta", true},
		{"1.2.3-alpha || 1.2.4-beta", "1.2.3-beta", false},
		{"1.2.3 || 2.0.0", "1.2.3", true},
		{"1.2.3 || 2.0.0", "2.0.0", true},
		{"1.2.3 || 2.0.0", "2.0.0+build", true},
		{"1.2.3 || 2.0.0", "1.5.0", false},
		{"* || 1.2.3", "9.9.9", true},
		{"* || 1.2.3", "9.9.9-alpha", false},
		{">=1.0.0-alpha <1.0.0 || 1.0.0", "1.0.0-beta", true},
		{">=1.0.0 <1.0.0 || 1.0.0-beta", "1.0.0-beta", true},
	}
	for _, tt := range tests {
		t.Run(tt.expr+" "+tt.version, func(t *testing.T) {
			r := hvRange(t, tt.expr)
			v := hvParse(t, tt.version)
			if got := r.Contains(v); got != tt.want {
				t.Fatalf("ParseRange(%q).Contains(%q) = %v, want %v", tt.expr, tt.version, got, tt.want)
			}
		})
	}
}

// TestHiddenParseRangeInvalid checks the expressions ParseRange rejects.
func TestHiddenParseRangeInvalid(t *testing.T) {
	invalid := []string{
		">=",
		">",
		"<=",
		"<",
		"^",
		"~",
		"=",
		">1.2",
		">=1.2",
		"<1.2",
		"<=1",
		">=1",
		">=1.x",
		">1.2.x",
		"<1.*",
		"<=x",
		"<*",
		">= 1.2.3",
		"> 1.2.3",
		"= 1.2.3",
		"1.2.3 - 2.0.0",
		"1.2.3 -",
		"1.2.3||",
		"||1.2.3",
		"1.2.3 || || 2.0.0",
		" 1.2.3 || ",
		"!1.2.3",
		"1.2.3,2.0.0",
		"01.2.3",
		"1.02.3",
		"1.2.03",
		"1.2.3-01",
		"1.2.3-alpha..1",
		"^1.2.3+build",
		"1.2.3+build",
		"1.2.3-alpha+build",
		"~1.2-alpha",
		"^1.x-alpha",
		"~1.2.x-beta",
		"1.2.3.4",
		"1.2.x.4",
		">=18446744073709551616.0.0",
		"1.2.3-",
		"1.2.3-alpha.",
		"1.2.3α",
		"v1.2.3",
		"1.2.3 >",
		"1.2.3 ~",
		"1.2.3 || 2.0.x-alpha",
	}
	for _, expr := range invalid {
		t.Run(expr, func(t *testing.T) {
			if r, err := ParseRange(expr); err == nil {
				t.Fatalf("ParseRange(%q) = %+v, want an error", expr, r)
			}
		})
	}
}
EOF

go test ./...

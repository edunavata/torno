package main

import (
	"fmt"
	"go/parser"
	"go/token"
	"testing"
)

// sitesOf parses src and returns its mutation sites.
func sitesOf(t *testing.T, src string) []site {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return findSites("x.go", []byte(src), fset, f)
}

// kindLines is the "kind@line" list of sites, for the table tests.
func kindLines(sites []site) []string {
	lines := make([]string, 0, len(sites))
	for _, s := range sites {
		lines = append(lines, fmt.Sprintf("%s@%d", s.Kind, s.Line))
	}
	return lines
}

func TestFindSites(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{
			"nothing to mutate",
			"package p\n\nfunc f() {}\n",
			nil,
		},
		{
			"less than",
			"package p\n\nfunc f(a, b int) bool { return a < b }\n",
			[]string{"compare@3"},
		},
		{
			"less than or equal",
			"package p\n\nfunc f(a, b int) bool { return a <= b }\n",
			[]string{"compare@3"},
		},
		{
			"greater than",
			"package p\n\nfunc f(a, b int) bool { return a > b }\n",
			[]string{"compare@3"},
		},
		{
			"greater than or equal",
			"package p\n\nfunc f(a, b int) bool { return a >= b }\n",
			[]string{"compare@3"},
		},
		{
			"equal",
			"package p\n\nfunc f(a, b int) bool { return a == b }\n",
			[]string{"compare@3"},
		},
		{
			"not equal",
			"package p\n\nfunc f(a, b int) bool { return a != b }\n",
			[]string{"compare@3"},
		},
		{
			"sum is not a relational operator",
			"package p\n\nfunc f(a, b int) int { return a + b }\n",
			nil,
		},
		{
			"and",
			"package p\n\nfunc f(a, b bool) bool { return a && b }\n",
			[]string{"bool-op@3"},
		},
		{
			"or",
			"package p\n\nfunc f(a, b bool) bool { return a || b }\n",
			[]string{"bool-op@3"},
		},
		{
			"if condition",
			"package p\n\nfunc f(ok bool) { if ok { } }\n",
			[]string{"negate@3"},
		},
		{
			"if condition with a comparison",
			"package p\n\nfunc f(a, b int) { if a > b { } }\n",
			[]string{"negate@3", "compare@3"},
		},
		{
			"return that ends an if",
			"package p\n\nfunc f(ok bool) { if ok {\n\t\treturn\n\t} }\n",
			[]string{"negate@3", "drop-return@4"},
		},
		{
			"return that ends a case",
			"package p\n\nfunc f(ok bool) string {\n\tswitch {\n\tcase ok:\n\t\treturn \"x\"\n\t}\n\treturn \"y\"\n}\n",
			[]string{"drop-return@6"},
		},
		{
			"return that ends a function body",
			"package p\n\nfunc f() string {\n\treturn \"x\"\n}\n",
			nil,
		},
		{
			"return of an if that ends a function",
			"package p\n\nfunc f(ok bool) {\n\tif ok {\n\t\treturn\n\t}\n}\n",
			[]string{"negate@4", "drop-return@5"},
		},
		{
			"return in the middle of a block",
			"package p\n\nfunc f() {\n\t{\n\t\treturn\n\t\tprintln(\"dead\")\n\t}\n}\n",
			nil,
		},
		{
			"integer constant",
			"package p\n\nfunc f() int { return 10 }\n",
			[]string{"const+1@3", "const-1@3"},
		},
		{
			"hexadecimal constant",
			"package p\n\nfunc f() int { return 0x10 }\n",
			nil,
		},
		{
			"constant with a separator",
			"package p\n\nfunc f() int { return 1_000 }\n",
			nil,
		},
		{
			"binary and octal constants",
			"package p\n\nfunc f() int { return 0b1 }\n\nfunc g() int { return 0o17 }\n",
			nil,
		},
		{
			"float and string constants",
			"package p\n\nfunc f() (float64, string) { return 1.5, \"x\" }\n",
			nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := kindLines(sitesOf(t, tt.src))
			if len(got) != len(tt.want) {
				t.Fatalf("sites = %v, want %v", got, tt.want)
			}
			for i := range tt.want {
				if got[i] != tt.want[i] {
					t.Fatalf("sites = %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestDecimalInt(t *testing.T) {
	tests := []struct {
		src  string
		want int64
		ok   bool
	}{
		{"0", 0, true},
		{"7", 7, true},
		{"10", 10, true},
		{"9223372036854775807", 9223372036854775807, true},
		{"9223372036854775808", 0, false},
		{"", 0, false},
		{"07", 0, false},
		{"0x10", 0, false},
		{"0b1", 0, false},
		{"1_000", 0, false},
		{"1.5", 0, false},
		{"-1", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			got, ok := decimalInt(tt.src)
			if ok != tt.ok || (ok && got != tt.want) {
				t.Fatalf("decimalInt(%q) = %d, %v, want %d, %v", tt.src, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestSample(t *testing.T) {
	sites := make([]site, 0, 50)
	for i := 0; i < 50; i++ {
		sites = append(sites, site{File: "x.go", Line: i + 1, Kind: kindCompare,
			Mut: mutation{edits: []edit{{start: i, end: i + 1, text: ">="}}}})
	}

	if got := sample(sites, 0, 7); len(got) != len(sites) {
		t.Fatalf("sample(sites, 0, 7) = %d sites, want all %d", len(got), len(sites))
	}
	if got := sample(sites, 3, 7); len(got) != 3 {
		t.Fatalf("sample(sites, 3, 7) = %d sites, want 3", len(got))
	}

	first := sample(sites, 10, 7)
	again := sample(sites, 10, 7)
	other := sample(sites, 10, 8)
	if fmt.Sprint(first) != fmt.Sprint(again) {
		t.Fatalf("sample with one seed is not deterministic: %v, %v", first, again)
	}
	if fmt.Sprint(first) == fmt.Sprint(other) {
		t.Fatalf("two seeds picked the same sites: %v", first)
	}
	for i := 1; i < len(first); i++ {
		if first[i-1].Line >= first[i].Line {
			t.Fatalf("sample is not in site order: %v", kindLines(first))
		}
	}
}

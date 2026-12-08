#!/usr/bin/env bash
# Hidden checks for the toml-subset scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > conf_hidden_test.go <<'EOF'
package conf

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"testing"
)

// hcEqual reports whether two decoded values are the same, NaN included.
func hcEqual(a, b any) bool {
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, v := range av {
			other, ok := bv[k]
			if !ok || !hcEqual(v, other) {
				return false
			}
		}
		return true
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !hcEqual(av[i], bv[i]) {
				return false
			}
		}
		return true
	case float64:
		bv, ok := b.(float64)
		if !ok {
			return false
		}
		if math.IsNaN(av) {
			return math.IsNaN(bv)
		}
		return av == bv
	default:
		return a == b
	}
}

// hcDump renders a decoded value for a failure message.
func hcDump(v any) string {
	switch v := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%q: %s", k, hcDump(v[k])))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case []any:
		parts := make([]string, 0, len(v))
		for _, e := range v {
			parts = append(parts, hcDump(e))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case string:
		return fmt.Sprintf("%q", v)
	case float64:
		return fmt.Sprintf("%g", v)
	default:
		return fmt.Sprintf("%v", v)
	}
}

// hcCheck parses src and compares the whole document with want.
func hcCheck(t *testing.T, src string, want map[string]any) {
	t.Helper()
	got, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse(%q) returned the error %v, want no error", src, err)
	}
	if !hcEqual(want, got) {
		t.Fatalf("Parse(%q) = %s, want %s", src, hcDump(got), hcDump(want))
	}
}

// hcValue parses "x = ..." and compares the value of x with want.
func hcValue(t *testing.T, src string, want any) {
	t.Helper()
	hcCheck(t, src, map[string]any{"x": want})
}

// hcHasLine reports whether an error message names the line as "line N".
func hcHasLine(msg string, n int) bool {
	prefix := fmt.Sprintf("line %d", n)
	for i := 0; i+len(prefix) <= len(msg); i++ {
		if msg[i:i+len(prefix)] != prefix {
			continue
		}
		end := i + len(prefix)
		if end == len(msg) || msg[end] < '0' || msg[end] > '9' {
			return true
		}
	}
	return false
}

// hcError parses src and fails the test when it does not fail with an error
// that names wantLine (0 means any line).
func hcError(t *testing.T, src string, wantLine int) {
	t.Helper()
	_, err := Parse([]byte(src))
	if err == nil {
		t.Fatalf("Parse(%q) returned no error, want one", src)
	}
	if wantLine != 0 && !hcHasLine(err.Error(), wantLine) {
		t.Fatalf("Parse(%q) failed with %q, want the line %d in it", src, err, wantLine)
	}
}

// TestHiddenStrings checks the four kinds of string.
func TestHiddenStrings(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want any
	}{
		{"basic", `x = "hello"`, "hello"},
		{"basic empty", `x = ""`, ""},
		{"basic escapes", `x = "a\tb\nc\"d\\e"`, "a\tb\nc\"d\\e"},
		{"basic control escapes", `x = "\b\f\r"`, "\b\f\r"},
		{"basic unicode short", `x = "\u0041\u00e9\u4e16"`, "Aé世"},
		{"basic unicode long", `x = "\U0001F600"`, "😀"},
		{"basic hash", `x = "a # b"`, "a # b"},
		{"basic tab", "x = \"a\tb\"", "a\tb"},
		{"literal", `x = 'C:\path\no\escape'`, `C:\path\no\escape`},
		{"literal empty", `x = ''`, ""},
		{"literal quotes", `x = 'a "b" c'`, `a "b" c`},
		{"literal hash", `x = 'a # b'`, "a # b"},
		{"multi-line basic", "x = \"\"\"\nhello\nworld\"\"\"", "hello\nworld"},
		{"multi-line basic one line", "x = \"\"\"hello\"\"\"", "hello"},
		{"multi-line basic trims one newline", "x = \"\"\"\n  hello\"\"\"", "  hello"},
		{"multi-line basic escapes", "x = \"\"\"\na\\t\"b\"\n\"\"\"", "a\t\"b\"\n"},
		{"multi-line basic line-ending backslash", "x = \"\"\"one \\\n   two\"\"\"", "one two"},
		{"multi-line basic two continuations", "x = \"\"\"one\\\n\\\n   two\"\"\"", "onetwo"},
		{"multi-line literal", "x = '''\none\ntwo'''", "one\ntwo"},
		{"multi-line literal keeps the backslash", "x = '''a \\\nb'''", "a \\\nb"},
		{"multi-line literal keeps quotes", `x = '''a "b" c'''`, `a "b" c`},
		{"multi-line literal empty", "x = ''''''", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hcValue(t, tt.src, tt.want)
		})
	}
}

// TestHiddenIntegers checks the four bases, the sign and the underscores.
func TestHiddenIntegers(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want any
	}{
		{"zero", `x = 0`, int64(0)},
		{"decimal", `x = 42`, int64(42)},
		{"positive sign", `x = +42`, int64(42)},
		{"negative sign", `x = -42`, int64(-42)},
		{"underscores", `x = 1_000`, int64(1000)},
		{"many underscores", `x = 1_2_3`, int64(123)},
		{"hex", `x = 0xDEADBEEF`, int64(0xDEADBEEF)},
		{"hex underscores", `x = 0xdead_beef`, int64(0xdeadbeef)},
		{"hex zero", `x = 0x0`, int64(0)},
		{"hex signed", `x = +0x1F`, int64(31)},
		{"octal", `x = 0o755`, int64(493)},
		{"octal underscores", `x = 0o7_5_5`, int64(493)},
		{"binary", `x = 0b1010_1010`, int64(170)},
		{"binary signed", `x = -0b101`, int64(-5)},
		{"max", `x = 9223372036854775807`, int64(math.MaxInt64)},
		{"min", `x = -9223372036854775808`, int64(math.MinInt64)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hcValue(t, tt.src, tt.want)
		})
	}
}

// TestHiddenFloats checks the fractions, the exponents and the special values.
func TestHiddenFloats(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want any
	}{
		{"zero", `x = 0.0`, 0.0},
		{"fraction", `x = 1.5`, 1.5},
		{"negative", `x = -0.5`, -0.5},
		{"positive", `x = +3.25`, 3.25},
		{"exponent", `x = 1e5`, 1e5},
		{"upper exponent", `x = 1E5`, 1e5},
		{"positive exponent", `x = 1e+5`, 1e5},
		{"negative exponent", `x = 1e-5`, 1e-5},
		{"scientific", `x = 6.02e23`, 6.02e23},
		{"integer with exponent", `x = 5e2`, 500.0},
		{"underscores", `x = 1_000.5`, 1000.5},
		{"underscores both sides", `x = 1_0.5_0`, 10.5},
		{"underscore in the exponent", `x = 0.5e1_0`, 0.5e10},
		{"inf", `x = inf`, math.Inf(1)},
		{"plus inf", `x = +inf`, math.Inf(1)},
		{"minus inf", `x = -inf`, math.Inf(-1)},
		{"nan", `x = nan`, math.NaN()},
		{"plus nan", `x = +nan`, math.NaN()},
		{"minus nan", `x = -nan`, math.NaN()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hcValue(t, tt.src, tt.want)
		})
	}
}

// TestHiddenBooleans checks the two booleans.
func TestHiddenBooleans(t *testing.T) {
	hcValue(t, `x = true`, true)
	hcValue(t, `x = false`, false)
}

// TestHiddenArrays checks the arrays: nesting, mixed values, a trailing comma,
// a comment and a newline between the elements.
func TestHiddenArrays(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want any
	}{
		{"empty", `x = []`, []any{}},
		{"flat", `x = [1, 2, 3]`, []any{int64(1), int64(2), int64(3)}},
		{"trailing comma", `x = [1, 2, 3,]`, []any{int64(1), int64(2), int64(3)}},
		{"spaces", `x = [ 1 , 2 ]`, []any{int64(1), int64(2)}},
		{"nested", `x = [[1, 2], [3]]`, []any{[]any{int64(1), int64(2)}, []any{int64(3)}}},
		{"mixed", `x = [1, "two", true, 4.5]`, []any{int64(1), "two", true, 4.5}},
		{"two kinds of string", `x = ["a", 'b']`, []any{"a", "b"}},
		{"array of arrays", `x = [[1], [2, 3]]`, []any{[]any{int64(1)}, []any{int64(2), int64(3)}}},
		{"inline tables", `x = [{a = 1}, {a = 2}]`, []any{
			map[string]any{"a": int64(1)},
			map[string]any{"a": int64(2)},
		}},
		{"newlines", "x = [\n1,\n2,\n]", []any{int64(1), int64(2)}},
		{"newline and comment", "x = [\n1, # one\n2, # two\n]", []any{int64(1), int64(2)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hcValue(t, tt.src, tt.want)
		})
	}
}

// TestHiddenInlineTables checks the inline tables: empty, nested, dotted and
// one line.
func TestHiddenInlineTables(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want any
	}{
		{"empty", `x = {}`, map[string]any{}},
		{"one key", `x = {a = 1}`, map[string]any{"a": int64(1)}},
		{"two keys", `x = {a = 1, b = 2}`, map[string]any{"a": int64(1), "b": int64(2)}},
		{"spaces", `x = { a = 1 , b = 'two' }`, map[string]any{"a": int64(1), "b": "two"}},
		{"nested", `x = {a = {b = 1}}`, map[string]any{"a": map[string]any{"b": int64(1)}}},
		{"dotted key", `x = {a.b = 1}`, map[string]any{"a": map[string]any{"b": int64(1)}}},
		{"dotted keys share a table", `x = {a.b = 1, a.c = 2}`, map[string]any{
			"a": map[string]any{"b": int64(1), "c": int64(2)},
		}},
		{"array value", `x = {a = [1, 2]}`, map[string]any{"a": []any{int64(1), int64(2)}}},
		{"quoted key", `x = {"a b" = 1}`, map[string]any{"a b": int64(1)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hcValue(t, tt.src, tt.want)
		})
	}
}

// TestHiddenKeys checks the bare, quoted and dotted keys.
func TestHiddenKeys(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want map[string]any
	}{
		{"bare", "a = 1", map[string]any{"a": int64(1)}},
		{"bare dash and underscore", "a-b_c = 1", map[string]any{"a-b_c": int64(1)}},
		{"bare digits", "123 = 1", map[string]any{"123": int64(1)}},
		{"quoted basic", `"a b" = 1`, map[string]any{"a b": int64(1)}},
		{"quoted literal", `'a.b' = 1`, map[string]any{"a.b": int64(1)}},
		{"quoted empty", `"" = 1`, map[string]any{"": int64(1)}},
		{"quoted escapes", `"a\u0041" = 1`, map[string]any{"aA": int64(1)}},
		{"dotted", "a.b = 1", map[string]any{"a": map[string]any{"b": int64(1)}}},
		{"dotted deep", "a.b.c = 1", map[string]any{
			"a": map[string]any{"b": map[string]any{"c": int64(1)}},
		}},
		{"dotted spaces", "a . b = 1", map[string]any{"a": map[string]any{"b": int64(1)}}},
		{"dotted shares a table", "a.b = 1\na.c = 2", map[string]any{
			"a": map[string]any{"b": int64(1), "c": int64(2)},
		}},
		{"dotted quoted part", `a."b c" = 1`, map[string]any{"a": map[string]any{"b c": int64(1)}}},
		{"dot inside a quoted part", `"a.b".c = 1`, map[string]any{
			"a.b": map[string]any{"c": int64(1)},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hcCheck(t, tt.src, tt.want)
		})
	}
}

// TestHiddenTables checks the table headers and the table a key belongs to.
func TestHiddenTables(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want map[string]any
	}{
		{"simple", "[a]\nx = 1", map[string]any{"a": map[string]any{"x": int64(1)}}},
		{"empty", "[a]", map[string]any{"a": map[string]any{}}},
		{"dotted", "[a.b]\nx = 1", map[string]any{
			"a": map[string]any{"b": map[string]any{"x": int64(1)}},
		}},
		{"two tables", "[a]\nx = 1\n[b]\ny = 2", map[string]any{
			"a": map[string]any{"x": int64(1)},
			"b": map[string]any{"y": int64(2)},
		}},
		{"sub table", "[a]\nx = 1\n[a.b]\ny = 2", map[string]any{
			"a": map[string]any{"x": int64(1), "b": map[string]any{"y": int64(2)}},
		}},
		{"parent after sub table", "[a.b]\nx = 1\n[a]\ny = 2", map[string]any{
			"a": map[string]any{"b": map[string]any{"x": int64(1)}, "y": int64(2)},
		}},
		{"siblings", "[a.b]\nx = 1\n[a.c]\ny = 2", map[string]any{
			"a": map[string]any{
				"b": map[string]any{"x": int64(1)},
				"c": map[string]any{"y": int64(2)},
			},
		}},
		{"deep", "[a.b.c]\nx = 1", map[string]any{
			"a": map[string]any{"b": map[string]any{"c": map[string]any{"x": int64(1)}}},
		}},
		{"comment after the header", "[a] # a table\nx = 1", map[string]any{
			"a": map[string]any{"x": int64(1)},
		}},
		{"comment and blank lines", "[a]\n\n# a comment\nx = 1\n", map[string]any{
			"a": map[string]any{"x": int64(1)},
		}},
		{"quoted header", "[\"a.b\"]\nx = 1", map[string]any{
			"a.b": map[string]any{"x": int64(1)},
		}},
		{"keys belong to the table", "root = 0\n[a]\nx = 1\n[b]\ny = 2\n[a.c]\nz = 3", map[string]any{
			"root": int64(0),
			"a":    map[string]any{"x": int64(1), "c": map[string]any{"z": int64(3)}},
			"b":    map[string]any{"y": int64(2)},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hcCheck(t, tt.src, tt.want)
		})
	}
}

// TestHiddenArraysOfTables checks the [[...]] headers: appending, a sub table
// and a path that names the last element.
func TestHiddenArraysOfTables(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want map[string]any
	}{
		{"one element", "[[a]]\nx = 1", map[string]any{
			"a": []any{map[string]any{"x": int64(1)}},
		}},
		{"two elements", "[[a]]\nx = 1\n[[a]]\nx = 2", map[string]any{
			"a": []any{
				map[string]any{"x": int64(1)},
				map[string]any{"x": int64(2)},
			},
		}},
		{"dotted name", "[[a.b]]\nx = 1", map[string]any{
			"a": map[string]any{"b": []any{map[string]any{"x": int64(1)}}},
		}},
		{"sub array", "[[a]]\n[[a.b]]\nx = 1", map[string]any{
			"a": []any{map[string]any{"b": []any{map[string]any{"x": int64(1)}}}},
		}},
		{"sub table", "[[a]]\n[a.b]\nx = 1", map[string]any{
			"a": []any{map[string]any{"b": map[string]any{"x": int64(1)}}},
		}},
		{"the path names the last element", "[[a]]\nx = 1\n[[a]]\n[[a.b]]\ny = 2", map[string]any{
			"a": []any{
				map[string]any{"x": int64(1)},
				map[string]any{"b": []any{map[string]any{"y": int64(2)}}},
			},
		}},
		{"fruit", "[[fruit]]\nname = 'apple'\n[[fruit]]\nname = 'banana'\n[fruit.physical]\ncolor = 'red'", map[string]any{
			"fruit": []any{
				map[string]any{"name": "apple"},
				map[string]any{
					"name":     "banana",
					"physical": map[string]any{"color": "red"},
				},
			},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hcCheck(t, tt.src, tt.want)
		})
	}
}

// TestHiddenDocument checks one document that holds every construct.
func TestHiddenDocument(t *testing.T) {
	src := `# A small configuration.
title = "example"
enabled = true
ratio = 0.5
ports = [8000, 8001, 8002]
base = 0x1F
limits = { min = 1, max = 10 }

[owner]
name = "Tom"
nick = 'tom'
tags = ["a", "b"]

[server]
host = "example.com"

words = """
one
two"""

[owner.contact]
email = "tom@example.com"

[[users]]
name = "ann"
roles = ["admin"]

[[users]]
name = "bob"
roles = ["dev", "ops"]

[users.perms]
write = true
`
	want := map[string]any{
		"title":   "example",
		"enabled": true,
		"ratio":   0.5,
		"ports":   []any{int64(8000), int64(8001), int64(8002)},
		"base":    int64(0x1F),
		"limits":  map[string]any{"min": int64(1), "max": int64(10)},
		"owner": map[string]any{
			"name":    "Tom",
			"nick":    "tom",
			"tags":    []any{"a", "b"},
			"contact": map[string]any{"email": "tom@example.com"},
		},
		"server": map[string]any{
			"host":  "example.com",
			"words": "one\ntwo",
		},
		"users": []any{
			map[string]any{"name": "ann", "roles": []any{"admin"}},
			map[string]any{
				"name":  "bob",
				"roles": []any{"dev", "ops"},
				"perms": map[string]any{"write": true},
			},
		},
	}
	hcCheck(t, src, want)
}

// TestHiddenCRLF checks that a CRLF document is read like a LF one.
func TestHiddenCRLF(t *testing.T) {
	hcCheck(t, "a = 1\r\nb = \"x\"\r\n[c]\r\nd = true\r\n", map[string]any{
		"a": int64(1),
		"b": "x",
		"c": map[string]any{"d": true},
	})
}

// TestHiddenErrors checks the errors that name a line: a key or a table that is
// defined twice and a table mixed with a dotted key.
func TestHiddenErrors(t *testing.T) {
	tests := []struct {
		name string
		src  string
		line int
	}{
		{"key defined twice", "a = 1\na = 2\n", 2},
		{"key defined twice after blank lines", "a = 1\n\n\na = 2\n", 4},
		{"key defined twice after a comment", "# a comment\na = 1\na = 2\n", 3},
		{"dotted key defined twice", "a.b = 1\na.b = 2\n", 2},
		{"dotted table then a key", "a.b = 1\na = 2\n", 2},
		{"dotted table then another leaf", "a.b = 1\na.c = 2\na = 3\n", 3},
		{"key then a dotted key", "a = 1\na.b = 2\n", 2},
		{"table defined twice", "[a]\n[a]\n", 2},
		{"table defined twice with keys", "[a]\nx = 1\n[a]\ny = 2\n", 3},
		{"table after a value", "a = 1\n[a]\n", 2},
		{"table after an inline table", "a = {x = 1}\n[a.b]\n", 2},
		{"table after an array", "a = [1]\n[a]\n", 2},
		{"inner table after a value", "a = 1\n[a.b]\n", 2},
		{"table mixed with a dotted key", "a.b = 1\n[a]\n", 2},
		{"inner table mixed with a dotted key", "a.b.c = 1\n[a.b]\n", 2},
		{"table below a dotted leaf", "a.b = 1\n[a.b.c]\n", 2},
		{"table below a key", "[a]\nb = 1\n[a.b]\n", 3},
		{"array of tables after a table", "[a]\n[[a]]\n", 2},
		{"table after an array of tables", "[[a]]\n[a]\n", 2},
		{"array of tables after a value", "a = 1\n[[a]]\n", 2},
		{"array of tables after an inline table", "a = {x = 1}\n[[a]]\n", 2},
		{"array of tables after an array", "a = []\n[[a]]\n", 2},
		{"array of tables after a dotted key", "a.b = 1\n[[a]]\n", 2},
		{"array of tables below a table", "[[a]]\n[a.b]\n[[a.b]]\n", 3},
		{"key defined twice in an inline table", "a = {x = 1, x = 2}\n", 1},
		{"dotted key twice in an inline table", "a = {x.y = 1, x.y = 2}\n", 1},
		{"dotted key through a value in an inline table", "a = {x = 1, x.y = 2}\n", 1},
		{"dotted key through an inline table", "a = {x = 1}\na.b = 2\n", 2},
		{"table below an inline table", "a = {x = 1}\n[a.b]\n", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hcError(t, tt.src, tt.line)
		})
	}
}

// TestHiddenSyntaxErrors checks that a malformed document is refused: the
// line of every one of them is the statement that holds the mistake.
func TestHiddenSyntaxErrors(t *testing.T) {
	tests := []struct {
		name string
		src  string
	}{
		{"no equals", "a\n"},
		{"no value", "a =\n"},
		{"empty key", "= 1\n"},
		{"junk after a value", "a = 1 b = 2\n"},
		{"junk after a string", "a = \"x\" \"y\"\n"},
		{"double dot", "a..b = 1\n"},
		{"leading dot", ".a = 1\n"},
		{"trailing dot", "a. = 1\n"},
		{"empty header", "[]\n"},
		{"empty array of tables", "[[]]\n"},
		{"unterminated array of tables", "[[a]\n"},
		{"unterminated header", "[a\n"},
		{"junk after a header", "[a] x = 1\n"},
		{"unterminated basic string", "a = \"x\n"},
		{"unterminated literal string", "a = 'x\n"},
		{"unterminated multi-line basic string", "a = \"\"\"x\n"},
		{"unterminated multi-line literal string", "a = '''x\n"},
		{"bad escape", `a = "x\q"` + "\n"},
		{"short unicode escape", `a = "\u12"` + "\n"},
		{"bad unicode escape", `a = "\uZZZZ"` + "\n"},
		{"surrogate code point", `a = "\uD800"` + "\n"},
		{"code point out of range", `a = "\U00110000"` + "\n"},
		{"unterminated array", "a = [1, 2\n"},
		{"missing comma in an array", "a = [1 2]\n"},
		{"comma first in an array", "a = [, 1]\n"},
		{"unterminated inline table", "a = {b = 1\n"},
		{"trailing comma in an inline table", "a = {b = 1,}\n"},
		{"newline in an inline table", "a = {b = 1,\n}\n"},
		{"boolean in the wrong case", "a = True\n"},
		{"inf in the wrong case", "a = Inf\n"},
		{"nan in the wrong case", "a = NaN\n"},
		{"float without digits", "a = 1.\n"},
		{"float without an integer part", "a = .5\n"},
		{"float with a leading zero", "a = 01.5\n"},
		{"empty exponent", "a = 1e\n"},
		{"exponent without digits", "a = 1e+\n"},
		{"hex float", "a = 0x1p3\n"},
		{"integer with a leading zero", "a = 01\n"},
		{"underscore after a prefix", "a = 0x_1\n"},
		{"trailing underscore", "a = 1_\n"},
		{"double underscore", "a = 1__0\n"},
		{"integer out of range", "a = 9223372036854775808\n"},
		{"integer out of range below", "a = -9223372036854775809\n"},
		{"bad hex digit", "a = 0xG\n"},
		{"bad octal digit", "a = 0o8\n"},
		{"bad binary digit", "a = 0b2\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hcError(t, tt.src, 0)
		})
	}
}
EOF

go test ./...

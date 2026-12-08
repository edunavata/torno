#!/usr/bin/env bash
# Hidden checks for the ini-config-merge scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > config_hidden_test.go <<'EOF'
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// hiddenWrite writes body to name in a fresh temp directory and returns the
// path it wrote, which is the path Load must report back in its errors.
func hiddenWrite(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

// hiddenWriteIn writes body to name under dir, creating the directories it
// needs, and returns the path.
func hiddenWriteIn(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", name, err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

// TestHiddenMergeOrder checks that the files are merged in order: a later value
// overrides an earlier one for the same section and key, and the keys and
// sections of the earlier files that the later files do not mention survive.
func TestHiddenMergeOrder(t *testing.T) {
	base := hiddenWrite(t, "base.ini", strings.Join([]string{
		"top = 1",
		"[server]",
		"addr = localhost",
		"port = 80",
		"[unknown]",
		"secret = kept",
		"",
	}, "\n"))
	override := hiddenWrite(t, "override.ini", strings.Join([]string{
		"[server]",
		"port = 8080",
		"tls = on",
		"[cache]",
		"size = 16",
		"",
	}, "\n"))
	extra := hiddenWrite(t, "extra.ini", "top = 2\n[server]\naddr = example.com\n")

	cfg, err := Load(base, override, extra)
	if err != nil {
		t.Fatalf("Load(base, override, extra) = %v", err)
	}
	wantNames := []string{"", "cache", "server", "unknown"}
	if got := cfg.Sections(); !slices.Equal(got, wantNames) {
		t.Fatalf("Sections() = %v, want %v", got, wantNames)
	}
	want := map[string]map[string]string{
		"":        {"top": "2"},
		"server":  {"addr": "example.com", "port": "8080", "tls": "on"},
		"unknown": {"secret": "kept"},
		"cache":   {"size": "16"},
	}
	for section, keys := range want {
		got := cfg.Section(section)
		if !maps.Equal(got, keys) {
			t.Fatalf("Section(%q) = %v, want %v", section, got, keys)
		}
	}
	if value, ok := cfg.Get("server", "port"); !ok || value != "8080" {
		t.Fatalf("Get(server, port) = %q, %v, want %q, true", value, ok, "8080")
	}

	// The order of the paths decides the winner.
	reversed, err := Load(extra, override, base)
	if err != nil {
		t.Fatalf("Load(extra, override, base) = %v", err)
	}
	if value, _ := reversed.Get("server", "port"); value != "80" {
		t.Fatalf("Get(server, port) on the reversed order = %q, want %q", value, "80")
	}
	if value, _ := reversed.Get("", "top"); value != "1" {
		t.Fatalf("Get(, top) on the reversed order = %q, want %q", value, "1")
	}
}

// TestHiddenMergeGlobalAndCase checks that the global section is merged like
// any other section, that keys are case-insensitive and keep the case of their
// first occurrence, and that section names stay case-sensitive.
func TestHiddenMergeGlobalAndCase(t *testing.T) {
	first := hiddenWrite(t, "first.ini", "debug = 1\nAddr = upper\n[server]\nhost = a\n")
	second := hiddenWrite(t, "second.ini", "addr = lower\n[Server]\nhost = b\n[h]\nhost = c\n")

	cfg, err := Load(first, second, hiddenWrite(t, "third.ini", "[h]\nhost = d\n"))
	if err != nil {
		t.Fatalf("Load = %v", err)
	}
	want := map[string]map[string]string{
		"":       {"debug": "1", "Addr": "lower"},
		"server": {"host": "a"},
		"Server": {"host": "b"},
		"h":      {"host": "d"},
	}
	wantNames := []string{"", "Server", "h", "server"}
	if got := cfg.Sections(); !slices.Equal(got, wantNames) {
		t.Fatalf("Sections() = %v, want %v", got, wantNames)
	}
	for section, keys := range want {
		if got := cfg.Section(section); !maps.Equal(got, keys) {
			t.Fatalf("Section(%q) = %v, want %v", section, got, keys)
		}
	}
}

// TestHiddenKeyCase checks the case rules of keys: two spellings of a key are
// one key, which keeps the case of its first occurrence and the value of its
// last one, Get matches a key whatever its case and section names stay
// case-sensitive.
func TestHiddenKeyCase(t *testing.T) {
	first := hiddenWrite(t, "first.ini", "Addr = upper\nPORT = 80\n")
	second := hiddenWrite(t, "second.ini", "addr = lower\nport = 8080\n")

	cfg, err := Load(first, second)
	if err != nil {
		t.Fatalf("Load = %v", err)
	}
	want := map[string]string{"Addr": "lower", "PORT": "8080"}
	if got := cfg.Section(""); !maps.Equal(got, want) {
		t.Fatalf("Section() = %v, want %v", got, want)
	}
	if got := cfg.Sections(); !slices.Equal(got, []string{""}) {
		t.Fatalf("Sections() = %v, want one global section", got)
	}
	for _, key := range []string{"Addr", "addr", "ADDR"} {
		if value, ok := cfg.Get("", key); !ok || value != "lower" {
			t.Fatalf("Get(, %q) = %q, %v, want %q, true", key, value, ok, "lower")
		}
	}
	if _, ok := cfg.Get("", "missing"); ok {
		t.Fatal("Get reported a key that is not there")
	}

	// The rule holds inside one file too.
	dup, err := Load(hiddenWrite(t, "dup.ini", "[s]\nPort = 1\nport = 2\n"))
	if err != nil {
		t.Fatalf("Load = %v", err)
	}
	if got := dup.Section("s"); !maps.Equal(got, map[string]string{"Port": "2"}) {
		t.Fatalf("Section(s) = %v, want Port=2", got)
	}
	if value, ok := dup.Get("s", "PORT"); !ok || value != "2" {
		t.Fatalf("Get(s, PORT) = %q, %v, want %q, true", value, ok, "2")
	}

	// Section names are still case-sensitive.
	two, err := Load(hiddenWrite(t, "two.ini", "[Server]\nk = 1\n[server]\nk = 2\n"))
	if err != nil {
		t.Fatalf("Load = %v", err)
	}
	wantNames := []string{"Server", "server"}
	if got := two.Sections(); !slices.Equal(got, wantNames) {
		t.Fatalf("Sections() = %v, want %v", got, wantNames)
	}
	if value, ok := two.Get("Server", "K"); !ok || value != "1" {
		t.Fatalf("Get(Server, K) = %q, %v, want %q, true", value, ok, "1")
	}
	if value, ok := two.Get("server", "k"); !ok || value != "2" {
		t.Fatalf("Get(server, k) = %q, %v, want %q, true", value, ok, "2")
	}
}

// TestHiddenSyntaxError checks that a malformed line is reported as a
// *SyntaxError carrying the path given to Load and the 1-based line number,
// counted over every line including comments and blank ones.
func TestHiddenSyntaxError(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		wantLine int
	}{
		{"key without =", "a = 1\n\n; comment\nb = 2\nc\n", 5},
		{"unclosed header", "a = 1\n[x\n", 2},
		{"empty key", "= value\n", 1},
		{"text after header", "[x] trailing\n", 1},
		{"unclosed and text", "[\n", 1},
		{"empty section name", "[]\n", 1},
		{"comment and blank lines count", "; c\n# c\n\nbroken\n", 4},
		{"unterminated double quote", "a = 1\nb = \"x\n", 2},
		{"unterminated single quote", "a = 'x\n", 1},
		{"text after the closing quote", "a = \"x\" y\n", 1},
		{"text after the closing single quote", "a = 1\nb = 'x' y\n", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := hiddenWrite(t, "bad.ini", tt.body)
			cfg, err := Load(path)
			if err == nil {
				t.Fatalf("Load(%q) = %v, nil, want a syntax error", tt.body, cfg)
			}
			var syntax *SyntaxError
			if !errors.As(err, &syntax) {
				t.Fatalf("Load(%q) = %v (%T), want a *SyntaxError", tt.body, err, err)
			}
			if syntax.File != path {
				t.Fatalf("SyntaxError.File = %q, want %q", syntax.File, path)
			}
			if syntax.Line != tt.wantLine {
				t.Fatalf("SyntaxError.Line = %d, want %d", syntax.Line, tt.wantLine)
			}
			if syntax.Msg == "" {
				t.Fatal("SyntaxError.Msg is empty")
			}
			want := fmt.Sprintf("%s:%d:", path, tt.wantLine)
			if !strings.HasPrefix(err.Error(), want) {
				t.Fatalf("Error() = %q, want the prefix %q", err.Error(), want)
			}
		})
	}
}

// TestHiddenErrorStopsAtFirstBadFile checks that the files are read in order and
// that the first error is the one returned.
func TestHiddenErrorStopsAtFirstBadFile(t *testing.T) {
	first := hiddenWrite(t, "first.ini", "ok = 1\nbad\n")
	second := hiddenWrite(t, "second.ini", "also bad\n")
	good := hiddenWrite(t, "good.ini", "ok = 1\n[section]\nk = v\n")

	var syntax *SyntaxError
	if _, err := Load(first, second); !errors.As(err, &syntax) {
		t.Fatalf("Load(first, second) = %v, want a *SyntaxError", err)
	} else if syntax.File != first {
		t.Fatalf("Load(first, second) reported %q, want the first file %q", syntax.File, first)
	}

	syntax = nil
	if _, err := Load(good, second); !errors.As(err, &syntax) {
		t.Fatalf("Load(good, second) = %v, want a *SyntaxError", err)
	} else if syntax.File != second {
		t.Fatalf("Load(good, second) reported %q, want the second file %q", syntax.File, second)
	}
}

// TestHiddenValueRules checks the value side of a line: an inline comment
// outside quotes, the trimming, an empty value and further "=" in the value.
func TestHiddenValueRules(t *testing.T) {
	path := hiddenWrite(t, "values.ini", `[s]
comment = 1 ; 2
hash = value # comment
tight = a;b #c
url = http://host/#frag
eq = a=b=c
   spaced   =   value with spaces   
empty =
`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load(%q) = %v", path, err)
	}
	want := map[string]string{
		"comment": "1",
		"hash":    "value",
		"tight":   "a;b",
		"url":     "http://host/#frag",
		"eq":      "a=b=c",
		"spaced":  "value with spaces",
		"empty":   "",
	}
	if got := cfg.Section("s"); !maps.Equal(got, want) {
		t.Fatalf("Section(s) = %v, want %v", got, want)
	}
}

// TestHiddenQuotedValues checks the quoted values: the quotes are not part of
// the value, a backslash escapes the quote and itself, and the comment rules do
// not apply inside the quotes.
func TestHiddenQuotedValues(t *testing.T) {
	path := hiddenWrite(t, "quoted.ini", `[s]
dquote = "a ; b # c"
squote = 'a ; b # c'
escaped = "say \"hi\" \\ done"
single = 'it\'s'
other = 'a\"b'
after = "quoted" ; comment
trail = "quoted"   
emptyquote = ""
`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load(%q) = %v", path, err)
	}
	want := map[string]string{
		"dquote":     "a ; b # c",
		"squote":     "a ; b # c",
		"escaped":    `say "hi" \ done`,
		"single":     "it's",
		"other":      `a\"b`,
		"after":      "quoted",
		"trail":      "quoted",
		"emptyquote": "",
	}
	if got := cfg.Section("s"); !maps.Equal(got, want) {
		t.Fatalf("Section(s) = %v, want %v", got, want)
	}
}

// TestHiddenDuplicateKeyAndRepeatedHeader checks that a repeated key or section
// header keeps the last value.
func TestHiddenDuplicateKeyAndRepeatedHeader(t *testing.T) {
	path := hiddenWrite(t, "dup.ini", "[s]\nk = 1\nk = 2\n[t]\n[s]\nk = 3\n")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load(%q) = %v", path, err)
	}
	wantNames := []string{"s", "t"}
	if got := cfg.Sections(); !slices.Equal(got, wantNames) {
		t.Fatalf("Sections() = %v, want %v", got, wantNames)
	}
	if value, ok := cfg.Get("s", "k"); !ok || value != "3" {
		t.Fatalf("Get(s, k) = %q, %v, want %q, true", value, ok, "3")
	}
	if got := cfg.Section("t"); len(got) != 0 {
		t.Fatalf("Section(t) = %v, want a section without keys", got)
	}
}

// TestHiddenCRLF checks that a trailing \r is ignored, both for a valid file and
// for the line number of a syntax error.
func TestHiddenCRLF(t *testing.T) {
	path := hiddenWrite(t, "dos.ini", "[s]\r\nk = v\r\nl = w\r\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load(%q) = %v", path, err)
	}
	if got := cfg.Section("s"); !maps.Equal(got, map[string]string{"k": "v", "l": "w"}) {
		t.Fatalf("Section(s) = %v, want k=v and l=w", got)
	}

	bad := hiddenWrite(t, "dos-bad.ini", "a = 1\r\n\r\nbroken\r\n")
	var syntax *SyntaxError
	if _, err := Load(bad); !errors.As(err, &syntax) {
		t.Fatalf("Load(%q) = %v, want a *SyntaxError", bad, err)
	} else if syntax.Line != 3 {
		t.Fatalf("SyntaxError.Line = %d, want 3", syntax.Line)
	}
}

// TestHiddenNoPathsAndMissingFile checks that loading no file gives an empty
// config and that an unreadable file is an error that wraps the cause and names
// the file.
func TestHiddenNoPathsAndMissingFile(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if got := cfg.Sections(); len(got) != 0 {
		t.Fatalf("Sections() = %v, want no sections", got)
	}
	if _, ok := cfg.Get("", "k"); ok {
		t.Fatal("an empty config reported a key")
	}

	missing := filepath.Join(t.TempDir(), "missing.ini")
	if _, err := Load(missing); err == nil {
		t.Fatalf("Load(%q) = nil, want an error", missing)
	} else {
		if !strings.Contains(err.Error(), "missing.ini") {
			t.Fatalf("Load(%q) = %v, want the file name in the error", missing, err)
		}
		var pathErr *fs.PathError
		if !errors.As(err, &pathErr) {
			t.Fatalf("Load(%q) = %v, want an error that wraps the cause", missing, err)
		}
	}
}

// TestHiddenInclude checks the include directive: it is resolved relative to
// the file that holds it, the including file overrides the included one, it is
// not a key, it is an ordinary key inside a section and a file may be included
// twice without a cycle.
func TestHiddenInclude(t *testing.T) {
	dir := t.TempDir()
	hiddenWriteIn(t, dir, "base.ini", "shared = base\n[server]\naddr = base\nport = 1\n")
	hiddenWriteIn(t, dir, "extra.ini", "extra = yes\n[server]\ntls = on\n")
	main := hiddenWriteIn(t, dir, "main.ini", "include = base.ini\ninclude = extra.ini\nshared = main\n[server]\nport = 2\n")

	cfg, err := Load(main)
	if err != nil {
		t.Fatalf("Load(%q) = %v", main, err)
	}
	if value, ok := cfg.Get("", "shared"); !ok || value != "main" {
		t.Fatalf("Get(, shared) = %q, %v, want %q, true", value, ok, "main")
	}
	if value, ok := cfg.Get("", "extra"); !ok || value != "yes" {
		t.Fatalf("Get(, extra) = %q, %v, want %q, true", value, ok, "yes")
	}
	if _, ok := cfg.Get("", "include"); ok {
		t.Fatal("the include directive is a key")
	}
	wantServer := map[string]string{"addr": "base", "port": "2", "tls": "on"}
	if got := cfg.Section("server"); !maps.Equal(got, wantServer) {
		t.Fatalf("Section(server) = %v, want %v", got, wantServer)
	}

	// The path is relative to the directory of the file that holds it.
	hiddenWriteIn(t, dir, "sub/child.ini", "child = 1\n")
	parent := hiddenWriteIn(t, dir, "parent.ini", "include = sub/child.ini\n")
	sub, err := Load(parent)
	if err != nil {
		t.Fatalf("Load(%q) = %v", parent, err)
	}
	if value, ok := sub.Get("", "child"); !ok || value != "1" {
		t.Fatalf("Get(, child) = %q, %v, want %q, true", value, ok, "1")
	}

	// The value of the directive follows the value rules.
	quoted := hiddenWriteIn(t, dir, "quoted.ini", "include = \"base.ini\" ; the base\n")
	qcfg, err := Load(quoted)
	if err != nil {
		t.Fatalf("Load(%q) = %v", quoted, err)
	}
	if value, ok := qcfg.Get("", "shared"); !ok || value != "base" {
		t.Fatalf("Get(, shared) = %q, %v, want %q, true", value, ok, "base")
	}

	// Inside a section, include is an ordinary key: no file is read.
	sect := hiddenWriteIn(t, dir, "sect.ini", "[s]\ninclude = does-not-exist.ini\n")
	scfg, err := Load(sect)
	if err != nil {
		t.Fatalf("Load(%q) = %v", sect, err)
	}
	if got := scfg.Section("s"); !maps.Equal(got, map[string]string{"include": "does-not-exist.ini"}) {
		t.Fatalf("Section(s) = %v, want include=does-not-exist.ini", got)
	}

	// A file included twice without a cycle is fine.
	hiddenWriteIn(t, dir, "leaf.ini", "leaf = 1\n")
	hiddenWriteIn(t, dir, "left.ini", "include = leaf.ini\nleft = 1\n")
	hiddenWriteIn(t, dir, "right.ini", "include = leaf.ini\nright = 1\n")
	diamond := hiddenWriteIn(t, dir, "diamond.ini", "include = left.ini\ninclude = right.ini\n")
	dcfg, err := Load(diamond)
	if err != nil {
		t.Fatalf("Load(%q) = %v", diamond, err)
	}
	if value, ok := dcfg.Get("", "leaf"); !ok || value != "1" {
		t.Fatalf("Get(, leaf) = %q, %v, want %q, true", value, ok, "1")
	}
}

// TestHiddenIncludeCycles checks that an include cycle is an error that names
// the files of the cycle, in order and closed with the repeated file.
func TestHiddenIncludeCycles(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		start string
		want  []string
	}{
		{
			"two files",
			map[string]string{"a.ini": "include = b.ini\n", "b.ini": "include = a.ini\n"},
			"a.ini",
			[]string{"a.ini", "b.ini", "a.ini"},
		},
		{
			"three files",
			map[string]string{
				"a.ini": "include = b.ini\n",
				"b.ini": "include = c.ini\n",
				"c.ini": "include = a.ini\n",
			},
			"a.ini",
			[]string{"a.ini", "b.ini", "c.ini", "a.ini"},
		},
		{
			"a file that includes itself",
			map[string]string{"self.ini": "include = self.ini\n"},
			"self.ini",
			[]string{"self.ini", "self.ini"},
		},
		{
			"the same file through another spelling",
			map[string]string{"dot.ini": "include = ./dot.ini\n"},
			"dot.ini",
			[]string{"dot.ini", "dot.ini"},
		},
		{
			"the cycle does not start at the file Load was given",
			map[string]string{
				"top.ini": "include = a.ini\n",
				"a.ini":   "include = b.ini\n",
				"b.ini":   "include = a.ini\n",
			},
			"top.ini",
			[]string{"a.ini", "b.ini", "a.ini"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, body := range tt.files {
				hiddenWriteIn(t, dir, name, body)
			}
			path := filepath.Join(dir, tt.start)
			_, err := Load(path)
			if err == nil {
				t.Fatalf("Load(%q) = nil, want an error", path)
			}
			var syntax *SyntaxError
			if errors.As(err, &syntax) {
				t.Fatalf("Load(%q) = %v, want an error that is not a *SyntaxError", path, err)
			}
			msg := err.Error()
			if !strings.Contains(msg, " -> ") {
				t.Fatalf("error %q does not join the files of the cycle with \" -> \"", msg)
			}
			at := -1
			for _, name := range tt.want {
				i := strings.Index(msg[at+1:], name)
				if i < 0 {
					t.Fatalf("error %q does not name %q in order", msg, name)
				}
				at += i + 1
			}
			if last := tt.want[len(tt.want)-1]; !strings.HasSuffix(strings.TrimSpace(msg), last) {
				t.Fatalf("error %q does not end with %q", msg, last)
			}
		})
	}
}

// TestHiddenIncludeErrors checks that an include of a file that cannot be read
// is reported like any other unreadable file and that a syntax error of an
// included file names the resolved path.
func TestHiddenIncludeErrors(t *testing.T) {
	dir := t.TempDir()

	missing := hiddenWriteIn(t, dir, "missing.ini", "include = nope.ini\n")
	_, err := Load(missing)
	if err == nil {
		t.Fatal("Load of a file that includes a missing one = nil, want an error")
	}
	want := filepath.Join(dir, "nope.ini")
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q does not name %q", err, want)
	}
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) {
		t.Fatalf("error %v does not wrap the cause", err)
	}

	hiddenWriteIn(t, dir, "bad.ini", "broken\n")
	bad := hiddenWriteIn(t, dir, "bad-include.ini", "include = bad.ini\n")
	_, err = Load(bad)
	var syntax *SyntaxError
	if !errors.As(err, &syntax) {
		t.Fatalf("Load(%q) = %v, want a *SyntaxError", bad, err)
	}
	if wantBad := filepath.Join(dir, "bad.ini"); syntax.File != wantBad {
		t.Fatalf("SyntaxError.File = %q, want %q", syntax.File, wantBad)
	}
	if syntax.Line != 1 {
		t.Fatalf("SyntaxError.Line = %d, want 1", syntax.Line)
	}
}
EOF

go test ./...
echo "ini-config-merge: ok"

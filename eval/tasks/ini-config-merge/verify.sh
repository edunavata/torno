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

// TestHiddenMergeGlobalAndCase checks that the global section is merged like any
// other section and that section names and keys are case-sensitive.
func TestHiddenMergeGlobalAndCase(t *testing.T) {
	first := hiddenWrite(t, "first.ini", "debug = 1\nAddr = upper\n[server]\nhost = a\n")
	second := hiddenWrite(t, "second.ini", "addr = lower\n[Server]\nhost = b\n[h]\nhost = c\n")

	cfg, err := Load(first, second, hiddenWrite(t, "third.ini", "[h]\nhost = d\n"))
	if err != nil {
		t.Fatalf("Load = %v", err)
	}
	want := map[string]map[string]string{
		"":       {"debug": "1", "Addr": "upper", "addr": "lower"},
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

// TestHiddenValueRules checks the value side of a line: it is trimmed, may be
// empty, may hold further "=" and keeps ";" and "#" that are not the first
// non-space character of a line.
func TestHiddenValueRules(t *testing.T) {
	path := hiddenWrite(t, "values.ini", strings.Join([]string{
		"[s]",
		"url = http://host/#frag",
		"list = 1 ; 2",
		"eq = a=b=c",
		"   spaced   =   value with spaces   ",
		"empty =",
		"",
	}, "\n"))

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load(%q) = %v", path, err)
	}
	want := map[string]string{
		"url":    "http://host/#frag",
		"list":   "1 ; 2",
		"eq":     "a=b=c",
		"spaced": "value with spaces",
		"empty":  "",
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
EOF

go test ./...
echo "ini-config-merge: ok"

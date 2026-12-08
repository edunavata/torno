package config

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// writeINI writes body to name in a fresh temp directory and returns the path.
func writeINI(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

// TestLoadSingleFile checks the syntax rules of one INI file: comments start at
// the beginning of a line, spaces around keys and values are trimmed, a value
// may be empty or hold "=", ";" and "#", and a section header may repeat.
func TestLoadSingleFile(t *testing.T) {
	path := writeINI(t, "app.ini", strings.Join([]string{
		"; a comment",
		"# another comment",
		"",
		"debug = true",
		"",
		"[server]",
		"addr = localhost:8080",
		"port=80",
		"tag = a=b",
		"",
		"[server]",
		"empty =",
		"[ spaced ]",
		"note = keep # and ; here",
		"[no keys]",
		"",
	}, "\n"))

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load(%q) = %v", path, err)
	}

	wantNames := []string{"", "no keys", "server", "spaced"}
	if got := cfg.Sections(); !slices.Equal(got, wantNames) {
		t.Fatalf("Sections() = %v, want %v", got, wantNames)
	}

	want := map[string]map[string]string{
		"":        {"debug": "true"},
		"server":  {"addr": "localhost:8080", "port": "80", "tag": "a=b", "empty": ""},
		"spaced":  {"note": "keep # and ; here"},
		"no keys": {},
	}
	for section, keys := range want {
		got := cfg.Section(section)
		if got == nil {
			t.Fatalf("Section(%q) = nil, want %v", section, keys)
		}
		if !maps.Equal(got, keys) {
			t.Fatalf("Section(%q) = %v, want %v", section, got, keys)
		}
	}

	if value, ok := cfg.Get("server", "tag"); !ok || value != "a=b" {
		t.Fatalf("Get(server, tag) = %q, %v, want %q, true", value, ok, "a=b")
	}
	if _, ok := cfg.Get("server", "missing"); ok {
		t.Fatal("Get(server, missing) reported a key that is not there")
	}
	if _, ok := cfg.Get("missing", "addr"); ok {
		t.Fatal("Get(missing, addr) reported a key of an unknown section")
	}
}

// TestLoadGlobalSectionOnlyWithKeys checks that the global section exists only
// when at least one key appears before the first header.
func TestLoadGlobalSectionOnlyWithKeys(t *testing.T) {
	cfg, err := Load(writeINI(t, "sections.ini", "[a]\nk = v\n"))
	if err != nil {
		t.Fatalf("Load = %v", err)
	}
	if got := cfg.Sections(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("Sections() = %v, want [a]", got)
	}
	if got := cfg.Section(""); got != nil {
		t.Fatalf("Section(%q) = %v, want nil", "", got)
	}
}

// TestConfigSectionReturnsCopy checks that the map Section returns is not the
// one the Config keeps.
func TestConfigSectionReturnsCopy(t *testing.T) {
	cfg, err := Load(writeINI(t, "copy.ini", "[a]\nk = v\n"))
	if err != nil {
		t.Fatalf("Load = %v", err)
	}
	keys := cfg.Section("a")
	keys["k"] = "changed"
	keys["new"] = "1"
	if value, _ := cfg.Get("a", "k"); value != "v" {
		t.Fatalf("changing the map of Section(a) changed the config: k = %q", value)
	}
	if _, ok := cfg.Get("a", "new"); ok {
		t.Fatal("changing the map of Section(a) added a key to the config")
	}
}

// TestLoadNoPaths checks that loading nothing gives an empty config.
func TestLoadNoPaths(t *testing.T) {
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
}

// TestLoadUnreadableFile checks that an unreadable file is reported with its
// name.
func TestLoadUnreadableFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.ini")
	if _, err := Load(missing); err == nil {
		t.Fatalf("Load(%q) = nil, want an error", missing)
	} else if !strings.Contains(err.Error(), "missing.ini") {
		t.Fatalf("Load(%q) = %v, want the file name in the error", missing, err)
	}
}

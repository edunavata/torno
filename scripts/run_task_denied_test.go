package scripts_test

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestRunTaskGateDenied checks the deny-rule check of the gate (T285): a diff
// that touches a file a Read, Edit or Write deny rule of the user config matches
// fails whatever the paths: globs allow, gitignored files included, and a config
// the gate cannot read fails closed.
func TestRunTaskGateDenied(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		config string // user config, "" for none
		spec   string
		touch  string
		want   string // the text after "gate denied: "
	}{
		{"no config", "", "paths: *\nDo it.\n", "gen/a.go", "PASS"},
		{"read rule, file ignored by git", "[permissions]\ndeny = [\"Read(.env)\"]\n", "paths: **\nDo it.\n", ".env", "FAIL (.env)"},
		{"edit rule under a trailing wildcard", "[permissions]\ndeny = [\"Edit(generated/**)\"]\n", "paths: *\nDo it.\n", "generated/new.go", "FAIL (generated/new.go)"},
		{"write rule by suffix at any depth", "[permissions]\ndeny = [\"Write(*.lock)\"]\n", "paths: *\nDo it.\n", "deep/er/x.lock", "FAIL (deep/er/x.lock)"},
		{"a paths: glob does not lift a deny rule", "[permissions]\ndeny = [\"Edit(generated/**)\"]\n", "paths: generated/new.go\nDo it.\n", "generated/new.go", "FAIL (generated/new.go)"},
		{"rule with no pattern", "[permissions]\ndeny = [\"Edit\"]\n", "paths: *\nDo it.\n", "a.txt", "FAIL (a.txt)"},
		{"name with a space and non-ASCII", "[permissions]\ndeny = [\"Edit(é dir/**)\"]\n", "paths: **\nDo it.\n", "é dir/a b.txt", "FAIL (é dir/a b.txt)"},
		{"a path that does not match", "[permissions]\ndeny = [\"Edit(generated/**)\"]\n", "paths: *\nDo it.\n", "src/a.go", "PASS"},
		{"an exact name does not cover below it", "[permissions]\ndeny = [\"Edit(docs)\"]\n", "paths: *\nDo it.\n", "docs/a.md", "PASS"},
		{"a rule of another tool is not a path rule", "[permissions]\ndeny = [\"Bash(rm *)\", \"Grep(.env)\"]\n", "paths: **\nDo it.\n", ".env", "PASS"},
		{"? and [ are literal", "[permissions]\ndeny = [\"Edit(a?c)\", \"Edit(b[xy])\"]\n", "paths: **\nDo it.\n", "abc", "PASS"},
		{"a config that does not parse fails closed", "[permissions\ndeny = ", "paths: **\nDo it.\n", "a.txt", "FAIL (cannot read the deny rules"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			writeFile(t, filepath.Join(f.root, ".gitignore"), ".env\n", 0o644)
			f.git(t, f.root, "add", "-A")
			f.git(t, f.root, "commit", "-q", "-m", "ignore")
			f.git(t, f.root, "push", "-q", "origin", "main")
			if tt.config != "" {
				writeFile(t, filepath.Join(f.home, ".config", "torno", "config.toml"), tt.config, 0o644)
			}
			writeFile(t, f.spec, tt.spec, 0o644)
			_, stderr, code := f.runTask(t, runRequest{task: 285, slug: "denied"}, "", "FAKE_TORNO_TOUCH="+tt.touch)
			if code != 0 {
				t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
			}
			want := "run-task: gate denied: " + tt.want
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr does not contain %q:\n%s", want, stderr)
			}
		})
	}
}

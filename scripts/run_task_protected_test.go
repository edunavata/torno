package scripts_test

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestRunTaskGateProtected checks the protected-path check of the gate: a diff
// that touches a path of internal/protect/paths.txt, at any depth, tracked,
// untracked or gitignored, fails whatever the paths: globs allow, unless one of them names
// that protected path explicitly (a wildcard above it does not).
func TestRunTaskGateProtected(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		spec  string
		base  string // tracked file the base already holds, "" for none
		touch string
		fail  bool
	}{
		{"new git hook under a catch-all", "paths: *\nDo it.\n", "", ".githooks/pre-push", true},
		{"new git hook with no paths: line", "Do it.\n", "", ".githooks/pre-push", true},
		{"tracked git hook modified", "paths: *\nDo it.\n", ".githooks/pre-push", ".githooks/pre-push", true},
		{"mcp config", "paths: **\nDo it.\n", "", ".mcp.json", true},
		{"workflow under a wildcard parent", "paths: .github/**\nDo it.\n", "", ".github/workflows/ci.yml", true},
		{"nested CLAUDE.md", "paths: sub/**\nDo it.\n", "", "sub/CLAUDE.md", true},
		{"nested vscode", "paths: **\nDo it.\n", "", "pkg/.vscode/tasks.json", true},
		{"root vscode, gitignored", "paths: **\nDo it.\n", "", ".vscode/tasks.json", true},
		{"nested torno config, gitignored", "paths: **\nDo it.\n", "", "sub/.torno/config.toml", true},
		{"gitignored vscode named explicitly", "paths: sub/.vscode/tasks.json\nDo it.\n", "", "sub/.vscode/tasks.json", false},
		{"gitignored vscode under a wildcard parent", "paths: sub/**\nDo it.\n", "", "sub/.vscode/tasks.json", true},
		{"gitignored file that is not protected", "paths: **\nDo it.\n", "", "torno-results/x.txt", false},
		{"hook named explicitly", "paths: .githooks/pre-push\nDo it.\n", "", ".githooks/pre-push", false},
		{"hook dir named explicitly", "paths: .githooks/*\nDo it.\n", "", ".githooks/pre-push", false},
		{"workflow named explicitly", "paths: .github/workflows/ci.yml\nDo it.\n", "", ".github/workflows/ci.yml", false},
		{"an explicit name does not cover another protected path", "paths: .githooks/pre-push, **\nDo it.\n", "", ".mcp.json", true},
		{".github outside workflows is not protected", "paths: *\nDo it.\n", "", ".github/CODEOWNERS", false},
		{"CLAUDE.md under a name with non-ASCII and a space", "paths: **\nDo it.\n", "", "é dir/CLAUDE.md", true},
		{"git hook under a name with a space", "paths: **\nDo it.\n", "", "my dir/.githooks/pre-push", true},
		{"a spaced name that is not protected", "paths: **\nDo it.\n", "", "é dir/notes.md", false},
		{"a name that only starts like a protected one", "paths: *\nDo it.\n", "", "docs/githooks.md", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			// The base ignores .vscode/ and .torno/ like the real repo: git status
			// never lists a file below them.
			writeFile(t, filepath.Join(f.root, ".gitignore"), ".vscode/\n.torno/\ntorno-results/\n", 0o644)
			f.git(t, f.root, "add", "-A")
			f.git(t, f.root, "commit", "-q", "-m", "ignore")
			f.git(t, f.root, "push", "-q", "origin", "main")
			if tt.base != "" {
				writeFile(t, filepath.Join(f.root, tt.base), "base\n", 0o755)
				f.git(t, f.root, "add", "-A")
				f.git(t, f.root, "commit", "-q", "-m", "add "+tt.base)
				f.git(t, f.root, "push", "-q", "origin", "main")
			}
			writeFile(t, f.spec, tt.spec, 0o644)
			_, stderr, code := f.runTask(t, runRequest{task: 275, slug: "protected"}, "", "FAKE_TORNO_TOUCH="+tt.touch)
			if code != 0 {
				t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
			}
			want := "run-task: gate protected: PASS"
			if tt.fail {
				want = "run-task: gate protected: FAIL (" + tt.touch + ")"
			}
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr does not contain %q:\n%s", want, stderr)
			}
		})
	}
}

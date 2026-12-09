package protect

import (
	"path"
	"slices"
	"testing"
)

func TestPaths(t *testing.T) {
	for _, want := range []string{".git", ".torno", ".claude", ".githooks", ".mcp.json", "AGENTS.md", "CLAUDE.md", ".envrc", ".github/workflows", ".vscode"} {
		if !slices.Contains(Paths, want) {
			t.Errorf("Paths does not hold %q: %v", want, Paths)
		}
	}
	seen := map[string]bool{}
	for _, p := range Paths {
		if p != path.Clean(p) || path.IsAbs(p) || p == "." || seen[p] {
			t.Errorf("entry %q is not a clean, relative, unique path", p)
		}
		seen[p] = true
	}
}

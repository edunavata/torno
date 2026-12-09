//go:build linux

package shell

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func cleanupMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// The host cleanup after a sandboxed call must never follow a symlink in the
// worktree: these call protectedBefore and removeCreated directly, with the
// change the command would have made applied in between.
func TestRemoveCreatedNeverFollowsSymlinks(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, root, outside string)
		mutate  func(t *testing.T, root, outside string)
		removed []string // sorted
		gone    []string // under root
		kept    []string // under outside
	}{
		{
			name: "existing .github replaced by a link to an outside .github",
			setup: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(root, ".github", "CODEOWNERS"), "* @me\n")
			},
			mutate: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(outside, ".github", "workflows", "x"), "keep\n")
				cleanupMust(t, os.Rename(filepath.Join(root, ".github"), filepath.Join(root, "moved")))
				cleanupMust(t, os.Symlink(filepath.Join(outside, ".github"), filepath.Join(root, ".github")))
			},
			removed: []string{".github"},
			gone:    []string{".github"},
			kept:    []string{".github/workflows/x"},
		},
		{
			name: "existing .github replaced by a link to a directory with content",
			setup: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(root, ".github", "workflows", "ci.yml"), "name: ci\n")
			},
			mutate: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(outside, "workflows", "ci.yml"), "keep\n")
				cleanupMust(t, os.RemoveAll(filepath.Join(root, ".github")))
				cleanupMust(t, os.Symlink(outside, filepath.Join(root, ".github")))
			},
			removed: []string{".github"},
			gone:    []string{".github"},
			kept:    []string{"workflows/ci.yml"},
		},
		{
			name: "existing .github replaced by a link to another directory inside the root",
			setup: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(root, ".github", "CODEOWNERS"), "* @me\n")
			},
			mutate: func(t *testing.T, root, outside string) {
				cleanupMust(t, os.Rename(filepath.Join(root, ".github"), filepath.Join(root, "moved")))
				cleanupMust(t, os.Symlink("moved", filepath.Join(root, ".github")))
				writeFile(t, filepath.Join(root, "moved", "workflows", "mine.yml"), "mine\n")
			},
			removed: []string{".github"},
			gone:    []string{".github"},
		},
		{
			name: "pre-existing symlinked .github is left alone and not entered",
			setup: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(outside, "workflows", "ci.yml"), "keep\n")
				cleanupMust(t, os.Symlink(outside, filepath.Join(root, ".github")))
			},
			mutate: func(t *testing.T, root, outside string) {},
			kept:   []string{"workflows/ci.yml"},
		},
		{
			name: "symlink made by the command where nothing was",
			mutate: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(outside, "workflows", "keep.yml"), "keep\n")
				cleanupMust(t, os.Symlink(outside, filepath.Join(root, ".github")))
			},
			removed: []string{".github"},
			gone:    []string{".github"},
			kept:    []string{"workflows/keep.yml"},
		},
		{
			name: "a symlink deeper in the path: only the link goes",
			setup: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(root, ".github", "CODEOWNERS"), "* @me\n")
			},
			mutate: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(outside, "x"), "keep\n")
				cleanupMust(t, os.Symlink(outside, filepath.Join(root, ".github", "workflows")))
			},
			removed: []string{".github/workflows"},
			gone:    []string{".github/workflows"},
			kept:    []string{"x"},
		},
		{
			name: "a created protected file and directories still go",
			mutate: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(root, "CLAUDE.md"), "x\n")
				writeFile(t, filepath.Join(root, ".githooks", "pre-push"), "x\n")
				writeFile(t, filepath.Join(root, ".github", "workflows", "x.yml"), "x\n")
			},
			removed: []string{".githooks", ".github", ".github/workflows", "CLAUDE.md"},
			gone:    []string{"CLAUDE.md", ".githooks", ".github"},
		},
		{
			name: "pre-existing content stays",
			setup: func(t *testing.T, root, outside string) {
				writeFile(t, filepath.Join(root, ".github", "workflows", "ci.yml"), "name: ci\n")
			},
			mutate: func(t *testing.T, root, outside string) {},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			if tt.setup != nil {
				tt.setup(t, root, outside)
			}
			before := protectedBefore(root)
			tt.mutate(t, root, outside)
			got := removeCreated(root, before)
			slices.Sort(got)
			if !slices.Equal(got, tt.removed) {
				t.Errorf("removed = %q, want %q", got, tt.removed)
			}
			for _, p := range tt.gone {
				if exists(filepath.Join(root, p)) {
					t.Errorf("%s is still under the root", p)
				}
			}
			for _, p := range tt.kept {
				if _, err := os.ReadFile(filepath.Join(outside, p)); err != nil {
					t.Errorf("outside %s was touched: %v", p, err)
				}
			}
		})
	}
}

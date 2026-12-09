//go:build linux

package shell

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// exists reports whether path is there, without following a final symlink.
func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestBwrapRemovesCreatedProtectedPaths(t *testing.T) {
	needBwrap(t)
	tests := []struct {
		name    string
		setup   func(t *testing.T, root string)
		command string
		removed []string // Result.Removed, sorted
		gone    []string // under root, must not exist afterwards
		kept    []string // under root, must exist afterwards
	}{
		{
			name:    "file",
			command: "echo x > CLAUDE.md",
			removed: []string{"CLAUDE.md"},
			gone:    []string{"CLAUDE.md"},
		},
		{
			name:    "every name of the list at the root",
			command: "touch .envrc AGENTS.md .mcp.json && mkdir .vscode .torno .claude && echo x > .vscode/tasks.json",
			removed: []string{".claude", ".envrc", ".mcp.json", ".torno", ".vscode", "AGENTS.md"},
			gone:    []string{".claude", ".envrc", ".mcp.json", ".torno", ".vscode", "AGENTS.md"},
		},
		{
			name:    "directory with content",
			command: "mkdir -p .githooks/sub && echo x > .githooks/pre-push && echo y > .githooks/sub/z",
			removed: []string{".githooks"},
			gone:    []string{".githooks"},
		},
		{
			name:    "symlink to a file outside the root",
			command: "ln -s /etc/hostname .envrc",
			removed: []string{".envrc"},
			gone:    []string{".envrc"},
		},
		{
			name:    "symlink to a directory in the root: the link goes, the target stays",
			command: "mkdir real && echo x > real/f && ln -s real .claude",
			removed: []string{".claude"},
			gone:    []string{".claude"},
			kept:    []string{"real/f"},
		},
		{
			name:    "dangling symlink",
			command: "ln -s nowhere .mcp.json",
			removed: []string{".mcp.json"},
			gone:    []string{".mcp.json"},
		},
		{
			name:    "nested workflows: the call created .github too",
			command: "mkdir -p .github/workflows && echo x > .github/workflows/x.yml",
			removed: []string{".github", ".github/workflows"},
			gone:    []string{".github"},
		},
		{
			name:    "nested workflows: the call created .github and left other content in it",
			command: "mkdir -p .github/workflows .github/ISSUE_TEMPLATE && echo x > .github/ISSUE_TEMPLATE/a.md",
			removed: []string{".github/workflows"},
			gone:    []string{".github/workflows"},
			kept:    []string{".github/ISSUE_TEMPLATE/a.md"},
		},
		{
			name: "nested workflows: .github existed before and stays",
			setup: func(t *testing.T, root string) {
				writeFile(t, filepath.Join(root, ".github", "CODEOWNERS"), "* @me\n")
			},
			command: "mkdir -p .github/workflows && echo x > .github/workflows/x.yml",
			removed: []string{".github/workflows"},
			gone:    []string{".github/workflows"},
			kept:    []string{".github/CODEOWNERS"},
		},
		{
			name: "pre-existing protected paths are untouched",
			setup: func(t *testing.T, root string) {
				writeFile(t, filepath.Join(root, "CLAUDE.md"), "mine\n")
				writeFile(t, filepath.Join(root, ".githooks", "pre-push"), "#!/bin/sh\n")
				writeFile(t, filepath.Join(root, ".github", "workflows", "ci.yml"), "name: ci\n")
			},
			command: "echo x > CLAUDE.md; echo x > .githooks/pre-push; echo x > .github/workflows/x.yml; echo x > .github/workflows/ci.yml; true",
			kept:    []string{"CLAUDE.md", ".githooks/pre-push", ".github/workflows/ci.yml"},
		},
		{
			name:    "an ordinary file is not touched; a nested protected name is removed (T285)",
			command: "echo x > notes.md && mkdir -p sub/.github/workflows sub/docs && echo x > sub/CLAUDE.md && echo y > sub/docs/a.md",
			removed: []string{"sub/.github/workflows", "sub/CLAUDE.md"},
			gone:    []string{"sub/CLAUDE.md", "sub/.github/workflows"},
			kept:    []string{"notes.md", "sub/docs/a.md"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			if tt.setup != nil {
				tt.setup(t, root)
			}
			before := map[string]string{}
			for _, p := range tt.kept {
				if b, err := os.ReadFile(filepath.Join(root, p)); err == nil {
					before[p] = string(b)
				}
			}
			res := bwrapRun(t, root, tt.command, false)
			got := slices.Clone(res.Removed)
			slices.Sort(got)
			if !slices.Equal(got, tt.removed) {
				t.Errorf("Removed = %q, want %q (output %q)", got, tt.removed, res.Output)
			}
			for _, p := range tt.gone {
				if exists(filepath.Join(root, p)) {
					t.Errorf("%s was left on the host", p)
				}
			}
			for _, p := range tt.kept {
				b, err := os.ReadFile(filepath.Join(root, p))
				if err != nil && !exists(filepath.Join(root, p)) {
					t.Errorf("%s was removed", p)
				}
				if want, ok := before[p]; ok && string(b) != want {
					t.Errorf("%s changed: %q, was %q", p, b, want)
				}
			}
		})
	}
}

// A symlink the command made at the parent of a protected path must not make
// the removal reach into the link's target: only the link goes.
func TestBwrapProtectedSymlinkedParent(t *testing.T) {
	needBwrap(t)
	root, other := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(other, "workflows", "keep.yml"), "name: keep\n")
	res := bwrapRun(t, root, "ln -s "+other+" .github", false)
	if want := []string{".github"}; !slices.Equal(res.Removed, want) {
		t.Errorf("Removed = %q, want %q", res.Removed, want)
	}
	if exists(filepath.Join(root, ".github")) {
		t.Error("the .github link is still there")
	}
	if !exists(filepath.Join(other, "workflows", "keep.yml")) {
		t.Error("the link's target was emptied")
	}
}

// However the command ends, the check runs: a timeout and a cancel both still
// remove what the command had created, and report it with the error.
func TestBwrapProtectedRemovedOnTimeoutAndCancel(t *testing.T) {
	needBwrap(t)
	const command = "echo x > CLAUDE.md; sleep 30"
	t.Run("timeout", func(t *testing.T) {
		root := t.TempDir()
		res, err := Bwrap{Root: root}.Run(context.Background(), Cmd{Command: command, Dir: root, Timeout: 2 * time.Second})
		if err != nil || !res.TimedOut {
			t.Fatalf("res %+v, err %v: want a timeout", res, err)
		}
		if !slices.Equal(res.Removed, []string{"CLAUDE.md"}) || exists(filepath.Join(root, "CLAUDE.md")) {
			t.Errorf("Removed = %q, CLAUDE.md present = %v", res.Removed, exists(filepath.Join(root, "CLAUDE.md")))
		}
	})
	t.Run("cancel", func(t *testing.T) {
		root := t.TempDir()
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(2*time.Second, cancel)
		res, err := Bwrap{Root: root}.Run(ctx, Cmd{Command: command, Dir: root})
		if err == nil {
			t.Fatal("Run returned no error after the cancel")
		}
		if !slices.Equal(res.Removed, []string{"CLAUDE.md"}) || exists(filepath.Join(root, "CLAUDE.md")) {
			t.Errorf("Removed = %q, CLAUDE.md present = %v", res.Removed, exists(filepath.Join(root, "CLAUDE.md")))
		}
	})
}

func TestRemovedNote(t *testing.T) {
	if got := RemovedNote(nil); got != "" {
		t.Errorf("RemovedNote(nil) = %q, want empty", got)
	}
	got := RemovedNote([]string{"CLAUDE.md", ".github/workflows"})
	for _, want := range []string{"protected or denied path", "CLAUDE.md, .github/workflows", ".githooks", "do not retry"} {
		if !strings.Contains(got, want) {
			t.Errorf("RemovedNote = %q, missing %q", got, want)
		}
	}
}

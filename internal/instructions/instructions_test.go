package instructions

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoad(t *testing.T) {
	tests := []struct {
		name  string
		setup func(root string) (cwd, global string)
		want  []string // substrings, in order
		not   []string
	}{
		{"none", func(r string) (string, string) { return r, "" }, nil, []string{"AGENTS"}},
		{"root to cwd, intermediate dir without file", func(r string) (string, string) {
			write(t, filepath.Join(r, ".git"), "gitdir: x") // .git as file: worktree
			write(t, filepath.Join(r, "AGENTS.md"), "ROOT")
			write(t, filepath.Join(r, "a", "b", "AGENTS.md"), "DEEP")
			return filepath.Join(r, "a", "b"), ""
		}, []string{"ROOT", "DEEP"}, nil},
		{"stops at repo root", func(r string) (string, string) {
			write(t, filepath.Join(r, "AGENTS.md"), "OUTSIDE")
			write(t, filepath.Join(r, "repo", ".git", "HEAD"), "")
			write(t, filepath.Join(r, "repo", "AGENTS.md"), "INSIDE")
			return filepath.Join(r, "repo"), ""
		}, []string{"INSIDE"}, []string{"OUTSIDE"}},
		{"no repo: only cwd", func(r string) (string, string) {
			write(t, filepath.Join(r, "AGENTS.md"), "PARENT")
			write(t, filepath.Join(r, "w", "AGENTS.md"), "CWD")
			return filepath.Join(r, "w"), ""
		}, []string{"CWD"}, []string{"PARENT"}},
		{"global first", func(r string) (string, string) {
			write(t, filepath.Join(r, "g", "AGENTS.md"), "GLOBAL")
			write(t, filepath.Join(r, "w", "AGENTS.md"), "CWD")
			return filepath.Join(r, "w"), filepath.Join(r, "g", "AGENTS.md")
		}, []string{"GLOBAL", "CWD"}, nil},
		{"truncated", func(r string) (string, string) {
			write(t, filepath.Join(r, "AGENTS.md"), strings.Repeat("é", MaxBytes))
			return r, ""
		}, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			cwd, global := tt.setup(root)
			got, err := Load(context.Background(), cwd, global)
			if err != nil {
				t.Fatal(err)
			}
			pos := 0
			for _, w := range tt.want {
				i := strings.Index(got[pos:], w)
				if i < 0 {
					t.Fatalf("missing or out of order %q in:\n%s", w, got)
				}
				pos += i
			}
			for _, n := range tt.not {
				if strings.Contains(got, n) {
					t.Errorf("unexpected %q in:\n%s", n, got)
				}
			}
			if len(got) > MaxBytes {
				t.Errorf("len %d > %d", len(got), MaxBytes)
			}
			if tt.name == "truncated" && !strings.HasSuffix(got, "é") {
				t.Errorf("cut not on rune boundary")
			}
		})
	}
}

func TestLoadCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Load(ctx, t.TempDir(), ""); err == nil {
		t.Fatal("want error")
	}
}

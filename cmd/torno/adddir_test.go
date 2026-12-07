package main

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/config"
	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/permission"
	"github.com/edunavata/torno/internal/shell"
	"github.com/edunavata/torno/internal/tool"
	"github.com/edunavata/torno/internal/tool/builtin"
	"github.com/edunavata/torno/internal/ui/headless"
)

// TestAddDirFlag checks the --add-dir flag itself: repeatable, ~ expanded, and
// the resolved directories kept in buildOpts for build to hand over.
func TestAddDirFlag(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	refs := filepath.Join(home, "refs")
	abs := t.TempDir()
	if err := os.MkdirAll(refs, 0o755); err != nil {
		t.Fatal(err)
	}

	fs := flag.NewFlagSet("torno", flag.ContinueOnError)
	var addDir stringList
	fs.Var(&addDir, "add-dir", "")
	if err := fs.Parse([]string{"--add-dir=~/refs", "--add-dir", abs}); err != nil {
		t.Fatal(err)
	}
	if len(addDir) != 2 {
		t.Fatalf("--add-dir values = %v, want two", addDir)
	}
	got, err := resolveAddDirs(addDir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{refs, abs}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("resolved --add-dir = %v, want %v", got, want)
	}
	opts := buildOpts{addDirs: got}
	if strings.Join(opts.addDirs, ",") != strings.Join(want, ",") {
		t.Errorf("buildOpts.addDirs = %v, want %v", opts.addDirs, want)
	}
}

// TestAddDirUsageErrors checks a bad --add-dir value: a usage error naming the
// value, exit 64, and no session directory created.
func TestAddDirUsageErrors(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	setHome(t, home)
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv("OPENROUTER_API_KEY", "")
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, value, reason string
	}{
		{"missing directory", filepath.Join(t.TempDir(), "nope"), "no such directory"},
		{"a file", file, "not a directory"},
		{"the filesystem root", "/", "the filesystem root is not allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			args := []string{"-p", "task", "--add-dir", tt.value}
			if got := run(args, &stdout, &stderr); got != headless.ExitUsage {
				t.Fatalf("run(%q) = %d, want 64; stderr: %s", args, got, stderr.String())
			}
			want := "torno: invalid --add-dir " + tt.value + ": " + tt.reason + "\nrun 'torno -h' for usage\n"
			if stderr.String() != want {
				t.Errorf("stderr = %q, want %q", stderr.String(), want)
			}
			if _, err := os.Stat(filepath.Join(state, "torno")); !os.IsNotExist(err) {
				t.Errorf("a session directory was created before the flag check: %v", err)
			}
		})
	}
}

func TestHelpListsAddDir(t *testing.T) {
	setHome(t, t.TempDir())
	var stdout, stderr strings.Builder
	if got := run([]string{"-h"}, &stdout, &stderr); got != headless.ExitOK {
		t.Fatalf("run(-h) = %d, want 0", got)
	}
	want := "--add-dir DIR           also let read, glob, grep and read-only bash commands read DIR (repeatable)"
	if !strings.Contains(stdout.String(), want) {
		t.Errorf("help does not contain %q:\n%s", want, stdout.String())
	}
}

// TestNewCheckerAddDir checks that newChecker hands the resolved directories to
// the permission Checker and that a bad one is an error.
func TestNewCheckerAddDir(t *testing.T) {
	cwd, add, other := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(add, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := tool.NewRegistry()
	if err := reg.Register(builtin.NewBash(cwd, shell.Local{})); err != nil {
		t.Fatal(err)
	}
	call := func(cmd string) llm.ToolCall {
		in, _ := json.Marshal(map[string]string{"command": cmd})
		return llm.ToolCall{ID: "1", Name: "bash", Input: in}
	}
	c, err := newChecker(reg, cwd, config.Permissions{}, permission.ModeAsk, false, nil, []string{add})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Check(call("cat " + filepath.Join(add, "f"))).Kind; got != permission.Allow {
		t.Errorf("cat inside --add-dir = %v, want Allow", got)
	}
	if got := c.Check(call("cat " + filepath.Join(other, "f"))).Kind; got != permission.Ask {
		t.Errorf("cat outside --add-dir = %v, want Ask", got)
	}
	if _, err := newChecker(reg, cwd, config.Permissions{}, permission.ModeAsk, false, nil,
		[]string{filepath.Join(add, "nope")}); err == nil {
		t.Error("a missing --add-dir directory was accepted")
	}
}

//go:build linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/config"
	"github.com/edunavata/torno/internal/ui/headless"
)

// TestPickShellRefusesHomeRoot checks that a sandboxed run does not start with
// a working directory that is $HOME or contains it, and that sandbox = "off"
// is the user's own choice and is left alone.
func TestPickShellRefusesHomeRoot(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	project := filepath.Join(home, "proj")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	setHome(t, home)
	good := func(context.Context) error { return nil }

	tests := []struct {
		name    string
		sandbox string
		cwd     string
		refuse  bool
	}{
		{"home", "on", home, true},
		{"parent of home", "on", base, true},
		{"file system root", "on", "/", true},
		{"project", "on", project, false},
		{"home with the sandbox off", "off", home, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := pickShell(context.Background(), &config.Config{Sandbox: tt.sandbox}, tt.cwd, nil, good)
			if tt.refuse != (err != nil) {
				t.Fatalf("pickShell(cwd %q) error = %v, want refusal %v", tt.cwd, err, tt.refuse)
			}
			if err != nil && !strings.Contains(err.Error(), "home directory") {
				t.Errorf("error %q does not name the home directory", err)
			}
		})
	}
}

// TestSandboxRefusesHomeRoot checks `torno sandbox` from $HOME: exit 1 and the
// command never runs.
func TestSandboxRefusesHomeRoot(t *testing.T) {
	needBwrap(t)
	home := t.TempDir()
	setHome(t, home)
	t.Chdir(home)
	code, _, stderr := sandboxRun(t, "touch", "ran")
	if code != headless.ExitError || !strings.Contains(stderr, "home directory") {
		t.Fatalf("exit %d, stderr %q, want exit 1 and the refusal", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(home, "ran")); err == nil {
		t.Error("the command ran in the home directory")
	}
}

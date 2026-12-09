//go:build linux

package shell

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRootAboveHome checks that a sandbox root that is $HOME, or that contains
// it, is refused: with the root as home the mask is skipped and the whole home
// is writable, and with an ancestor the bind makes it writable all the same.
func TestRootAboveHome(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	project := filepath.Join(home, "proj")
	other := filepath.Join(base, "other")
	link := filepath.Join(base, "link")
	for _, d := range []string{project, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)

	tests := []struct {
		name   string
		root   string
		refuse bool
	}{
		{"home", home, true},
		{"home through a symlink", link, true},
		{"parent of home", base, true},
		{"file system root", "/", true},
		{"project inside home", project, false},
		{"directory beside home", other, false},
		{"directory that does not exist", filepath.Join(base, "missing"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckRoot(tt.root)
			if got := err != nil; got != tt.refuse {
				t.Fatalf("CheckRoot(%q) = %v, want refusal %v", tt.root, err, tt.refuse)
			}
			if !tt.refuse {
				return
			}
			if !strings.Contains(err.Error(), "home directory") {
				t.Errorf("error %q does not name the home directory", err)
			}
			// No caller can bypass the check: Run refuses the root by itself.
			_, err = Bwrap{Root: tt.root}.Run(context.Background(), Cmd{Command: "true"})
			if err == nil || !strings.Contains(err.Error(), "home directory") {
				t.Errorf("Run with root %q: %v, want the refusal", tt.root, err)
			}
		})
	}
}

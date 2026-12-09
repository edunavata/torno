//go:build linux

package shell

import (
	"context"
	"os"
	"path/filepath"
	"slices"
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

// TestInSandbox checks the detection of a process that is already in a torno
// sandbox: a user namespace that is not the initial one and a read-only root,
// both at once.
func TestInSandbox(t *testing.T) {
	const host = "         0          0 4294967295\n"
	const inside = "      1000       1000          1\n"
	tests := []struct {
		name   string
		uidMap string
		roRoot bool
		want   bool
	}{
		{"user namespace and read-only root", inside, true, true},
		{"nested: outer user is mapped to 0", "      1000          0          1\n", true, true},
		{"host", host, false, false},
		{"read-only root on the host", host, true, false},
		{"user namespace with a writable root", inside, false, false},
		{"unreadable map", "", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := inSandbox(tt.uidMap, tt.roRoot); got != tt.want {
				t.Errorf("inSandbox(%q, %v) = %v, want %v", tt.uidMap, tt.roRoot, got, tt.want)
			}
		})
	}
}

// TestBwrapIsInSandbox checks that what a Bwrap command sees passes the
// detection.
func TestBwrapIsInSandbox(t *testing.T) {
	needBwrap(t)
	res := bwrapRun(t, t.TempDir(), `cat /proc/self/uid_map; awk '$5=="/"{print "root " $6; exit}' /proc/self/mountinfo`, false)
	uidMap, root, _ := strings.Cut(res.Output, "root ")
	ro := slices.Contains(strings.Split(strings.TrimSpace(root), ","), "ro")
	if !inSandbox(uidMap, ro) {
		t.Errorf("uid_map %q and root options %q inside the sandbox are not detected", uidMap, root)
	}
}

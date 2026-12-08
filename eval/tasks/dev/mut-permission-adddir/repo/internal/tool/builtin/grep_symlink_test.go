package builtin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGrepSkipsSymlinksOutsideRoot checks the pure-Go walk: outside the tool's
// root an --add-dir can extend permission, so a link there could read a file
// the permission check never saw. Inside the root nothing changes.
func TestGrepSkipsSymlinksOutsideRoot(t *testing.T) {
	root, add, outside := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "real.txt"), []byte("needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rootLink := filepath.Join(root, "link.txt")
	addLink := filepath.Join(add, "link.txt")
	if err := os.Symlink(filepath.Join(root, "real.txt"), rootLink); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), addLink); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	g := &Grep{root: root, useRg: false}

	if got := run(t, g, `{"pattern":"needle","path":"`+add+`"}`).Content; got != "no matches" {
		t.Errorf("grep outside the root read a symlink: %q", got)
	}
	got := run(t, g, `{"pattern":"needle","path":"`+root+`"}`).Content
	if !strings.Contains(got, rootLink) {
		t.Errorf("grep inside the root did not read the link %q: %q", rootLink, got)
	}
}

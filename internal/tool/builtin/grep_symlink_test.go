package builtin

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestGrepSkipsSymlinks checks that neither the pure-Go walk nor rg follows a
// link found while walking, inside the root or out of it: a link to a file or
// a directory outside the root (think ~/.aws/credentials) must not leak, and
// both paths must agree.
func TestGrepSkipsSymlinks(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	for p, c := range map[string]string{
		filepath.Join(root, "real.txt"):         "needle\n",
		filepath.Join(outside, "secret.txt"):    "needle\n",
		filepath.Join(outside, "dir", "s2.txt"): "needle\n",
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		"creds":    filepath.Join(outside, "secret.txt"),
		"dirlink":  filepath.Join(outside, "dir"),
		"inroot":   filepath.Join(root, "real.txt"),
		"relcreds": filepath.Join("..", filepath.Base(outside), "secret.txt"),
	} {
		if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
			t.Skip("symlinks unavailable:", err)
		}
	}
	_, rgErr := exec.LookPath("rg")
	for _, useRg := range []bool{false, true} {
		name := map[bool]string{false: "go", true: "rg"}[useRg]
		t.Run(name, func(t *testing.T) {
			if useRg && rgErr != nil {
				t.Skip("rg not in PATH")
			}
			want := filepath.Join(root, "real.txt") + ":1:needle"
			if got := run(t, &Grep{root: root, useRg: useRg}, `{"pattern":"needle"}`).Content; got != want {
				t.Errorf("got %q, want only %q", got, want)
			}
		})
	}
}

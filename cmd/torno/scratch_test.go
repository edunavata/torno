package main

import (
	"os"
	"testing"

	"github.com/edunavata/torno/internal/shell"
)

// Only the bwrap shell gets a scratch directory; any other shell, and so the
// file tools, keep /tmp outside the working directory as it was.
func TestWithScratch(t *testing.T) {
	cwd := t.TempDir()
	sh, d, err := withScratch(shell.Bwrap{Root: cwd, ReadOnlyRoot: true}, cwd, nil)
	if err != nil || d == nil {
		t.Fatalf("withScratch(bwrap) = %v, %v, %v; want a directory", sh, d, err)
	}
	b, ok := sh.(shell.Bwrap)
	if !ok || b.Scratch != d.Host() || !b.ReadOnlyRoot || b.Root != cwd {
		t.Errorf("shell = %#v; want the same bwrap shell bound to %s", sh, d.Host())
	}
	if fi, err := os.Stat(d.Host()); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("scratch dir = %v, %v; want mode 0700", fi, err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(d.Host()); !os.IsNotExist(err) {
		t.Errorf("scratch dir survives Close: %v", err)
	}

	local := shell.Local{}
	sh, d, err = withScratch(local, cwd, nil)
	if err != nil || d != nil {
		t.Fatalf("withScratch(local) = %v, %v, %v; want no directory", sh, d, err)
	}
	if _, ok := sh.(shell.Local); !ok {
		t.Errorf("shell = %#v, want it unchanged", sh)
	}
}

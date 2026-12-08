package shell

import (
	"context"
	"os/exec"
	"testing"
)

func TestGoDirs(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not in PATH")
	}
	dir := t.TempDir()
	t.Setenv("GOMODCACHE", dir)
	dirs := GoDirs(context.Background())
	found := false
	for _, d := range dirs {
		found = found || d == dir
	}
	if !found {
		t.Fatalf("GOMODCACHE %q not in %v", dir, dirs)
	}
}

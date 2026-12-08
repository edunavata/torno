package shell

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// GoDirs returns the Go toolchain directories the sandbox must keep readable:
// GOROOT and GOMODCACHE. Any failure (no go, bad output) returns nil.
func GoDirs(ctx context.Context) []string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "go", "env", "GOROOT", "GOMODCACHE").Output()
	if err != nil {
		return nil
	}
	var dirs []string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			dirs = append(dirs, line)
		}
	}
	return dirs
}

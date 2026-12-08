// Applying one mutation to a file and deciding what it did to the tests.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// goTimeout bounds one go build or go test of a mutant. A mutant that hangs
// stops the run instead of waiting forever.
const goTimeout = 5 * time.Minute

// verdict is what one mutant did to the module.
type verdict int

const (
	// killedMutant builds and fails at least one existing test.
	killedMutant verdict = iota
	// equivalentMutant builds and the test suite does not notice it.
	equivalentMutant
	// brokenMutant does not build, tests included.
	brokenMutant
)

// apply returns src with the mutations edits applied. The edits may not
// overlap; they are applied from the last to the first so the earlier offsets
// stay valid.
func apply(src string, m mutation) (string, error) {
	edits := slices.Clone(m.edits)
	slices.SortFunc(edits, func(a, b edit) int { return b.start - a.start })
	out := src
	for _, e := range edits {
		if e.start < 0 || e.end < e.start || e.end > len(src) {
			return "", fmt.Errorf("edit [%d,%d) outside %d bytes", e.start, e.end, len(src))
		}
		out = out[:e.start] + e.text + out[e.end:]
	}
	return out, nil
}

// tryMutant copies the module into a temp dir, applies one mutation and runs
// go build ./... and go test ./<pkg> in the copy. It returns the verdict and,
// for a killed mutant, the failing lines of the test output.
func tryMutant(ctx context.Context, root, pkgRel string, s site, skip string) (verdict, []string, error) {
	tmp, err := os.MkdirTemp("", "torno-mutate-")
	if err != nil {
		return brokenMutant, nil, err
	}
	defer os.RemoveAll(tmp)
	dst := filepath.Join(tmp, "mod")
	if err := copyModule(root, dst, []string{skip}); err != nil {
		return brokenMutant, nil, err
	}

	file := filepath.Join(dst, filepath.FromSlash(s.File))
	data, err := os.ReadFile(file)
	if err != nil {
		return brokenMutant, nil, err
	}
	mutated, err := apply(string(data), s.Mut)
	if err != nil {
		return brokenMutant, nil, fmt.Errorf("%s: %w", s.File, err)
	}
	if err := os.WriteFile(file, []byte(mutated), 0o644); err != nil {
		return brokenMutant, nil, err
	}

	if _, ok, err := runGo(ctx, dst, "build", "./..."); err != nil {
		return brokenMutant, nil, err
	} else if !ok {
		return brokenMutant, nil, nil
	}
	output, ok, err := runGo(ctx, dst, "test", packageRef(pkgRel))
	if err != nil {
		return brokenMutant, nil, err
	}
	if ok {
		return equivalentMutant, nil, nil
	}
	if isBuildFailure(output) {
		return brokenMutant, nil, nil
	}
	return killedMutant, failureLines(output), nil
}

// runGo runs one go command in dir and returns its combined output. A non-zero
// exit is reported through ok, a go that never ran as an error.
func runGo(ctx context.Context, dir string, args ...string) (string, bool, error) {
	cctx, cancel := context.WithTimeout(ctx, goTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "go", args...)
	cmd.Dir = dir
	cmd.Env = goEnv()
	out, err := cmd.CombinedOutput()
	if err == nil {
		return string(out), true, nil
	}
	if cctx.Err() != nil {
		return string(out), false, fmt.Errorf("go %s: %w", strings.Join(args, " "), cctx.Err())
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return string(out), false, nil
	}
	return string(out), false, fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
}

// goEnv is the environment of those commands: the current one without the Go
// settings this tool owns, plus GOFLAGS=-mod=readonly. A mutant builds from the
// module cache with the go.mod and go.sum the module carries, and cannot
// download or rewrite a dependency.
func goEnv() []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GOFLAGS=") || strings.HasPrefix(kv, "GOWORK=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "GOFLAGS=-mod=readonly")
}

// isBuildFailure reports whether go test failed before running a test, because
// the mutant broke the package or a test file does not compile with it. go test
// marks that with "# pkg" lines and a "[build failed]" summary.
func isBuildFailure(output string) bool {
	if strings.Contains(output, "[build failed]") || strings.Contains(output, "[setup failed]") {
		return true
	}
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "# ") {
			return true
		}
	}
	return false
}

// maxFailureLines caps what the bug report of a scenario quotes from go test.
const maxFailureLines = 8

// failureLines picks the failing test names and the failure messages of a go
// test output, in the order they appear, and nothing else.
func failureLines(output string) []string {
	var lines []string
	for _, line := range strings.Split(output, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "--- FAIL: "):
			lines = append(lines, t)
		case strings.Contains(t, "_test.go:"):
			lines = append(lines, t)
		}
		if len(lines) >= maxFailureLines {
			return lines
		}
	}
	if len(lines) > 0 {
		return lines
	}
	// A panic or a fatal error may print no FAIL line at all: quote the first
	// lines of the output instead.
	for _, line := range strings.Split(output, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "FAIL") || strings.HasPrefix(t, "ok ") {
			continue
		}
		lines = append(lines, t)
		if len(lines) >= 5 {
			break
		}
	}
	return lines
}

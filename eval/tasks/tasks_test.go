package tasks

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

// verifyTimeout bounds one verify.sh run. A scenario has no dependencies, so a
// run only builds and tests a handful of files.
const verifyTimeout = 3 * time.Minute

// TestScenariosWellFormed checks the layout of every scenario: a repo/ with its
// own module, a non-empty prompt.md, a verify.sh and a solved/ copy.
func TestScenariosWellFormed(t *testing.T) {
	dirs := scenarioDirs(t)
	want := slices.Clone(Names)
	sort.Strings(want)
	if !slices.Equal(dirs, want) {
		t.Fatalf("scenario directories = %v, want %v", dirs, want)
	}
	for _, name := range Names {
		t.Run(name, func(t *testing.T) {
			for _, file := range []string{
				"prompt.md",
				"verify.sh",
				filepath.Join("repo", "go.mod"),
				filepath.Join("solved", "go.mod"),
			} {
				p := filepath.Join(name, file)
				info, err := os.Stat(p)
				if err != nil {
					t.Fatalf("%s: %v", p, err)
				}
				if info.IsDir() {
					t.Fatalf("%s is a directory", p)
				}
				if info.Size() == 0 {
					t.Fatalf("%s is empty", p)
				}
			}
			prompt, err := os.ReadFile(filepath.Join(name, "prompt.md"))
			if err != nil {
				t.Fatalf("prompt.md: %v", err)
			}
			if len(strings.TrimSpace(string(prompt))) == 0 {
				t.Fatal("prompt.md has no prompt in it")
			}
		})
	}
}

// TestScenariosSolvedPass checks that the reference solution of every scenario
// passes its own hidden check.
func TestScenariosSolvedPass(t *testing.T) {
	runScenarios(t, "solved", true)
}

// TestScenariosUnsolvedFail checks that the starting code of every scenario
// fails its own hidden check, so the check is actually testing the task.
func TestScenariosUnsolvedFail(t *testing.T) {
	runScenarios(t, "repo", false)
}

// runScenarios copies the variant directory of every scenario to a temp
// directory and runs the scenario's verify.sh there.
func runScenarios(t *testing.T, variant string, wantPass bool) {
	t.Helper()
	bash := bashPath(t)
	for _, name := range Names {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			script, err := filepath.Abs(filepath.Join(name, "verify.sh"))
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if err := copyTree(filepath.Join(name, variant), dir); err != nil {
				t.Fatalf("copy %s: %v", variant, err)
			}
			err = runVerify(t, bash, script, dir)
			switch {
			case wantPass && err != nil:
				t.Fatalf("verify.sh failed on the %s copy of %s: %v", variant, name, err)
			case !wantPass && err == nil:
				t.Fatalf("verify.sh passed on the %s copy of %s, want a failure", variant, name)
			}
		})
	}
}

// bashPath returns the bash used to run verify.sh, or skips the test.
func bashPath(t *testing.T) string {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found in PATH")
	}
	return bash
}

// runVerify runs script with dir as the working directory, like the evaluation
// harness does.
func runVerify(t *testing.T, bash, script, dir string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), verifyTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bash, script)
	cmd.Dir = dir
	cmd.Env = verifyEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w\n%s", err, out)
	}
	return nil
}

// verifyEnv is the environment for verify.sh: the current one with the Go
// module settings the harness controls, so nothing is downloaded.
func verifyEnv() []string {
	env := make([]string, 0, len(os.Environ())+2)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GOFLAGS=") || strings.HasPrefix(kv, "GOPROXY=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "GOFLAGS=-mod=mod", "GOPROXY=off")
}

// scenarioDirs returns the sorted directories under the package directory.
func scenarioDirs(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	dirs := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	sort.Strings(dirs)
	return dirs
}

// copyTree copies the files and directories of src into dst.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

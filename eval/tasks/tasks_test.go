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

// TestScenariosWellFormed checks the layout of every scenario: a non-empty
// prompt.md and verify.sh and two copies of the code, repo/ with the starting
// files and solved/ with the reference solution. The Go scenarios are modules
// and ship a go.mod in both copies; stdin-prompt is a bash scenario and ships
// none. A scenario whose verify.sh reads the final message of the run must ship
// that message as solved/SOLVED_FINAL.txt.
func TestScenariosWellFormed(t *testing.T) {
	dirs := scenarioDirs(t, devDir)
	want := slices.Clone(Names)
	sort.Strings(want)
	if !slices.Equal(dirs, want) {
		t.Fatalf("scenario directories = %v, want %v", dirs, want)
	}
	for _, name := range Names {
		t.Run(name, func(t *testing.T) {
			checkFile(t, filepath.Join(devDir, name, "prompt.md"))
			checkFile(t, filepath.Join(devDir, name, "verify.sh"))
			prompt, err := os.ReadFile(filepath.Join(devDir, name, "prompt.md"))
			if err != nil {
				t.Fatalf("prompt.md: %v", err)
			}
			if len(strings.TrimSpace(string(prompt))) == 0 {
				t.Fatal("prompt.md has no prompt in it")
			}

			// repo/ holds the starting files and solved/ the reference
			// solution. Both are required: solved/ is what proves the
			// scenario is solvable. The Go scenarios are modules, so both
			// copies ship a go.mod; stdin-prompt is bash and ships none.
			goModule := false
			if _, err := os.Stat(filepath.Join(devDir, name, "repo", "go.mod")); err == nil {
				goModule = true
			}
			for _, variant := range []string{"repo", "solved"} {
				dir := filepath.Join(devDir, name, variant)
				checkDir(t, dir)
				if goModule {
					checkFile(t, filepath.Join(dir, "go.mod"))
				}
			}
			// The ambiguous scenarios moved from the heldout root to dev/
			// before the repository went public (T253); their layout check
			// moved with them.
			if verifyReadsFinal(t, filepath.Join(devDir, name, "verify.sh")) {
				checkFile(t, filepath.Join(devDir, name, "solved", solvedFinal))
			}
		})
	}
}

// devDir is the scenario root under the package directory.
const devDir = "dev"

// TestSmokeNamesExist checks that every name of the smoke tier is a scenario of
// Names, so the tier can never list a scenario that does not exist (R5).
func TestSmokeNamesExist(t *testing.T) {
	known := make(map[string]bool, len(Names))
	for _, name := range Names {
		known[name] = true
	}
	for _, name := range Smoke {
		if !known[name] {
			t.Errorf("Smoke holds %q, which is not in Names", name)
		}
	}
}

// TestSubsetsNamesExist checks that every name of every target subset is a
// scenario of Names, so a subset can never list a scenario that does not exist
// (T250).
func TestSubsetsNamesExist(t *testing.T) {
	known := make(map[string]bool, len(Names))
	for _, name := range Names {
		known[name] = true
	}
	for subset, names := range Subsets {
		if len(names) == 0 {
			t.Errorf("Subsets[%q] is empty", subset)
		}
		for _, name := range names {
			if !known[name] {
				t.Errorf("Subsets[%q] holds %q, which is not in Names", subset, name)
			}
		}
	}
}

// checkDir fails when p is missing or holds no files.
func checkDir(t *testing.T, p string) {
	t.Helper()
	entries, err := os.ReadDir(p)
	if err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	if len(entries) == 0 {
		t.Fatalf("%s holds no files", p)
	}
}

// checkFile fails when p is missing, a directory or empty.
func checkFile(t *testing.T, p string) {
	t.Helper()
	info, err := os.Stat(p)
	if err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	if info.IsDir() || info.Size() == 0 {
		t.Fatalf("%s is not a file", p)
	}
}

// solvedFinal is the file of solved/ that holds the final assistant message of
// the reference run, for the scenarios whose verify.sh reads TORNO_FINAL.
const solvedFinal = "SOLVED_FINAL.txt"

// verifyReadsFinal reports whether the verify.sh at path reads the final
// assistant message of the run from TORNO_FINAL.
func verifyReadsFinal(t *testing.T, path string) bool {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return strings.Contains(string(data), "TORNO_FINAL")
}

// TestScenariosSolvedPass checks that the reference solution of every scenario
// passes its own hidden check.
func TestScenariosSolvedPass(t *testing.T) {
	runScenarios(t, "solved", true)
}

// TestScenariosUnsolvedFail checks that the starting code of every scenario
// fails its own hidden check, so the check is actually testing the task. The
// final message is empty: for an ambiguous scenario that is a run that guessed
// or never asked.
func TestScenariosUnsolvedFail(t *testing.T) {
	runScenarios(t, "repo", false)
}

// runScenarios copies the variant directory of every scenario of Names to a temp
// directory and runs the scenario's verify.sh there, with TORNO_FINAL naming a
// file outside the copy: the SOLVED_FINAL.txt of the variant when it has one,
// else an empty file. A variant that is missing fails the test: it is never
// skipped.
func runScenarios(t *testing.T, variant string, wantPass bool) {
	t.Helper()
	bash := bashPath(t)
	for _, name := range Names {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			script, err := filepath.Abs(filepath.Join(devDir, name, "verify.sh"))
			if err != nil {
				t.Fatal(err)
			}
			src := filepath.Join(devDir, name, variant)
			if _, err := os.Stat(src); err != nil {
				t.Fatalf("scenario %s has no %s copy: %v", name, variant, err)
			}
			dir := t.TempDir()
			if err := copyTree(src, dir); err != nil {
				t.Fatalf("copy %s: %v", variant, err)
			}
			// The final message is not part of the module the model edits.
			final, err := os.ReadFile(filepath.Join(dir, solvedFinal))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			os.Remove(filepath.Join(dir, solvedFinal))
			finalPath := filepath.Join(t.TempDir(), "final")
			if err := os.WriteFile(finalPath, final, 0o644); err != nil {
				t.Fatal(err)
			}
			err = runVerify(t, bash, script, dir, finalPath)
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

// runVerify runs script with dir as the working directory and TORNO_FINAL set
// to final, like the evaluation harness does.
func runVerify(t *testing.T, bash, script, dir, final string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), verifyTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bash, script)
	cmd.Dir = dir
	cmd.Env = append(verifyEnv(), "TORNO_FINAL="+final)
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

// scenarioDirs returns the sorted scenario directories under root.
func scenarioDirs(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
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

package scripts_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestEvalCandidatesLocalFile checks that a row of a run with a signal lands in
// eval/candidates.local.md of the repo, created with the table header, and that
// the ignored file leaves the checkout clean (T282): a row used to dirty the
// main checkout and block close-task.sh. The fixture copies the real .gitignore
// of this repository, so the test fails when the local file is not ignored.
func TestEvalCandidatesLocalFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	ignore, err := os.ReadFile(filepath.Join(f.script, "..", ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.root, ".gitignore"), string(ignore), 0o644)
	f.git(t, f.root, "add", "-A")
	f.git(t, f.root, "commit", "-q", "-m", "chore: gitignore")
	head := f.git(t, f.root, "rev-parse", "--short", "HEAD")

	// Out of turns is the only signal: the fixture repo has no Torno-Cost data,
	// so the cost signal is skipped.
	stdout, stderr, code := f.run(t, "eval-candidates.sh", []string{
		"--repo", f.root, "--task", "282", "--slug", "candidates-local",
		"--turns", "1", "--max-turns", "1", "--cost", "0.05",
	}, "")
	if code != 0 {
		t.Fatalf("eval-candidates.sh exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
	if want := "candidate T282 candidates-local: out of turns"; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not contain %q:\n%s", want, stderr)
	}

	local := filepath.Join(f.root, "eval", "candidates.local.md")
	data, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("read %s: %v", local, err)
	}
	content := string(data)
	if want := "| date | task | signals | cost | parent | status |"; !strings.Contains(content, want) {
		t.Errorf("%s has no table header:\n%s", local, content)
	}
	want := "| " + time.Now().UTC().Format("2006-01-02") +
		" | T282 candidates-local | out of turns | $0.0500 | " + head + " | new |"
	if got := lastLine(content); got != want {
		t.Errorf("last row = %q, want %q", got, want)
	}

	// A second run appends below the same header.
	if _, stderr, code := f.run(t, "eval-candidates.sh", []string{
		"--repo", f.root, "--task", "283", "--slug", "candidates-local-again",
		"--turns", "2", "--max-turns", "2",
	}, ""); code != 0 {
		t.Fatalf("the second eval-candidates.sh exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	data, err = os.ReadFile(local)
	if err != nil {
		t.Fatal(err)
	}
	content = string(data)
	if n := strings.Count(content, "| date | task | signals | cost | parent | status |"); n != 1 {
		t.Errorf("the table header appears %d times, want 1:\n%s", n, content)
	}
	if want := "| T283 candidates-local-again | out of turns"; !strings.Contains(content, want) {
		t.Errorf("%s does not hold the second row:\n%s", local, content)
	}

	if status := f.git(t, f.root, "status", "--porcelain"); status != "" {
		t.Errorf("the repo is dirty after the rows: %q", status)
	}
}

// lastLine returns the last non-empty line of s.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

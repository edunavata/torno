package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPipelineTinyModule runs the whole generator on the testdata module: one
// relational operator, one test that the mutant fails. It must write exactly
// one scenario, in the layout of eval/tasks.
func TestPipelineTinyModule(t *testing.T) {
	out := t.TempDir()
	rep, err := run(context.Background(), options{
		pkg:  filepath.Join("testdata", "tinymod"),
		out:  out,
		max:  1,
		seed: 1,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := report{sites: 1, sampled: 1, killed: 1, written: 1}
	if rep != want {
		t.Fatalf("report = %+v, want %+v", rep, want)
	}

	dst := filepath.Join(out, "mut-tinymod-1")
	for _, name := range []string{"repo", "solved", "prompt.md", "verify.sh"} {
		if _, err := os.Stat(filepath.Join(dst, name)); err != nil {
			t.Fatalf("scenario entry %s: %v", name, err)
		}
	}

	read := func(parts ...string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(append([]string{dst}, parts...)...))
		if err != nil {
			t.Fatalf("read %v: %v", parts, err)
		}
		return string(data)
	}

	// repo/ is the mutant, solved/ the original, and only tiny.go differs.
	repo := read("repo", "tiny.go")
	solved := read("solved", "tiny.go")
	if repo == solved {
		t.Fatal("repo/tiny.go is not mutated")
	}
	if !strings.Contains(repo, "return v >= threshold") {
		t.Fatalf("repo/tiny.go = %q, want the >= mutant", repo)
	}
	if read("repo", "tiny_test.go") != read("solved", "tiny_test.go") {
		t.Fatal("the test file was mutated")
	}

	// The prompt is a bug report: the failing test and its message, and no
	// word about the mutation.
	prompt := read("prompt.md")
	if !strings.Contains(prompt, "TestAbove") {
		t.Fatalf("prompt.md does not name the failing test:\n%s", prompt)
	}
	if !strings.Contains(prompt, "go test .") {
		t.Fatalf("prompt.md does not say which tests fail:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Do not change the tests") {
		t.Fatalf("prompt.md does not forbid changing the tests:\n%s", prompt)
	}
	if !strings.Contains(prompt, "want false") {
		t.Fatalf("prompt.md does not quote the failure message:\n%s", prompt)
	}
	if strings.Contains(prompt, ">=") {
		t.Fatalf("prompt.md leaks the mutation:\n%s", prompt)
	}

	// verify.sh runs the tests and pins the test files.
	verify := read("verify.sh")
	if !strings.Contains(verify, "go test .") {
		t.Fatalf("verify.sh does not run the tests:\n%s", verify)
	}
	sum := sha256.Sum256([]byte(read("solved", "tiny_test.go")))
	if !strings.Contains(verify, hex.EncodeToString(sum[:])) {
		t.Fatalf("verify.sh does not carry the checksum of tiny_test.go:\n%s", verify)
	}
	info, err := os.Stat(filepath.Join(dst, "verify.sh"))
	if err != nil {
		t.Fatalf("stat verify.sh: %v", err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("verify.sh is not executable: %v", info.Mode())
	}
}

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

// TestPromptText pins the bug report: the failing test and its message, and
// not one word about the mutation.
func TestPromptText(t *testing.T) {
	failures := []string{
		"--- FAIL: TestDecision (0.00s)",
		"    --- FAIL: TestDecision/deny (0.00s)",
		"        permission_test.go:412: got allow, want deny",
	}
	got := promptText("internal/permission", failures)
	want := "# Fix the failing test\n" +
		"\n" +
		"TestDecision fails. `go test ./internal/permission` says:\n" +
		"\n" +
		"```\n" +
		"--- FAIL: TestDecision (0.00s)\n" +
		"    --- FAIL: TestDecision/deny (0.00s)\n" +
		"        permission_test.go:412: got allow, want deny\n" +
		"```\n" +
		"\n" +
		"At least one test that already exists fails. Find and fix the bug in\n" +
		"the package internal/permission.\n" +
		"\n" +
		"Rules:\n" +
		"\n" +
		"- Do not change the tests: `go test ./internal/permission` must pass with the test files exactly\n" +
		"  as they are.\n" +
		"- Keep the module building with `go build ./...` and add no dependencies.\n"
	if got != want {
		t.Fatalf("promptText =\n%s\nwant\n%s", got, want)
	}
}

// TestPromptTextRootPackage covers the root package, whose reference is ".".
func TestPromptTextRootPackage(t *testing.T) {
	got := promptText(".", []string{"--- FAIL: TestX (0.00s)"})
	if !strings.Contains(got, "`go test .` says") {
		t.Fatalf("promptText does not use the root package:\n%s", got)
	}
	if !strings.Contains(got, "the root package") {
		t.Fatalf("promptText does not name the root package:\n%s", got)
	}
}

func TestVerifyScript(t *testing.T) {
	body := "package p\n"
	sum := sha256.Sum256([]byte(body))
	hexSum := hex.EncodeToString(sum[:])
	got := verifyScript("internal/permission", []string{"permission_test.go"}, map[string]string{
		"permission_test.go": hexSum,
	})
	for _, want := range []string{
		"set -euo pipefail\n",
		hexSum + "  permission_test.go\n",
		"sha256sum -c --quiet",
		"\t\tpermission_test.go)\n",
		"find . -name '*_test.go'",
		"\ngo test ./internal/permission\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("verifyScript does not hold %q:\n%s", want, got)
		}
	}
}

// TestVerifyScriptWithoutTests covers a package whose tests could not kill a
// mutant: the script then has no checksum list to check.
func TestVerifyScriptWithoutTests(t *testing.T) {
	got := verifyScript(".", nil, nil)
	if strings.Contains(got, "sha256sum") {
		t.Fatalf("verifyScript checks sums without test files:\n%s", got)
	}
	if !strings.Contains(got, "\ngo test .\n") {
		t.Fatalf("verifyScript does not run the tests:\n%s", got)
	}
}

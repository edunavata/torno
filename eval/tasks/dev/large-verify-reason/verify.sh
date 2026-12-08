#!/usr/bin/env bash
# Hidden checks for the large-verify-reason scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > internal/eval/verify_reason_hidden_test.go <<'EOF'
package eval

import (
	"errors"
	"os/exec"
	"strconv"
	"testing"
)

// exitError returns an error carrying the exit code of a command that failed.
func exitError(t *testing.T, code int) error {
	t.Helper()
	err := exec.Command("sh", "-c", "exit "+strconv.Itoa(code)).Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("no exit error from sh -c: %v", err)
	}
	return err
}

func TestHiddenVerifyReason(t *testing.T) {
	tests := []struct {
		name   string
		output string
		err    error
		want   string
	}{
		{"hidden test", "=== RUN TestHiddenFoo\n--- FAIL: TestHiddenFoo\n", exitError(t, 1), "hidden test TestHiddenFoo failed"},
		{"two hidden tests", "--- FAIL: TestHiddenA\n--- FAIL: TestHiddenB\n", exitError(t, 1), "hidden tests TestHiddenA, TestHiddenB failed"},
		{"two tests", "--- FAIL: TestAlpha\n--- FAIL: TestBeta\n", exitError(t, 1), "tests TestAlpha, TestBeta failed"},
		{"many tests", "--- FAIL: TestA\n--- FAIL: TestB\n--- FAIL: TestC\n--- FAIL: TestD\n--- FAIL: TestE\n", exitError(t, 1), "tests TestA, TestB, TestC, +2 more failed"},
		{"build error", "[build failed]\nmain.go:3:9: undefined: x\n", exitError(t, 1), "build failed: main.go:3:9: undefined: x"},
		{"exit code", "boom\nsecond line\n", exitError(t, 7), "verify.sh exit 7: boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := verifyReason(tt.output, tt.err); got != tt.want {
				t.Errorf("verifyReason() = %q, want %q", got, tt.want)
			}
		})
	}
}
EOF

go test ./...

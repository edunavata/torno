package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// probeRoot is the module root the recorded samples were taken in.
const probeRoot = "/tmp/torno-mutate-1/mod"

// gotestSample reads one recorded `go test -json` output of testdata/gotest.
func gotestSample(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "gotest", name))
	if err != nil {
		t.Fatalf("read sample %s: %v", name, err)
	}
	return string(data)
}

// TestFailureReport pins the bug report built from recorded `go test -json`
// output: an assertion failure, a panic with a long stack, and a run of
// several failing tests.
func TestFailureReport(t *testing.T) {
	tests := []struct {
		name string
		file string
		want []string
	}{
		{
			"assertion failure",
			"assert.json",
			[]string{
				"--- FAIL: TestAssert",
				"probe_test.go:11: Above(3, 3) = false, want true",
				"--- FAIL: TestAssertPath",
				"probe_test.go:22: stat testdata/missing.txt: stat testdata/missing.txt: no such file or directory",
				"--- FAIL: TestAssertMany",
				"probe_test.go:28: Above(1, 3) = true, want false",
				"probe_test.go:28: Above(2, 3) = true, want false",
				"probe_test.go:28: Above(3, 3) = true, want false",
				"probe_test.go:28: Above(4, 3) = true, want false",
				"probe_test.go:28: Above(5, 3) = true, want false",
				"probe_test.go:28: Above(6, 3) = true, want false",
			},
		},
		{
			"panic with a long stack",
			"panic.json",
			[]string{
				"--- FAIL: TestPanic",
				"panic: boom: level3 [recovered, repanicked]",
			},
		},
		{
			"several failing tests",
			"multi.json",
			[]string{
				"--- FAIL: TestMultiA",
				"probe_test.go:41: MultiA got 1, want 2",
				"--- FAIL: TestMultiB",
				`probe_test.go:45: MultiB got "a", want "b"`,
				"--- FAIL: TestMultiC",
				"probe_test.go:49: MultiC got true, want false",
			},
		},
		{
			"no message",
			"bare.json",
			[]string{
				"TestBareFail fails (no message; run the test to see it)",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := failureReport(gotestSample(t, tt.file), probeRoot)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("failureReport =\n%s\nwant\n%s",
					strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

// TestFailureReportTempDir checks that no sample leaks the temporary directory
// of the module copy.
func TestFailureReportTempDir(t *testing.T) {
	for _, file := range []string{"assert.json", "panic.json", "multi.json", "bare.json"} {
		got := failureReport(gotestSample(t, file), probeRoot)
		for _, line := range got {
			if strings.Contains(line, probeRoot) {
				t.Fatalf("%s: report line %q carries the temp dir", file, line)
			}
		}
	}
}

// TestBuildFailure pins the verdict of a run that failed before running a test
// and reports nothing to fix.
func TestBuildFailure(t *testing.T) {
	build := gotestSample(t, "buildfail.json")
	if !buildFailure(build) {
		t.Fatal("buildFailure = false, want true for a build failure")
	}
	if got := failureReport(build, probeRoot); len(got) != 0 {
		t.Fatalf("failureReport = %v, want no report for a build failure", got)
	}
	if buildFailure(gotestSample(t, "assert.json")) {
		t.Fatal("buildFailure = true, want false for a run of failing tests")
	}
}

// TestPromptTextNoMessage checks that a test the report could say nothing
// about is still named in the prompt.
func TestPromptTextNoMessage(t *testing.T) {
	prompt := promptText(".", failureReport(gotestSample(t, "bare.json"), probeRoot))
	if !strings.Contains(prompt, "TestBareFail fails.") {
		t.Fatalf("prompt does not name the failing test:\n%s", prompt)
	}
}

// TestMeaningful pins which lines of a go test output say what failed.
func TestMeaningful(t *testing.T) {
	tests := []struct {
		name string
		line string
		want bool
	}{
		{"test message", "probe_test.go:11: Above(3, 3) = false, want true", true},
		{"panic", "panic: boom: level3 [recovered, repanicked]", true},
		{"got and want", "got 1, want 2", true},
		{"FAIL summary", "--- FAIL: TestAssert (0.00s)", false},
		{"run header", "=== RUN   TestAssert", false},
		{"goroutine header", "goroutine 7 [running]:", false},
		{"stack frame with offset", "\t/tmp/torno-mutate-1/mod/probe_test.go:33 +0x25", false},
		{"stack frame source", "\t/tmp/torno-mutate-1/mod/probe.go:8", false},
		{"frame pointer", "\t/usr/local/go/src/runtime/proc.go:285 fp=0x7ffef", false},
		{"panic frame", "panic({0x6bc530?, 0x5646b0?})", false},
		{"created by", "created by testing.(*T).Run in goroutine 1", false},
		{"exit status", "exit status 2", false},
		{"package FAIL", "FAIL\texample.com/probe\t0.001s", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := meaningful(tt.line); got != tt.want {
				t.Fatalf("meaningful(%q) = %v, want %v", tt.line, got, tt.want)
			}
		})
	}
}

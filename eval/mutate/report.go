// Turning the `go test -json` stream of one mutant into the bug report of a
// scenario.
package main

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
)

// maxFailures is how many failed tests the bug report of a scenario names.
const maxFailures = 3

// maxFailureLines is how many lines of one test's output the report quotes.
const maxFailureLines = 6

// noMessage is what the report says about a test that failed without printing
// anything useful.
const noMessage = " fails (no message; run the test to see it)"

// testEvent is one record of the `go test -json` stream, the fields this tool
// reads of it.
type testEvent struct {
	Action string
	Test   string
	Output string
}

// pcOffset matches the program counter offset of a panic stack frame.
var pcOffset = regexp.MustCompile(`\+0x[0-9a-f]+`)

// testLine matches a message of a test file: the file, its line and the text.
var testLine = regexp.MustCompile(`_test\.go:\d+:`)

// events decodes the records of a `go test -json` output. Anything that is not
// a JSON record, such as a line the go command wrote to stderr, is not part of
// the stream and is skipped.
func events(out string) []testEvent {
	var evs []testEvent
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "{") {
			continue
		}
		var ev testEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		evs = append(evs, ev)
	}
	return evs
}

// buildFailure reports whether a `go test -json` run failed before running a
// test, because the mutant broke the package or a test file does not compile
// with it. go test marks that with a build-fail event and a "[build failed]"
// summary.
func buildFailure(out string) bool {
	if strings.Contains(out, "[build failed]") || strings.Contains(out, "[setup failed]") {
		return true
	}
	for _, ev := range events(out) {
		if ev.Action == "build-fail" {
			return true
		}
	}
	return false
}

// failureReport builds the bug report of one mutant from the `go test -json`
// output of its package: up to maxFailures failed tests, each named with the
// meaningful lines of its output, and nothing about the mutation. Paths under
// root, the copy of the module in the temp dir, become relative to it, so the
// report never carries the temporary directory.
func failureReport(out, root string) []string {
	root = strings.TrimSuffix(filepath.ToSlash(root), "/")

	lines := map[string][]string{}
	failed := map[string]bool{}
	seen := map[string]bool{}
	var order []string
	for _, ev := range events(out) {
		if ev.Test == "" {
			continue
		}
		name := topLevel(ev.Test)
		if !seen[name] {
			seen[name] = true
			order = append(order, name)
		}
		switch ev.Action {
		case "output":
			lines[name] = append(lines[name], ev.Output)
		case "fail":
			failed[name] = true
		}
	}

	var report []string
	named := 0
	for _, name := range order {
		if !failed[name] {
			continue
		}
		if named == maxFailures {
			break
		}
		named++
		kept := meaningfulLines(lines[name], root)
		if len(kept) == 0 {
			report = append(report, name+noMessage)
			continue
		}
		report = append(report, "--- FAIL: "+name)
		report = append(report, kept...)
	}
	return report
}

// topLevel is the test a name belongs to: the output of a subtest is part of
// the output of the test that ran it.
func topLevel(name string) string {
	if i := strings.IndexByte(name, '/'); i >= 0 {
		return name[:i]
	}
	return name
}

// meaningfulLines keeps the lines of a test's output that say what failed and
// rewrites the paths under root. A report quotes at most maxFailureLines.
func meaningfulLines(output []string, root string) []string {
	var kept []string
	for _, raw := range output {
		line := strings.TrimSpace(raw)
		if !meaningful(line) {
			continue
		}
		kept = append(kept, relative(line, root))
		if len(kept) == maxFailureLines {
			break
		}
	}
	return kept
}

// meaningful reports whether a line of go test output says what failed: a
// message of a test file, a panic line or a got/want line. Goroutine headers,
// stack frames, "created by" notes, exit statuses and the FAIL summaries of go
// test say nothing about the bug and stay out.
func meaningful(line string) bool {
	switch {
	case line == "",
		strings.HasPrefix(line, "--- FAIL: "),
		strings.HasPrefix(line, "--- PASS: "),
		strings.HasPrefix(line, "=== RUN"),
		strings.HasPrefix(line, "=== PAUSE"),
		strings.HasPrefix(line, "=== CONT"),
		strings.HasPrefix(line, "goroutine "),
		strings.HasPrefix(line, "created by "),
		strings.HasPrefix(line, "exit status "),
		strings.HasPrefix(line, "panic("),
		line == "FAIL",
		strings.HasPrefix(line, "FAIL\t"),
		strings.HasPrefix(line, "ok  \t"):
		return false
	case stackFrame(line):
		return false
	case testLine.MatchString(line),
		strings.Contains(line, "panic:"),
		strings.Contains(line, "got "),
		strings.Contains(line, "want "):
		return true
	}
	return false
}

// stackFrame reports whether a line is a frame of a panic stack trace: a
// program counter offset or a frame pointer.
func stackFrame(line string) bool {
	if strings.Contains(line, "fp=0x") {
		return true
	}
	return pcOffset.MatchString(line)
}

// relative rewrites the paths of a line under the module root, so the temp
// directory of the mutant never reaches a prompt.
func relative(line, root string) string {
	if root == "" {
		return line
	}
	return strings.ReplaceAll(line, root+"/", "")
}

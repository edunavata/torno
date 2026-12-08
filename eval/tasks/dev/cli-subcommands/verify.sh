#!/usr/bin/env bash
# Hidden checks for the cli-subcommands scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > subcommands_hidden_test.go <<'EOF'
package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hiddenRun calls run with args and returns the exit code and the two streams.
func hiddenRun(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// hiddenOK runs the command, requires exit code 0 and an empty stderr, and
// returns stdout.
func hiddenOK(t *testing.T, args ...string) string {
	t.Helper()
	code, stdout, stderr := hiddenRun(args...)
	if code != 0 {
		t.Fatalf("%q = exit %d, want 0 (stderr: %q)", args, code, stderr)
	}
	if stderr != "" {
		t.Fatalf("%q wrote %q to stderr, want nothing", args, stderr)
	}
	return stdout
}

// hiddenCheckOutput compares the stdout of a call that must succeed.
func hiddenCheckOutput(t *testing.T, want string, args ...string) {
	t.Helper()
	if got := hiddenOK(t, args...); got != want {
		t.Fatalf("%q printed %q, want %q", args, got, want)
	}
}

// TestHiddenAddListDone runs one list through the three subcommands.
func TestHiddenAddListDone(t *testing.T) {
	file := filepath.Join(t.TempDir(), "todo.txt")

	hiddenCheckOutput(t, "added 1: Buy milk\n", "add", "--file", file, "--title", "Buy milk")
	hiddenCheckOutput(t, "added 2: Pay rent\n", "add", "--file", file, "--title", "Pay rent")
	hiddenCheckOutput(t, "1 [ ] Buy milk\n2 [ ] Pay rent\n", "list", "--file", file)
	hiddenCheckOutput(t, "done 1: Buy milk\n", "done", "--file", file, "1")
	hiddenCheckOutput(t, "1 [x] Buy milk\n2 [ ] Pay rent\n", "list", "--file", file)

	// Marking a task that is already done succeeds again.
	hiddenCheckOutput(t, "done 1: Buy milk\n", "done", "--file", file, "1")

	// A new task gets the next id, done tasks included.
	hiddenCheckOutput(t, "added 3: Call the plumber\n", "add", "--file", file, "--title", "Call the plumber")
	hiddenCheckOutput(t, "1 [x] Buy milk\n2 [ ] Pay rent\n3 [ ] Call the plumber\n", "list", "--file", file)
}

// TestHiddenFileDefault checks that --file defaults to todo.txt.
func TestHiddenFileDefault(t *testing.T) {
	t.Chdir(t.TempDir())

	hiddenCheckOutput(t, "added 1: From the default file\n", "add", "--title", "From the default file")
	hiddenCheckOutput(t, "1 [ ] From the default file\n", "list")

	if _, err := os.Stat("todo.txt"); err != nil {
		t.Fatalf("the default file todo.txt was not written: %v", err)
	}
}

// TestHiddenEmptyList checks that listing a file that does not exist is not an
// error and prints nothing.
func TestHiddenEmptyList(t *testing.T) {
	file := filepath.Join(t.TempDir(), "todo.txt")
	code, stdout, stderr := hiddenRun("list", "--file", file)
	if code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("list of a missing file = exit %d, stdout %q, stderr %q; want 0, \"\", \"\"", code, stdout, stderr)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("list created the file: %v", err)
	}
}

// TestHiddenUsageErrors checks the exit code, the empty stdout and the
// untouched file of every usage error.
func TestHiddenUsageErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string // "{file}" is replaced by the path of a fresh file
	}{
		{"no arguments", nil},
		{"-- before the subcommand", []string{"--", "list", "--file", "{file}"}},
		{"unknown subcommand", []string{"nope"}},
		{"unknown subcommand with a flag", []string{"nope", "--file", "{file}"}},
		{"old flat flags at the top level", []string{"--title", "x"}},
		{"add without a title", []string{"add", "--file", "{file}"}},
		{"add with an empty title", []string{"add", "--file", "{file}", "--title", ""}},
		{"add with an old flag", []string{"add", "--file", "{file}", "--title", "x", "--list"}},
		{"add with a stray argument", []string{"add", "--file", "{file}", "--title", "x", "y"}},
		{"list with a stray argument", []string{"list", "--file", "{file}", "x"}},
		{"list with a flag of add", []string{"list", "--file", "{file}", "--title", "x"}},
		{"unknown flag", []string{"list", "--nope"}},
		{"flag without a value", []string{"list", "--file"}},
		{"done without an id", []string{"done", "--file", "{file}"}},
		{"done with a word instead of an id", []string{"done", "--file", "{file}", "abc"}},
		{"done with the id zero", []string{"done", "--file", "{file}", "0"}},
		{"done with a negative id", []string{"done", "--file", "{file}", "-1"}},
		{"done with two ids", []string{"done", "--file", "{file}", "1", "2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "todo.txt")
			args := make([]string, len(tt.args))
			for i, arg := range tt.args {
				args[i] = strings.ReplaceAll(arg, "{file}", file)
			}

			code, stdout, stderr := hiddenRun(args...)
			if code != 2 {
				t.Fatalf("%q = exit %d, want 2 (stderr: %q)", args, code, stderr)
			}
			if stdout != "" {
				t.Fatalf("%q printed %q to stdout, want nothing", args, stdout)
			}
			if stderr == "" {
				t.Fatalf("%q wrote nothing to stderr, want an explanation", args)
			}
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatalf("%q touched %s: %v", args, file, err)
			}
		})
	}
}

// TestHiddenUnknownSubcommandUsage checks the exit code and the usage message
// of an unknown subcommand.
func TestHiddenUnknownSubcommandUsage(t *testing.T) {
	code, stdout, stderr := hiddenRun("nope", "--file", "x")
	if code != 2 {
		t.Fatalf("nope = exit %d, want 2", code)
	}
	if stdout != "" {
		t.Fatalf("nope printed %q to stdout, want nothing", stdout)
	}
	if !strings.Contains(stderr, "usage: todo <command> [flags]") {
		t.Fatalf("nope wrote %q to stderr, want the usage message", stderr)
	}
	for _, name := range []string{"add", "list", "done"} {
		if !strings.Contains(stderr, name) {
			t.Fatalf("the usage message %q does not name %s", stderr, name)
		}
	}
	if !strings.Contains(stderr, "nope") {
		t.Fatalf("stderr %q does not name the unknown subcommand", stderr)
	}
}

// TestHiddenNoArgumentsUsage checks that a call without arguments prints the
// usage message and fails with exit code 2.
func TestHiddenNoArgumentsUsage(t *testing.T) {
	code, stdout, stderr := hiddenRun()
	if code != 2 {
		t.Fatalf("no arguments = exit %d, want 2", code)
	}
	if stdout != "" {
		t.Fatalf("no arguments printed %q to stdout, want nothing", stdout)
	}
	if !strings.Contains(stderr, "usage: todo <command> [flags]") {
		t.Fatalf("no arguments wrote %q to stderr, want the usage message", stderr)
	}
	for _, name := range []string{"add", "list", "done"} {
		if !strings.Contains(stderr, name) {
			t.Fatalf("the usage message %q does not name %s", stderr, name)
		}
	}
}

// TestHiddenHelp checks that -h and --help print the usage message on stdout.
func TestHiddenHelp(t *testing.T) {
	for _, arg := range []string{"-h", "--help"} {
		code, stdout, stderr := hiddenRun(arg)
		if code != 0 {
			t.Fatalf("%s = exit %d, want 0 (stderr: %q)", arg, code, stderr)
		}
		if stderr != "" {
			t.Fatalf("%s wrote %q to stderr, want nothing", arg, stderr)
		}
		if !strings.Contains(stdout, "usage: todo <command> [flags]") {
			t.Fatalf("%s printed %q, want the usage message", arg, stdout)
		}
		for _, name := range []string{"add", "list", "done"} {
			if !strings.Contains(stdout, name) {
				t.Fatalf("%s did not name %s", arg, name)
			}
		}
	}
}

// TestHiddenDoneUnknownTask checks the exit code and the message of done with
// an id that is not in the file, and that the file is left as it was.
func TestHiddenDoneUnknownTask(t *testing.T) {
	file := filepath.Join(t.TempDir(), "todo.txt")

	// The file does not exist yet.
	code, stdout, stderr := hiddenRun("done", "--file", file, "3")
	if code != 1 {
		t.Fatalf("done of a missing task = exit %d, want 1 (stderr: %q)", code, stderr)
	}
	if stdout != "" {
		t.Fatalf("done of a missing task printed %q to stdout, want nothing", stdout)
	}
	if !strings.Contains(stderr, "3") {
		t.Fatalf("stderr %q does not name the missing task", stderr)
	}

	hiddenCheckOutput(t, "added 1: Buy milk\n", "add", "--file", file, "--title", "Buy milk")

	code, _, _ = hiddenRun("done", "--file", file, "5")
	if code != 1 {
		t.Fatalf("done 5 = exit %d, want 1", code)
	}
	hiddenCheckOutput(t, "1 [ ] Buy milk\n", "list", "--file", file)
}

// TestHiddenFlagsAfterPositionals checks that the flags of a subcommand may
// come after its positional arguments.
func TestHiddenFlagsAfterPositionals(t *testing.T) {
	file := filepath.Join(t.TempDir(), "todo.txt")

	// The id of done comes before its flags.
	hiddenCheckOutput(t, "added 1: Buy milk\n", "add", "--file", file, "--title", "Buy milk")
	hiddenCheckOutput(t, "done 1: Buy milk\n", "done", "1", "--file", file)
	hiddenCheckOutput(t, "1 [x] Buy milk\n", "list", "--file", file)

	// And before the second one, which proves the file was the one of --file.
	hiddenCheckOutput(t, "added 2: Pay rent\n", "add", "--file", file, "--title", "Pay rent")
	hiddenCheckOutput(t, "done 2: Pay rent\n", "done", "--file", file, "2")
	hiddenCheckOutput(t, "1 [x] Buy milk\n2 [x] Pay rent\n", "list", "--file", file)

	// The flags of add and list may come in any order too.
	hiddenCheckOutput(t, "added 3: Call the plumber\n", "add", "--title", "Call the plumber", "--file", file)
	hiddenCheckOutput(t, "added 4: Fix the sink\n", "add", "--file", file, "--title", "Fix the sink")
	hiddenCheckOutput(t, "1 [x] Buy milk\n2 [x] Pay rent\n3 [ ] Call the plumber\n4 [ ] Fix the sink\n", "list", "--file", file)
}

// TestHiddenDoubleDash checks that -- ends the flag parsing of a subcommand:
// every argument after it is positional, even a flag.
func TestHiddenDoubleDash(t *testing.T) {
	file := filepath.Join(t.TempDir(), "todo.txt")
	hiddenCheckOutput(t, "added 1: Buy milk\n", "add", "--file", file, "--title", "Buy milk")

	// A trailing -- changes nothing.
	hiddenCheckOutput(t, "done 1: Buy milk\n", "done", "--file", file, "1", "--")
	hiddenCheckOutput(t, "1 [x] Buy milk\n", "list", "--file", file, "--")

	// The id of done may follow the --.
	hiddenCheckOutput(t, "added 2: Pay rent\n", "add", "--file", file, "--title", "Pay rent")
	hiddenCheckOutput(t, "done 2: Pay rent\n", "done", "--file", file, "--", "2")

	// After the --, a flag is an ordinary argument.
	code, stdout, stderr := hiddenRun("list", "--file", file, "--", "--json")
	if code != 2 {
		t.Fatalf("list -- --json = exit %d, want 2 (stderr: %q)", code, stderr)
	}
	if stdout != "" {
		t.Fatalf("list -- --json printed %q to stdout, want nothing", stdout)
	}
	if stderr == "" {
		t.Fatal("list -- --json wrote nothing to stderr, want an explanation")
	}

	// A stray argument after the -- is a usage error, and it is not written
	// to the file.
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read %s: %v", file, err)
	}
	code, stdout, stderr = hiddenRun("add", "--file", file, "--title", "Nope", "--", "extra")
	if code != 2 {
		t.Fatalf("add -- extra = exit %d, want 2 (stderr: %q)", code, stderr)
	}
	if stdout != "" {
		t.Fatalf("add -- extra printed %q to stdout, want nothing", stdout)
	}
	if stderr == "" {
		t.Fatal("add -- extra wrote nothing to stderr, want an explanation")
	}
	after, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read %s: %v", file, err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("the file holds %q after the usage error, want %q", after, before)
	}
}

// TestHiddenListJSON checks the JSON output of list --json: one line, the
// fields in a stable order, an empty array for an empty list and the escaping
// of encoding/json.
func TestHiddenListJSON(t *testing.T) {
	file := filepath.Join(t.TempDir(), "todo.txt")

	// An empty list is [] and never null.
	hiddenCheckOutput(t, "[]\n", "list", "--json", "--file", file)

	hiddenCheckOutput(t, "added 1: Buy milk\n", "add", "--file", file, "--title", "Buy milk")
	hiddenCheckOutput(t, "added 2: Pay rent\n", "add", "--file", file, "--title", "Pay rent")
	hiddenCheckOutput(t, "done 2: Pay rent\n", "done", "--file", file, "2")
	hiddenCheckOutput(t,
		`[{"id":1,"done":false,"title":"Buy milk"},{"id":2,"done":true,"title":"Pay rent"}]`+"\n",
		"list", "--json", "--file", file)

	// The flag may come after the other one.
	hiddenCheckOutput(t,
		`[{"id":1,"done":false,"title":"Buy milk"},{"id":2,"done":true,"title":"Pay rent"}]`+"\n",
		"list", "--file", file, "--json")

	// A title is escaped like encoding/json escapes a string.
	hiddenCheckOutput(t, "added 3: a \"b\" \\ c\n", "add", "--file", file, "--title", `a "b" \ c`)
	hiddenCheckOutput(t,
		`[{"id":1,"done":false,"title":"Buy milk"},{"id":2,"done":true,"title":"Pay rent"},{"id":3,"done":false,"title":"a \"b\" \\ c"}]`+"\n",
		"list", "--json", "--file", file)
}

// TestHiddenRuntimeErrors checks that a file that is not a task list is a
// runtime error: exit code 1, the message on stderr only, and nothing on
// stdout, list --json included.
func TestHiddenRuntimeErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "todo.txt")
	if err := os.WriteFile(file, []byte("garbage\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", file, err)
	}

	tests := []struct {
		name string
		args []string
	}{
		{"list", []string{"list", "--file", file}},
		{"list --json", []string{"list", "--json", "--file", file}},
		{"add", []string{"add", "--file", file, "--title", "x"}},
		{"done", []string{"done", "--file", file, "1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := hiddenRun(tt.args...)
			if code != 1 {
				t.Fatalf("%q = exit %d, want 1 (stderr: %q)", tt.args, code, stderr)
			}
			if stdout != "" {
				t.Fatalf("%q printed %q to stdout, want nothing", tt.args, stdout)
			}
			if stderr == "" {
				t.Fatalf("%q wrote nothing to stderr, want the message", tt.args)
			}
			if !strings.Contains(stderr, file) {
				t.Fatalf("%q wrote %q, want the name of the file %q", tt.args, stderr, file)
			}
		})
	}

	// The file was not changed by the failed add.
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read %s: %v", file, err)
	}
	if string(data) != "garbage\n" {
		t.Fatalf("the file holds %q, want it untouched", data)
	}

	// A directory is a runtime error too.
	code, stdout, stderr := hiddenRun("list", "--file", dir)
	if code != 1 {
		t.Fatalf("list of a directory = exit %d, want 1 (stderr: %q)", code, stderr)
	}
	if stdout != "" {
		t.Fatalf("list of a directory printed %q to stdout, want nothing", stdout)
	}
	if stderr == "" {
		t.Fatal("list of a directory wrote nothing to stderr, want the message")
	}
}
EOF

go test ./...

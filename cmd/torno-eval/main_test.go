package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// resultStream is the canned stream-json of a successful run, as
// torno -p --output-format stream-json writes it.
const resultStream = `{"type":"result","subtype":"success","is_error":false,` +
	`"num_turns":2,"num_compactions":0,"total_cost_usd":0.001,` +
	`"usage":{"input_tokens":10,"output_tokens":5,"cost_usd":0.001},` +
	`"model":"m","session_path":"/tmp/s.jsonl"}`

func TestParseDefaults(t *testing.T) {
	opt, err := parse(nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := options{
		Tasks: defaultTasks, TornoArgs: defaultTornoArgs,
		MaxTurns: defaultMaxTurns, MaxCost: defaultMaxCost,
	}
	if !reflect.DeepEqual(opt, want) {
		t.Errorf("parse(nil) = %+v, want %+v", opt, want)
	}
}

// TestParseTornoArgsDefault checks that the flag help documents the default the
// run uses when no --torno-arg is given.
func TestParseTornoArgsDefault(t *testing.T) {
	var errw bytes.Buffer
	if _, err := parse([]string{"-h"}, &errw); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("parse(-h) = %v, want flag.ErrHelp", err)
	}
	help := errw.String()
	if !strings.Contains(help, "torno-arg") {
		t.Errorf("help = %q, want the --torno-arg flag", help)
	}
	for _, arg := range defaultTornoArgs {
		if !strings.Contains(help, arg) {
			t.Errorf("help = %q, want the default argument %q", help, arg)
		}
	}
}

func TestParseFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want options
	}{
		{
			"models list",
			[]string{"--models", "a, b ,"},
			options{
				Models: []string{"a", "b"}, Tasks: defaultTasks, TornoArgs: defaultTornoArgs,
				MaxTurns: defaultMaxTurns, MaxCost: defaultMaxCost,
			},
		},
		{
			"empty model entries",
			[]string{"--models", "a,,b"},
			options{
				Models: []string{"a", "b"}, Tasks: defaultTasks, TornoArgs: defaultTornoArgs,
				MaxTurns: defaultMaxTurns, MaxCost: defaultMaxCost,
			},
		},
		{
			"every flag",
			[]string{
				"--models", "m", "--tasks", "t", "--torno", "/bin/torno",
				"--max-turns", "5", "--max-cost", "0.25", "--jsonl", "r.jsonl", "--timeout", "90s",
				"--torno-arg", "--permission-mode", "--torno-arg", "plan",
			},
			options{
				Models: []string{"m"}, Tasks: "t", Torno: "/bin/torno",
				TornoArgs: []string{"--permission-mode", "plan"},
				MaxTurns:  5, MaxCost: 0.25, JSONL: "r.jsonl", Timeout: 90 * time.Second,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parse(tt.args, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parse(%q) = %+v, want %+v", tt.args, got, tt.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"negative max turns", []string{"--max-turns", "-1"}},
		{"negative max cost", []string{"--max-cost", "-0.01"}},
		{"negative timeout", []string{"--timeout", "-1s"}},
		{"empty tasks", []string{"--tasks", ""}},
		{"unexpected argument", []string{"extra"}},
		{"unknown flag", []string{"--nope"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := parse(tt.args, io.Discard); err == nil {
				t.Errorf("parse(%q) succeeded, want an error", tt.args)
			}
		})
	}
	t.Run("help", func(t *testing.T) {
		if _, err := parse([]string{"-h"}, io.Discard); !errors.Is(err, flag.ErrHelp) {
			t.Errorf("parse(-h) = %v, want flag.ErrHelp", err)
		}
	})
}

func TestScenarios(t *testing.T) {
	t.Run("sorted", func(t *testing.T) {
		root := t.TempDir()
		writeScenario(t, root, "b")
		writeScenario(t, root, "a")
		writeFile(t, filepath.Join(root, "notes.txt"), "not a scenario\n")
		scs, err := scenarios(root)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, sc := range scs {
			names = append(names, sc.Name)
		}
		if want := []string{"a", "b"}; !reflect.DeepEqual(names, want) {
			t.Errorf("scenarios = %q, want %q", names, want)
		}
	})
	t.Run("incomplete scenario", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "c", "prompt.md"), "Do the task.\n")
		_, err := scenarios(root)
		if err == nil || !strings.Contains(err.Error(), "c") {
			t.Errorf("scenarios = %v, want an error naming c", err)
		}
	})
	t.Run("empty root", func(t *testing.T) {
		if _, err := scenarios(t.TempDir()); err == nil {
			t.Error("scenarios succeeded on an empty root")
		}
	})
}

func TestRunWritesReports(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	writeScenario(t, root, "one")
	writeScenario(t, root, "two")
	bin := fakeTorno(t)
	path := filepath.Join(t.TempDir(), "results.jsonl")

	var stderr bytes.Buffer
	code := run([]string{
		"--tasks", root, "--torno", bin, "--models", "a,b",
		"--max-turns", "7", "--max-cost", "0.5", "--jsonl", path,
	}, io.Discard, &stderr)
	if code != 0 {
		t.Fatalf("run = %d, want 0; stderr: %s", code, stderr.String())
	}

	lines := readLines(t, path)
	if len(lines) != 4 {
		t.Fatalf("WriteJSONL wrote %d lines, want 4: %q", len(lines), lines)
	}
	want := []struct{ scenario, model string }{
		{"one", "a"}, {"one", "b"}, {"two", "a"}, {"two", "b"},
	}
	for i, w := range want {
		var got struct {
			Scenario string `json:"scenario"`
			Model    string `json:"model"`
			Pass     bool   `json:"pass"`
			Turns    int    `json:"turns"`
		}
		if err := json.Unmarshal([]byte(lines[i]), &got); err != nil {
			t.Fatalf("line %d: %v", i, err)
		}
		if got.Scenario != w.scenario || got.Model != w.model || !got.Pass || got.Turns != 2 {
			t.Errorf("line %d = %+v, want %s/%s pass with 2 turns", i, got, w.scenario, w.model)
		}
	}

	table := stderr.String()
	if !strings.Contains(table, "MODEL") || !strings.Contains(table, "a") || !strings.Contains(table, "b") {
		t.Errorf("summary table = %q, want a row per model", table)
	}
}

// TestRunPrintsProgress checks the one progress line stderr gets per run, in
// order, and that stdout stays a clean JSONL stream.
func TestRunPrintsProgress(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	writeScenario(t, root, "one")
	writeScenario(t, root, "two")

	var stdout, stderr bytes.Buffer
	code := run([]string{"--tasks", root, "--torno", fakeTorno(t), "--models", "a,b"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run = %d, want 0; stderr: %s", code, stderr.String())
	}

	// The progress lines are not on stdout.
	out := reportLines(stdout.String())
	if len(out) != 4 {
		t.Fatalf("stdout lines = %d, want 4:\n%s", len(out), stdout.String())
	}
	for _, line := range out {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Errorf("stdout line %q is not JSON: %v", line, err)
		}
	}

	var prog []string
	for _, line := range reportLines(stderr.String()) {
		if strings.HasPrefix(line, "[") {
			prog = append(prog, line)
		}
	}
	want := []string{
		"[1/4] one a: pass 2 turns $0.0010",
		"[2/4] one b: pass 2 turns $0.0010",
		"[3/4] two a: pass 2 turns $0.0010",
		"[4/4] two b: pass 2 turns $0.0010",
	}
	if !slices.Equal(prog, want) {
		t.Errorf("progress = %q, want %q", prog, want)
	}
}

// reportLines splits a report into its non-empty trimmed lines.
func reportLines(report string) []string {
	var out []string
	for _, line := range strings.Split(report, "\n") {
		if s := strings.TrimSpace(line); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func TestRunReportsFailure(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	writeScenario(t, root, "one")
	writeFile(t, filepath.Join(root, "one", "verify.sh"), "#!/usr/bin/env bash\nexit 1\n")

	var stdout, stderr bytes.Buffer
	code := run([]string{"--tasks", root, "--torno", fakeTorno(t), "--models", "a"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run = %d, want 0: a failed run belongs to the report", code)
	}
	var got struct {
		Pass  bool   `json:"pass"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout.String())), &got); err != nil {
		t.Fatalf("jsonl line %q: %v", stdout.String(), err)
	}
	if got.Pass || !strings.Contains(got.Error, "verify.sh") {
		t.Errorf("result = %+v, want a failed verify.sh", got)
	}
	if want := "[1/1] one a: fail 2 turns $0.0010"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr = %q, want the progress line %q", stderr.String(), want)
	}
}

// TestRunPassesDefaultTornoArgs checks that a run without --torno-arg launches
// torno with the default permissions, so a scenario can build and test its code.
func TestRunPassesDefaultTornoArgs(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	writeScenario(t, root, "one")
	argsLog := filepath.Join(t.TempDir(), "args")
	t.Setenv("FAKE_TORNO_ARGS", argsLog)

	code := run([]string{"--tasks", root, "--torno", fakeTorno(t), "--models", "a"}, io.Discard, io.Discard)
	if code != 0 {
		t.Fatalf("run = %d, want 0", code)
	}

	got := readLines(t, argsLog)
	if len(got) < len(defaultTornoArgs) {
		t.Fatalf("torno args = %q, want the default %q", got, defaultTornoArgs)
	}
	tail := got[len(got)-len(defaultTornoArgs):]
	if !reflect.DeepEqual(tail, defaultTornoArgs) {
		t.Errorf("torno args = %q, want them to end with %q", got, defaultTornoArgs)
	}
}

// requireTools skips the test when a tool the harness shells out to is missing.
func requireTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"bash", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not found in PATH", tool)
		}
	}
}

// writeScenario writes a well-formed scenario under root: a repository, a
// prompt and a check that passes.
func writeScenario(t *testing.T, root, name string) {
	t.Helper()
	dir := filepath.Join(root, name)
	writeFile(t, filepath.Join(dir, "repo", "main.go"), "package main\n\nfunc main() {}\n")
	writeFile(t, filepath.Join(dir, "prompt.md"), "Do the task.\n")
	writeFile(t, filepath.Join(dir, "verify.sh"), "#!/usr/bin/env bash\nset -euo pipefail\nexit 0\n")
}

// fakeTorno writes an executable torno stub that records its arguments, prints
// one successful stream-json result line, and returns its path.
func fakeTorno(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "torno")
	writeFile(t, path, `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$@" > "${FAKE_TORNO_ARGS:-/dev/null}"
cat <<'JSON'
`+resultStream+"\nJSON\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeFile writes a fixture file, creating its directory.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// readLines returns the non-empty trimmed lines of path.
func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		if s := strings.TrimSpace(line); s != "" {
			out = append(out, s)
		}
	}
	return out
}

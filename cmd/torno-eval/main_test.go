package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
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
		Jobs: 1, PerModel: defaultPerModel,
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
				Jobs: 2, PerModel: defaultPerModel,
			},
		},
		{
			"empty model entries",
			[]string{"--models", "a,,b"},
			options{
				Models: []string{"a", "b"}, Tasks: defaultTasks, TornoArgs: defaultTornoArgs,
				MaxTurns: defaultMaxTurns, MaxCost: defaultMaxCost,
				Jobs: 2, PerModel: defaultPerModel,
			},
		},
		{
			"every flag",
			[]string{
				"--models", "m", "--tasks", "t", "--torno", "/bin/torno",
				"--max-turns", "5", "--max-cost", "0.25", "--jsonl", "r.jsonl", "--timeout", "90s",
				"-j", "4", "--per-model", "2",
				"--torno-arg", "--permission-mode", "--torno-arg", "plan", "-v",
			},
			options{
				Models: []string{"m"}, Tasks: "t", Torno: "/bin/torno",
				TornoArgs: []string{"--permission-mode", "plan"},
				MaxTurns:  5, MaxCost: 0.25, Jobs: 4, PerModel: 2,
				JSONL: "r.jsonl", Timeout: 90 * time.Second, Verbose: true,
			},
		},
		{
			"long verbose",
			[]string{"--verbose"},
			options{
				Tasks: defaultTasks, TornoArgs: defaultTornoArgs,
				MaxTurns: defaultMaxTurns, MaxCost: defaultMaxCost,
				Jobs: 1, PerModel: defaultPerModel, Verbose: true,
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
		{"negative jobs", []string{"-j", "-1"}},
		{"zero per model", []string{"--per-model", "0"}},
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
	// The results file is named when the run starts and when it ends.
	if n := strings.Count(table, path); n != 2 {
		t.Errorf("stderr names the results file %d times, want 2:\n%s", n, table)
	}
}

// TestRunPrintsProgress checks the two progress lines stderr gets per run — a
// start line and the result line — under the label of the run, and that stdout
// stays a clean JSONL stream.
func TestRunPrintsProgress(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	writeScenario(t, root, "one")
	writeScenario(t, root, "two")

	var stdout, stderr bytes.Buffer
	code := run([]string{"--tasks", root, "--torno", fakeTorno(t), "--models", "a,b", "--jsonl", "-"},
		&stdout, &stderr)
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

	// Every run reports a start line and a result line under its own label.
	// Runs are in flight together, so the lines of two runs interleave: the
	// labels, not the order, keep them readable.
	want := map[string]string{
		"[1/4] one a": "[1/4] one a: pass 2 turns $0.0010 ",
		"[2/4] one b": "[2/4] one b: pass 2 turns $0.0010 ",
		"[3/4] two a": "[3/4] two a: pass 2 turns $0.0010 ",
		"[4/4] two b": "[4/4] two b: pass 2 turns $0.0010 ",
	}
	started := map[string]bool{}
	result := map[string]string{}
	for _, line := range reportLines(stderr.String()) {
		if !strings.HasPrefix(line, "[") {
			continue
		}
		i := strings.Index(line, ": ")
		if i < 0 {
			t.Fatalf("progress line %q has no separator", line)
		}
		label := line[:i]
		if strings.HasSuffix(line, ": running...") {
			started[label] = true
			continue
		}
		result[label] = line
	}
	if len(started) != len(want) || len(result) != len(want) {
		t.Fatalf("start and result labels = %d and %d, want %d each:\n%s",
			len(started), len(result), len(want), stderr.String())
	}
	for label, prefix := range want {
		if !started[label] {
			t.Errorf("no start line for %s", label)
		}
		got, ok := result[label]
		if !ok {
			t.Errorf("no result line for %s", label)
			continue
		}
		if !strings.HasPrefix(got, prefix) || !strings.HasSuffix(got, " in=10 out=5 cached=0") {
			t.Errorf("result line = %q, want %q... in=10 out=5 cached=0", got, prefix)
		}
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
	code := run([]string{"--tasks", root, "--torno", fakeTorno(t), "--models", "a", "--jsonl", "-"},
		&stdout, &stderr)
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

	// The result line carries the failure and the first line of the reason.
	line := ""
	for _, l := range reportLines(stderr.String()) {
		if strings.HasPrefix(l, "[1/1] one a: fail") {
			line = l
		}
	}
	if want := "[1/1] one a: fail 2 turns $0.0010 "; !strings.HasPrefix(line, want) {
		t.Errorf("progress line = %q, want it to start with %q", line, want)
	}
	if !strings.Contains(line, "verify.sh") {
		t.Errorf("progress line = %q, want the first line of the reason", line)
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

	code := run([]string{"--tasks", root, "--torno", fakeTorno(t), "--models", "a", "--jsonl", "-"},
		io.Discard, io.Discard)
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

// TestDefaultJSONLPath checks the results file of a run that was not given
// --jsonl, and that its directory is created before the file is written.
func TestDefaultJSONLPath(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	want := filepath.Join(home, "torno-results", "eval-20260304-050607.jsonl")

	tests := []struct {
		name string
		flag string
		want string
	}{
		{"default", "", want},
		{"stdout", "-", ""},
		{"explicit path", "r.jsonl", "r.jsonl"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := reportPath(tt.flag, now)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("reportPath(%q) = %q, want %q", tt.flag, got, tt.want)
			}
		})
	}

	out, closeOut, err := reportWriter(want, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(out, "{}\n"); err != nil {
		t.Fatal(err)
	}
	if err := closeOut(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(want); err != nil {
		t.Errorf("results file: %v", err)
	}
}

// TestNoColorWhenNotTTY checks that colors are off unless the writer is a
// terminal and NO_COLOR is unset.
func TestNoColorWhenNotTTY(t *testing.T) {
	var buf bytes.Buffer
	if isTTY(&buf) {
		t.Error("isTTY(buffer) = true, want false")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if isTTY(w) {
		t.Error("isTTY(pipe) = true, want false")
	}
	if useColor(&buf) {
		t.Error("useColor(buffer) = true, want false")
	}

	t.Setenv("NO_COLOR", "1")
	if useColor(&buf) {
		t.Error("useColor with NO_COLOR set = true, want false")
	}
}

// TestVerbosePrefix checks that a forwarded stderr line carries the label of
// the run it came from.
func TestVerbosePrefix(t *testing.T) {
	var buf bytes.Buffer
	forward := prefixed(&buf, verbosePrefix(2, 5, "dedupe-slice", "coder"))
	forward("first line")
	forward("second line")
	want := "[2/5 dedupe-slice coder] first line\n[2/5 dedupe-slice coder] second line\n"
	if got := buf.String(); got != want {
		t.Errorf("forwarded = %q, want %q", got, want)
	}

	t.Run("default model", func(t *testing.T) {
		if got, want := verbosePrefix(1, 1, "one", ""), "[1/1 one default]"; got != want {
			t.Errorf("verbosePrefix = %q, want %q", got, want)
		}
	})
}

// TestHeartbeat checks that a run that is still going reports its elapsed time
// and that stop ends the goroutine.
func TestHeartbeat(t *testing.T) {
	var buf bytes.Buffer
	stop := heartbeat(&buf, "[1/1] one a", time.Now(), time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	stop()
	if got := buf.String(); !strings.Contains(got, "[1/1] one a: still running (") {
		t.Errorf("heartbeat = %q, want a still-running line", got)
	}
}

// TestParallelRespectsPerModelLimit checks that -j and --per-model bound the
// runs in flight: one run per model by default, and no more than --per-model
// runs of the same model ever overlap.
func TestParallelRespectsPerModelLimit(t *testing.T) {
	requireTools(t)
	bin := fakeTornoTimed(t)
	root := t.TempDir()
	writeScenario(t, root, "one")
	writeScenario(t, root, "two")

	t.Run("one run per model", func(t *testing.T) {
		log := filepath.Join(t.TempDir(), "runs.log")
		t.Setenv("FAKE_TORNO_LOG", log)

		var stderr bytes.Buffer
		code := run([]string{
			"--tasks", root, "--torno", bin, "--models", "a,b",
			"--per-model", "1", "--jsonl", "-",
		}, io.Discard, &stderr)
		if code != 0 {
			t.Fatalf("run = %d, want 0; stderr: %s", code, stderr.String())
		}

		overall, perModel := inFlight(t, log)
		if perModel["a"] != 1 || perModel["b"] != 1 {
			t.Errorf("runs in flight per model = %v, want 1 for each", perModel)
		}
		// -j defaults to the number of models, so a and b run side by side.
		if overall != 2 {
			t.Errorf("runs in flight = %d, want 2 (one per model)", overall)
		}
	})

	t.Run("one run in total", func(t *testing.T) {
		log := filepath.Join(t.TempDir(), "runs.log")
		t.Setenv("FAKE_TORNO_LOG", log)

		code := run([]string{
			"--tasks", root, "--torno", bin, "--models", "a,b",
			"-j", "1", "--jsonl", "-",
		}, io.Discard, io.Discard)
		if code != 0 {
			t.Fatalf("run = %d, want 0", code)
		}

		overall, perModel := inFlight(t, log)
		if overall != 1 {
			t.Errorf("runs in flight = %d, want 1 (-j 1)", overall)
		}
		if perModel["a"] != 1 || perModel["b"] != 1 {
			t.Errorf("runs in flight per model = %v, want 1 for each", perModel)
		}
	})

	t.Run("two runs of the same model", func(t *testing.T) {
		log := filepath.Join(t.TempDir(), "runs.log")
		t.Setenv("FAKE_TORNO_LOG", log)

		code := run([]string{
			"--tasks", root, "--torno", bin, "--models", "a",
			"-j", "2", "--per-model", "2", "--jsonl", "-",
		}, io.Discard, io.Discard)
		if code != 0 {
			t.Fatalf("run = %d, want 0", code)
		}

		// --per-model raises the cap the default of one run per model sets,
		// so the two runs of the slow model a go together.
		if got := maxOpenRuns(t, log); got != 2 {
			t.Errorf("runs of the model in flight = %d, want 2 (--per-model 2)", got)
		}
	})
}

// TestParallelResultsComplete checks that a parallel run reports every
// scenario and model exactly once, with the table totals of a sequential run.
func TestParallelResultsComplete(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	for _, name := range []string{"one", "two", "three"} {
		writeScenario(t, root, name)
	}
	log := filepath.Join(t.TempDir(), "runs.log")
	t.Setenv("FAKE_TORNO_LOG", log)
	path := filepath.Join(t.TempDir(), "results.jsonl")

	var stderr bytes.Buffer
	code := run([]string{
		"--tasks", root, "--torno", fakeTornoTimed(t), "--models", "a,b",
		"-j", "4", "--jsonl", path,
	}, io.Discard, &stderr)
	if code != 0 {
		t.Fatalf("run = %d, want 0; stderr: %s", code, stderr.String())
	}

	lines := readLines(t, path)
	if len(lines) != 6 {
		t.Fatalf("the report has %d lines, want 6:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	seen := map[string]bool{}
	for i, line := range lines {
		var got struct {
			Scenario string `json:"scenario"`
			Model    string `json:"model"`
			Pass     bool   `json:"pass"`
		}
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatalf("line %d: %v", i, err)
		}
		if !got.Pass {
			t.Errorf("line %d (%s/%s) is not a pass", i, got.Scenario, got.Model)
		}
		key := got.Scenario + "/" + got.Model
		if seen[key] {
			t.Errorf("line %d repeats %s", i, key)
		}
		seen[key] = true
	}
	for _, sc := range []string{"one", "two", "three"} {
		for _, model := range []string{"a", "b"} {
			if key := sc + "/" + model; !seen[key] {
				t.Errorf("the report has no line for %s", key)
			}
		}
	}

	// Every run reports a start line and a result line under its own label,
	// whatever order the runs finish in.
	count := map[int]int{}
	labels := map[int]bool{}
	for _, line := range reportLines(stderr.String()) {
		start := strings.HasSuffix(line, ": running...")
		if !start && !strings.Contains(line, ": pass ") && !strings.Contains(line, ": fail ") {
			continue
		}
		var i, total int
		if _, err := fmt.Sscanf(line, "[%d/%d]", &i, &total); err != nil {
			t.Errorf("progress line %q has no label: %v", line, err)
			continue
		}
		count[i]++
		if total != 6 {
			t.Errorf("label %q names %d runs, want 6", line, total)
		}
		if start {
			labels[i] = true
		}
	}
	for i := 1; i <= 6; i++ {
		if count[i] != 2 || !labels[i] {
			t.Errorf("run %d has %d progress lines (start line: %v), want 2 and true:\n%s",
				i, count[i], labels[i], stderr.String())
		}
	}

	// The summary table has a row per model with the totals of the six runs.
	rows := map[string][]string{}
	for _, line := range reportLines(stderr.String()) {
		f := strings.Fields(line)
		if len(f) == 6 && (f[0] == "a" || f[0] == "b") {
			rows[f[0]] = f
		}
	}
	for _, model := range []string{"a", "b"} {
		f, ok := rows[model]
		if !ok {
			t.Errorf("the table has no row for %s:\n%s", model, stderr.String())
			continue
		}
		if f[1] != "3" || f[2] != "3" {
			t.Errorf("table row %s = %q, want 3 runs and 3 passes", model, f)
		}
	}
}

// TestParallelDeterministicReport checks that the JSONL report and the summary
// table keep the queue order — scenario, then model — even when the runs finish
// in another order. A run of model a is held until a run of model b has ended,
// so the finish order is forced to differ from the queue order instead of being
// left to the wall clock.
func TestParallelDeterministicReport(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	writeScenario(t, root, "one")
	writeScenario(t, root, "two")
	log := filepath.Join(t.TempDir(), "runs.log")
	t.Setenv("FAKE_TORNO_LOG", log)
	// Only a finished b run creates the release file, so every a run ends
	// after at least one b run.
	t.Setenv("FAKE_TORNO_RELEASE", filepath.Join(t.TempDir(), "release"))
	path := filepath.Join(t.TempDir(), "results.jsonl")

	var stderr bytes.Buffer
	code := run([]string{
		"--tasks", root, "--torno", fakeTornoBlocked(t), "--models", "a,b",
		"-j", "4", "--jsonl", path,
	}, io.Discard, &stderr)
	if code != 0 {
		t.Fatalf("run = %d, want 0; stderr: %s", code, stderr.String())
	}

	// Every a run was released by a b run, so the runs cannot have finished in
	// queue order: the report order below is not the finish order.
	for _, line := range readLines(t, log) {
		if f := strings.Fields(line); len(f) > 0 && f[0] == "unreleased" {
			t.Fatalf("model a was not released by a finished b run: %s", line)
		}
	}

	lines := readLines(t, path)
	want := []struct{ scenario, model string }{
		{"one", "a"}, {"one", "b"}, {"two", "a"}, {"two", "b"},
	}
	if len(lines) != len(want) {
		t.Fatalf("the report has %d lines, want %d", len(lines), len(want))
	}
	for i, w := range want {
		var got struct {
			Scenario string `json:"scenario"`
			Model    string `json:"model"`
		}
		if err := json.Unmarshal([]byte(lines[i]), &got); err != nil {
			t.Fatalf("line %d: %v", i, err)
		}
		if got.Scenario != w.scenario || got.Model != w.model {
			t.Errorf("line %d = %s/%s, want %s/%s", i, got.Scenario, got.Model, w.scenario, w.model)
		}
	}

	var models []string
	for _, line := range reportLines(stderr.String()) {
		if f := strings.Fields(line); len(f) == 6 && (f[0] == "a" || f[0] == "b") {
			models = append(models, f[0])
		}
	}
	if !reflect.DeepEqual(models, []string{"a", "b"}) {
		t.Errorf("table rows = %v, want the queue order [a b]", models)
	}
}

// span is the part of a run of fakeTornoTimed between its start and its end.
type span struct{ start, end int64 }

// inFlight parses the start and end log of fakeTornoTimed and returns the
// largest number of runs that were going at once, overall and per model.
func inFlight(t *testing.T, log string) (overall int, perModel map[string]int) {
	t.Helper()
	byModel := map[string][]span{}
	open := map[string]int64{}
	for _, line := range readLines(t, log) {
		f := strings.Fields(line)
		if len(f) != 3 {
			t.Fatalf("log line %q, want \"start|end model timestamp\"", line)
		}
		kind, model, ts := f[0], f[1], f[2]
		n, err := strconv.ParseInt(ts, 10, 64)
		if err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		switch kind {
		case "start":
			open[model] = n
		case "end":
			start, ok := open[model]
			if !ok {
				t.Fatalf("end of %s without a start", model)
			}
			delete(open, model)
			byModel[model] = append(byModel[model], span{start, n})
		default:
			t.Fatalf("log line %q, want start or end", line)
		}
	}
	if len(open) > 0 {
		t.Fatalf("runs still open at the end of the log: %v", open)
	}

	perModel = make(map[string]int, len(byModel))
	var all []span
	for model, spans := range byModel {
		perModel[model] = maxOverlap(spans)
		all = append(all, spans...)
	}
	return maxOverlap(all), perModel
}

// maxOpenRuns is the largest number of runs that were open at the same time in
// the log of a fakeTornoTimed run of a single model, in log order.
func maxOpenRuns(t *testing.T, log string) int {
	t.Helper()
	open, best := 0, 0
	for _, line := range readLines(t, log) {
		f := strings.Fields(line)
		if len(f) != 3 {
			t.Fatalf("log line %q, want \"start|end model timestamp\"", line)
		}
		switch f[0] {
		case "start":
			open++
			best = max(best, open)
		case "end":
			open--
		default:
			t.Fatalf("log line %q, want start or end", line)
		}
	}
	if open != 0 {
		t.Fatalf("%d runs still open at the end of the log", open)
	}
	return best
}

// maxOverlap is the largest number of spans that were open at the same time.
// A start and an end at the same instant do not count as an overlap.
func maxOverlap(spans []span) int {
	events := make([][2]int64, 0, 2*len(spans))
	for _, s := range spans {
		events = append(events, [2]int64{s.start, 1}, [2]int64{s.end, -1})
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i][0] != events[j][0] {
			return events[i][0] < events[j][0]
		}
		return events[i][1] < events[j][1]
	})
	cur, best := 0, 0
	for _, e := range events {
		cur += int(e[1])
		best = max(best, cur)
	}
	return best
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

// fakeTornoTimed writes an executable torno stub that appends "<kind> <model>
// <nanoseconds>" lines for the start and the end of every invocation to the
// file named by FAKE_TORNO_LOG, sleeps for the dwell of the model — "a" is
// slow, everything else fast — and prints one successful stream-json result
// line. Two runs of the same model can only overlap if the harness lets them.
func fakeTornoTimed(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "torno")
	writeFile(t, path, `#!/usr/bin/env bash
set -euo pipefail
model=default
while [[ $# -gt 0 ]]; do
  case "$1" in
    --model) model="${2:-}"; shift 2;;
    *) shift;;
  esac
done
case "${model}" in
  a) dwell=0.20;;
  *) dwell=0.05;;
esac
printf 'start %s %s\n' "${model}" "$(date +%s%N)" >> "${FAKE_TORNO_LOG}"
sleep "${dwell}"
printf 'end %s %s\n' "${model}" "$(date +%s%N)" >> "${FAKE_TORNO_LOG}"
cat <<'JSON'
`+resultStream+"\nJSON\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// fakeTornoBlocked writes an executable torno stub that appends "start|end
// <model> <nanoseconds>" lines to the file named by FAKE_TORNO_LOG and prints
// one successful stream-json result line. A run of model a does not end until a
// run of model b has ended and created the file named by FAKE_TORNO_RELEASE, so
// the runs of model a cannot finish in queue order. An a run that was never
// released logs an "unreleased" line and ends anyway, so a harness that never
// runs b fails the test instead of hanging it.
func fakeTornoBlocked(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "torno")
	writeFile(t, path, `#!/usr/bin/env bash
set -euo pipefail
model=default
while [[ $# -gt 0 ]]; do
  case "$1" in
    --model) model="${2:-}"; shift 2;;
    *) shift;;
  esac
done
printf 'start %s %s\n' "${model}" "$(date +%s%N)" >> "${FAKE_TORNO_LOG}"
if [[ "${model}" == "a" ]]; then
  # A run of model a ends only after a run of model b did.
  released=
  for ((i = 0; i < 1000; i++)); do
    if [[ -e "${FAKE_TORNO_RELEASE}" ]]; then
      released=yes
      break
    fi
    sleep 0.01
  done
  if [[ -z "${released}" ]]; then
    printf 'unreleased %s %s\n' "${model}" "$(date +%s%N)" >> "${FAKE_TORNO_LOG}"
  fi
else
  sleep 0.05
  : > "${FAKE_TORNO_RELEASE}"
fi
printf 'end %s %s\n' "${model}" "$(date +%s%N)" >> "${FAKE_TORNO_LOG}"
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

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/eval"
	"github.com/edunavata/torno/internal/llm"
)

// resultStream is the canned stream-json of a successful run, as
// torno -p --output-format stream-json writes it.
const resultStream = `{"type":"result","subtype":"success","is_error":false,` +
	`"num_turns":2,"num_compactions":0,"total_cost_usd":0.001,` +
	`"usage":{"input_tokens":10,"output_tokens":5,"cost_usd":0.001},` +
	`"model":"m","session_path":"/tmp/s.jsonl"}`

// metricsStream is the result line of a run that reported the run metrics of
// the result object (T196).
const metricsStream = `{"type":"result","subtype":"success","is_error":false,` +
	`"num_turns":2,"num_compactions":0,"total_cost_usd":0.001,` +
	`"usage":{"input_tokens":10,"output_tokens":5,"cost_usd":0.001},` +
	`"model":"m","session_path":"/tmp/s.jsonl",` +
	`"model_ms":3800,"tool_ms":410,"num_tool_calls":4,"num_tool_errors":1,` +
	`"num_retries":1,"model_fallback":"backup-free","budget_note":true}`

// fakeTornoVersion is the one line every torno stub prints for --version, so a
// test can check the version the banner and the JSONL rows carry (D-037).
const fakeTornoVersion = "torno test (0000000)"

func TestParseDefaults(t *testing.T) {
	opt, err := parse(nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := options{
		Tasks: defaultTasks, Tier: TierAll, TornoArgs: defaultTornoArgs,
		MaxTurns: defaultMaxTurns, MaxCost: defaultMaxCost, Reps: defaultReps,
		Jobs: 1, PerModel: defaultPerModel,
	}
	if !reflect.DeepEqual(opt, want) {
		t.Errorf("parse(nil) = %+v, want %+v", opt, want)
	}
}

// TestHelp checks that -h prints the hand-written help to stdout and exits 0,
// that it documents every flag with the double-dash spelling of torno and the
// defaults a run uses, and that both help spellings agree.
func TestHelp(t *testing.T) {
	var out string
	for _, arg := range []string{"-h", "--help"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{arg}, &stdout, &stderr); code != 0 {
			t.Fatalf("run(%s) = %d, want 0", arg, code)
		}
		if stderr.Len() != 0 {
			t.Errorf("run(%s) wrote to stderr: %q", arg, stderr.String())
		}
		if out != "" && stdout.String() != out {
			t.Errorf("run(%s) help differs from the other spelling", arg)
		}
		out = stdout.String()
	}
	for _, want := range []string{
		"usage:", "--tasks DIR", "--tier NAME", "--models LIST", "--torno PATH", "--torno-arg ARG",
		"--max-turns N", "--max-cost USD", "--timeout DURATION", "-j N", "--per-model N",
		"--reps K", "--seed N", "--arm NAME",
		"--jsonl FILE", "-v, --verbose", "-V, --version", "-h, --help",
		"Exit codes:", "64   usage error", "(default: 30)", "(default: 1)", "(default: eval/tasks/dev)",
		"(default: all)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("help lacks %q:\n%s", want, out)
		}
	}
	for _, arg := range defaultTornoArgs {
		if !strings.Contains(out, arg) {
			t.Errorf("help lacks the default torno argument %q", arg)
		}
	}
	if strings.Contains(out, "\n  -j int") || strings.Contains(out, "\t") {
		t.Errorf("help looks like the flag package output:\n%s", out)
	}
}

// TestVersion checks that --version and -V print one line to stdout and exit 0.
func TestVersion(t *testing.T) {
	for _, arg := range []string{"--version", "-V"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{arg}, &stdout, &stderr); code != 0 {
			t.Fatalf("run(%s) = %d, want 0", arg, code)
		}
		got := stdout.String()
		if !strings.HasPrefix(got, "torno-eval ") || strings.Count(got, "\n") != 1 || stderr.Len() != 0 {
			t.Errorf("run(%s): stdout = %q, stderr = %q, want one 'torno-eval ...' line", arg, got, stderr.String())
		}
	}
}

// TestUsageErrors checks that a bad command line exits 64 like torno, with one
// error line and the hint to -h on stderr and nothing on stdout.
func TestUsageErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"unknown flag", []string{"--nope"}, "torno-eval: unknown flag: --nope\n"},
		{"missing value", []string{"--tasks"}, "torno-eval: flag needs a value: --tasks\n"},
		{"unexpected argument", []string{"extra"}, `torno-eval: unexpected argument "extra"` + "\n"},
		{"negative max cost", []string{"--max-cost", "-1"}, "torno-eval: invalid --max-cost -1: must be >= 0\n"},
		{"zero per model", []string{"--per-model", "0"}, "torno-eval: invalid --per-model 0: must be >= 1\n"},
		{"bad number", []string{"-j", "x"}, "torno-eval: invalid value"},
		{"bad tier", []string{"--tier", "fast"}, "torno-eval: invalid --tier \"fast\": must be smoke, discriminating, all\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(tt.args, &stdout, &stderr); code != 64 {
				t.Errorf("run(%q) = %d, want 64", tt.args, code)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want it empty", stdout.String())
			}
			if !strings.HasPrefix(stderr.String(), tt.want) ||
				!strings.HasSuffix(stderr.String(), "run 'torno-eval -h' for usage\n") {
				t.Errorf("stderr = %q, want it to start with %q and end with the hint", stderr.String(), tt.want)
			}
		})
	}
}

// TestMissingTorno checks that a torno binary that cannot be found is one setup
// error (exit 1) that creates no report, not one failed run per scenario.
func TestMissingTorno(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	writeScenario(t, root, "one")
	path := filepath.Join(t.TempDir(), "results.jsonl")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--tasks", root, "--torno", filepath.Join(t.TempDir(), "nope"), "--jsonl", path},
		&stdout, &stderr)
	if code != 1 {
		t.Errorf("run = %d, want 1", code)
	}
	if !strings.HasPrefix(stderr.String(), "torno-eval: torno binary: ") {
		t.Errorf("stderr = %q, want a torno binary error", stderr.String())
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("a report file was created for a run that could not start")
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
				Models: []string{"a", "b"}, Tasks: defaultTasks, Tier: TierAll, TornoArgs: defaultTornoArgs,
				MaxTurns: defaultMaxTurns, MaxCost: defaultMaxCost, Reps: defaultReps,
				Jobs: 2, PerModel: defaultPerModel,
			},
		},
		{
			"empty model entries",
			[]string{"--models", "a,,b"},
			options{
				Models: []string{"a", "b"}, Tasks: defaultTasks, Tier: TierAll, TornoArgs: defaultTornoArgs,
				MaxTurns: defaultMaxTurns, MaxCost: defaultMaxCost, Reps: defaultReps,
				Jobs: 2, PerModel: defaultPerModel,
			},
		},
		{
			"tier",
			[]string{"--tier", TierSmoke},
			options{
				Tasks: defaultTasks, Tier: TierSmoke, TornoArgs: defaultTornoArgs,
				MaxTurns: defaultMaxTurns, MaxCost: defaultMaxCost, Reps: defaultReps,
				Jobs: 1, PerModel: defaultPerModel,
			},
		},
		{
			"every flag",
			[]string{
				"--models", "m", "--tasks", "t", "--tier", TierDiscriminating, "--torno", "/bin/torno",
				"--max-turns", "5", "--max-cost", "0.25", "--jsonl", "r.jsonl", "--timeout", "90s",
				"--reps", "3", "--seed", "42", "--arm", "cheap",
				"-j", "4", "--per-model", "2",
				"--torno-arg", "--permission-mode", "--torno-arg", "plan", "-v",
			},
			options{
				Models: []string{"m"}, Tasks: "t", Tier: TierDiscriminating, Torno: "/bin/torno",
				TornoArgs: []string{"--permission-mode", "plan"},
				MaxTurns:  5, MaxCost: 0.25, Reps: 3, Seed: 42, Arm: "cheap",
				Jobs: 4, PerModel: 2,
				JSONL: "r.jsonl", Timeout: 90 * time.Second, Verbose: true,
			},
		},
		{
			"long verbose",
			[]string{"--verbose"},
			options{
				Tasks: defaultTasks, Tier: TierAll, TornoArgs: defaultTornoArgs,
				MaxTurns: defaultMaxTurns, MaxCost: defaultMaxCost, Reps: defaultReps,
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
		{"zero reps", []string{"--reps", "0"}},
		{"negative seed", []string{"--seed", "-1"}},
		{"negative timeout", []string{"--timeout", "-1s"}},
		{"negative jobs", []string{"-j", "-1"}},
		{"zero per model", []string{"--per-model", "0"}},
		{"empty tasks", []string{"--tasks", ""}},
		{"invalid tier", []string{"--tier", "fast"}},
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

// TestFilterTier checks the tiers applied to the scenarios of a root: smoke is
// the list eval/tasks marks, discriminating is every other scenario — one of a
// custom root is not in the smoke list — and all keeps them all (R5).
func TestFilterTier(t *testing.T) {
	scs := []eval.Scenario{
		{Name: "exercism-say"},
		{Name: "cron-next"},
		{Name: "stdin-prompt"},
		{Name: "custom"},
	}
	tests := []struct {
		tier string
		want []string
	}{
		{TierAll, []string{"exercism-say", "cron-next", "stdin-prompt", "custom"}},
		{TierSmoke, []string{"exercism-say", "stdin-prompt"}},
		{TierDiscriminating, []string{"cron-next", "custom"}},
	}
	for _, tt := range tests {
		t.Run(tt.tier, func(t *testing.T) {
			var names []string
			for _, sc := range filterTier(scs, tt.tier) {
				names = append(names, sc.Name)
			}
			if !reflect.DeepEqual(names, tt.want) {
				t.Errorf("filterTier(%s) = %q, want %q", tt.tier, names, tt.want)
			}
		})
	}
}

// TestRunTier checks that --tier applies to the scenarios found under --tasks:
// a run of one tier runs its scenarios only, and a root that holds no scenario
// of the tier is one setup error.
func TestRunTier(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	writeScenario(t, root, "exercism-say")
	writeScenario(t, root, "cron-next")

	tests := []struct {
		name string
		tier string
		want string
	}{
		{"smoke", TierSmoke, `"scenario":"exercism-say"`},
		{"discriminating", TierDiscriminating, `"scenario":"cron-next"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run([]string{"--tasks", root, "--torno", fakeTorno(t), "--models", "a",
				"--tier", tt.tier, "--jsonl", "-"}, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("run = %d, want 0; stderr: %s", code, stderr.String())
			}
			lines := reportLines(stdout.String())
			if len(lines) != 1 || !strings.Contains(lines[0], tt.want) {
				t.Errorf("%s run = %q, want one row holding %s", tt.tier, lines, tt.want)
			}
		})
	}

	t.Run("empty tier", func(t *testing.T) {
		root := t.TempDir()
		writeScenario(t, root, "cron-next")
		var stdout, stderr bytes.Buffer
		code := run([]string{"--tasks", root, "--torno", fakeTorno(t), "--models", "a",
			"--tier", TierSmoke, "--jsonl", "-"}, &stdout, &stderr)
		if code != 1 {
			t.Errorf("run = %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), "no smoke scenarios under ") {
			t.Errorf("stderr = %q, want a no smoke scenarios error", stderr.String())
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
	// The rows are in queue order, which the seed shuffles: the report of a
	// batch is not ordered by scenario. Every (scenario, model) pair is there
	// exactly once.
	want := map[string]bool{"one/a": false, "one/b": false, "two/a": false, "two/b": false}
	for i, line := range lines {
		var got struct {
			Scenario string `json:"scenario"`
			Model    string `json:"model"`
			Pass     bool   `json:"pass"`
			Turns    int    `json:"turns"`
		}
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatalf("line %d: %v", i, err)
		}
		if !got.Pass || got.Turns != 2 {
			t.Errorf("line %d = %+v, want a pass with 2 turns", i, got)
		}
		key := got.Scenario + "/" + got.Model
		if _, ok := want[key]; !ok || want[key] {
			t.Errorf("line %d = %s, want each scenario and model exactly once", i, key)
		}
		want[key] = true
	}

	table := stderr.String()
	if !strings.Contains(table, "MODEL") || !strings.Contains(table, "total cost: $0.0040") {
		t.Errorf("summary table = %q, want a row per model", table)
	}
	// The results file is named when the run starts and when it ends.
	if n := strings.Count(table, path); n != 2 {
		t.Errorf("stderr names the results file %d times, want 2:\n%s", n, table)
	}
}

// TestRunReps checks that --reps K runs every (scenario, model) K times with a
// 1-based rep index, that the batch seed reaches every row and that the rows
// follow the shuffled queue (R2).
func TestRunReps(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	writeScenario(t, root, "one")
	writeScenario(t, root, "two")

	var stdout, stderr bytes.Buffer
	code := run([]string{
		"--tasks", root, "--torno", fakeTorno(t), "--models", "a,b",
		"--reps", "3", "--seed", "11", "--jsonl", "-",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run = %d, want 0; stderr: %s", code, stderr.String())
	}

	lines := reportLines(stdout.String())
	if len(lines) != 12 {
		t.Fatalf("the report has %d rows, want 12 (2 scenarios x 2 models x 3 reps)", len(lines))
	}
	scs, err := scenarios(root)
	if err != nil {
		t.Fatal(err)
	}
	queue := buildQueue(scs, []string{"a", "b"}, 3, 11)
	seen := map[string]bool{}
	for i, line := range lines {
		var got struct {
			Scenario string `json:"scenario"`
			Model    string `json:"model"`
			Rep      int    `json:"rep"`
			Seed     int64  `json:"seed"`
		}
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatalf("row %d: %v", i, err)
		}
		w := queue[i]
		if got.Scenario != w.scenario.Name || got.Model != w.model || got.Rep != w.rep {
			t.Errorf("row %d = %s/%s rep %d, want %s/%s rep %d",
				i, got.Scenario, got.Model, got.Rep, w.scenario.Name, w.model, w.rep)
		}
		if got.Seed != 11 {
			t.Errorf("row %d seed = %d, want 11", i, got.Seed)
		}
		seen[fmt.Sprintf("%s/%s/%d", got.Scenario, got.Model, got.Rep)] = true
	}
	if len(seen) != 12 {
		t.Errorf("the report has %d distinct (scenario, model, rep) rows, want 12", len(seen))
	}
	if got := firstLine(stderr.String()); !strings.Contains(got, "2 scenarios x 2 models x 3 reps = 12 runs") {
		t.Errorf("start line = %q, want the repetitions it ran", got)
	}
}

// TestRunRowMetrics checks that the run metrics of the result line (T196)
// reach the JSONL row, and stay zero values on a run that reported none.
func TestRunRowMetrics(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	writeScenario(t, root, "one")

	for _, tt := range []struct {
		name   string
		stream string
		want   map[string]any
	}{
		{"reported", metricsStream, map[string]any{
			"model_ms": float64(3800), "tool_ms": float64(410), "num_tool_calls": float64(4),
			"num_tool_errors": float64(1), "num_retries": float64(1),
			"model_fallback": "backup-free", "budget_note": true,
		}},
		{"not reported", resultStream, map[string]any{
			"model_ms": float64(0), "tool_ms": float64(0), "num_tool_calls": float64(0),
			"num_tool_errors": float64(0), "num_retries": float64(0),
			"model_fallback": "", "budget_note": false,
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			bin := fakeTornoStream(t, tt.stream)
			code := run([]string{"--tasks", root, "--torno", bin, "--models", "a", "--jsonl", "-"},
				&stdout, &stderr)
			if code != 0 {
				t.Fatalf("run = %d, want 0; stderr: %s", code, stderr.String())
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(strings.TrimSpace(stdout.String())), &got); err != nil {
				t.Fatal(err)
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Errorf("%s = %v, want %v", k, got[k], v)
				}
			}
		})
	}
}

// fakeTornoStream writes an executable torno stub that prints stream as its
// stream-json output, and returns its path.
func fakeTornoStream(t *testing.T, stream string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "torno")
	writeFile(t, path, `#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "--version" ]]; then printf '%s\n' "`+fakeTornoVersion+`"; exit 0; fi
cat <<'JSON'
`+stream+"\nJSON\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestRunRowLabels checks the arm label and the batch seed of a row: --arm
// reaches every row, a batch without one carries "", and the seed printed on
// stderr is the one stored in the row (R1, R2).
func TestRunRowLabels(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	writeScenario(t, root, "one")

	for _, tt := range []struct {
		name string
		args []string
		arm  string
	}{
		{"with arm", []string{"--arm", "cheap"}, "cheap"},
		{"without arm", nil, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{
				"--tasks", root, "--torno", fakeTorno(t), "--models", "a",
				"--seed", "5", "--jsonl", "-",
			}, tt.args...)
			if code := run(args, &stdout, &stderr); code != 0 {
				t.Fatalf("run = %d, want 0; stderr: %s", code, stderr.String())
			}

			var got struct {
				Arm  string `json:"arm"`
				Rep  int    `json:"rep"`
				Seed int64  `json:"seed"`
			}
			if err := json.Unmarshal([]byte(strings.TrimSpace(stdout.String())), &got); err != nil {
				t.Fatal(err)
			}
			if got.Arm != tt.arm || got.Rep != 1 || got.Seed != 5 {
				t.Errorf("arm/rep/seed = %q/%d/%d, want %q/1/5", got.Arm, got.Rep, got.Seed, tt.arm)
			}
			if want := orderLine(5); !strings.Contains(stderr.String(), want) {
				t.Errorf("stderr =\n%s\nwant the line %q", stderr.String(), want)
			}
		})
	}
}

// TestRunSeedOrder checks that the seed of the batch is printed on stderr and
// stored in every row, that a fixed seed reproduces the order of the report and
// that two seeds give different orders (R2).
func TestRunSeedOrder(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	for _, name := range []string{"one", "two", "three"} {
		writeScenario(t, root, name)
	}

	// runOne runs one batch and returns the order of the rows as
	// "scenario/model" and the seed its rows carry.
	runBatch := func(t *testing.T, args ...string) ([]string, int64) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		base := []string{"--tasks", root, "--torno", fakeTorno(t), "--models", "a,b", "--jsonl", "-"}
		if code := run(append(base, args...), &stdout, &stderr); code != 0 {
			t.Fatalf("run = %d, want 0; stderr: %s", code, stderr.String())
		}

		var printed, again int64
		found := false
		for _, line := range reportLines(stderr.String()) {
			if _, err := fmt.Sscanf(line,
				"torno-eval: order seed %d (rerun with --seed %d)", &printed, &again); err == nil {
				found = true
				if printed != again {
					t.Errorf("seed line %q does not name the seed twice", line)
				}
			}
		}
		if !found {
			t.Fatalf("stderr has no seed line:\n%s", stderr.String())
		}

		var order []string
		for i, line := range reportLines(stdout.String()) {
			var row struct {
				Scenario string `json:"scenario"`
				Model    string `json:"model"`
				Seed     int64  `json:"seed"`
			}
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				t.Fatalf("row %d: %v", i, err)
			}
			if row.Seed != printed {
				t.Errorf("row %d seed = %d, want the printed %d", i, row.Seed, printed)
			}
			order = append(order, row.Scenario+"/"+row.Model)
		}
		return order, printed
	}

	first, seed := runBatch(t, "--seed", "1")
	again, _ := runBatch(t, "--seed", "1")
	other, _ := runBatch(t, "--seed", "2")
	def, defSeed := runBatch(t)

	if seed != 1 {
		t.Errorf("--seed 1 printed the seed %d", seed)
	}
	if !slices.Equal(first, again) {
		t.Errorf("the same seed gave two orders: %v and %v", first, again)
	}
	if slices.Equal(first, other) {
		t.Errorf("seeds 1 and 2 gave the same order: %v", first)
	}
	if defSeed == 0 {
		t.Error("a batch without --seed stored no seed")
	}
	if len(def) != len(first) {
		t.Errorf("the default seed ran %d runs, want %d", len(def), len(first))
	}
}

// TestBuildQueue checks the runs of a batch: every (scenario, model, rep)
// triple once, each with its place and its label, and an order that is
// reproducible for a fixed seed, shuffled at all, and different for another
// seed.
func TestBuildQueue(t *testing.T) {
	scs := []eval.Scenario{{Name: "one"}, {Name: "two"}, {Name: "three"}}
	models := []string{"a", "b"}

	queue := buildQueue(scs, models, 3, 1)
	if len(queue) != 18 {
		t.Fatalf("queue = %d runs, want 18 (3 scenarios x 2 models x 3 reps)", len(queue))
	}
	seen := map[string]bool{}
	reps := map[string][]int{}
	for i, j := range queue {
		if j.idx != i+1 {
			t.Errorf("run %d has place %d, want %d", i, j.idx, i+1)
		}
		if want := fmt.Sprintf("[%d/%d] %s %s", i+1, len(queue), j.scenario.Name, j.model); j.label != want {
			t.Errorf("run %d label = %q, want %q", i, j.label, want)
		}
		key := fmt.Sprintf("%s/%s/%d", j.scenario.Name, j.model, j.rep)
		if seen[key] {
			t.Errorf("run %s queued twice", key)
		}
		seen[key] = true
		reps[j.scenario.Name+"/"+j.model] = append(reps[j.scenario.Name+"/"+j.model], j.rep)
	}
	if len(seen) != 18 {
		t.Errorf("the queue has %d distinct runs, want 18", len(seen))
	}
	for cell, got := range reps {
		sort.Ints(got)
		if !reflect.DeepEqual(got, []int{1, 2, 3}) {
			t.Errorf("the repetitions of %s are %v, want [1 2 3]", cell, got)
		}
	}

	if got := buildQueue(scs, models, 3, 1); !reflect.DeepEqual(got, queue) {
		t.Error("the same seed gave another order")
	}
	if got := buildQueue(scs, models, 3, 2); reflect.DeepEqual(got, queue) {
		t.Error("two different seeds gave the same order")
	}

	// The order the queue is built in is the sorted one; at least one of the
	// first seeds must shuffle it, or nothing is randomised at all.
	var sorted []string
	for _, sc := range scs {
		for _, m := range models {
			for rep := 1; rep <= 3; rep++ {
				sorted = append(sorted, fmt.Sprintf("%s/%s/%d", sc.Name, m, rep))
			}
		}
	}
	shuffled := false
	for seed := int64(1); seed <= 5 && !shuffled; seed++ {
		var order []string
		for _, j := range buildQueue(scs, models, 3, seed) {
			order = append(order, fmt.Sprintf("%s/%s/%d", j.scenario.Name, j.model, j.rep))
		}
		shuffled = !slices.Equal(order, sorted)
	}
	if !shuffled {
		t.Error("the queue keeps the sorted order for every seed")
	}
}

// TestRunPrintsProgress checks the golden stderr of a quiet run — a start line,
// one result line per run under its label, the table and the total cost — and
// that stdout stays a clean JSONL stream.
func TestRunPrintsProgress(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	writeScenario(t, root, "one")
	writeScenario(t, root, "two")

	var stdout, stderr bytes.Buffer
	code := run([]string{"--tasks", root, "--torno", fakeTorno(t), "--models", "a,b", "--seed", "7", "--jsonl", "-"},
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

	// Quiet by default: a start line, the seed of the run order, one line per
	// finished run and the summary. Runs are in flight together, so the lines
	// of two runs swap places; the labels keep them readable and the test
	// sorts them. Durations are replaced by T, the wall clock and the seed are
	// not part of the golden output beyond the seed line.
	lines := reportLines(normalizeTimes(stderr.String()))
	if len(lines) != 10 {
		t.Fatalf("stderr has %d lines, want 10:\n%s", len(lines), stderr.String())
	}
	sort.Strings(lines[2:6])
	scs, err := scenarios(root)
	if err != nil {
		t.Fatal(err)
	}
	queue := buildQueue(scs, []string{"a", "b"}, 1, 7)
	want := []string{
		"torno-eval: 2 scenarios x 2 models = 4 runs, 2 in flight, " + fakeTornoVersion,
		"torno-eval: order seed 7 (rerun with --seed 7)",
	}
	for i, j := range queue {
		want = append(want, fmt.Sprintf("[%d/%d] %s %s: PASS 2 turns $0.0010 T",
			i+1, len(queue), j.scenario.Name, j.model))
	}
	sort.Strings(want[2:])
	want = append(want, "MODEL  PASS  AVG TURNS  COST     TIME")
	// The table keeps the order the models first appear in, which is the
	// shuffled queue order.
	var seen []string
	for _, j := range queue {
		if !slices.Contains(seen, j.model) {
			seen = append(seen, j.model)
		}
	}
	for _, model := range seen {
		want = append(want, fmt.Sprintf("%s      2/2   2.0        $0.0020  T", model))
	}
	want = append(want, "total cost: $0.0040 (4 runs, 4 passed)")
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("stderr =\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	for _, line := range lines {
		if strings.Contains(line, "running...") || strings.Contains(line, "still running") {
			t.Errorf("quiet run printed %q", line)
		}
	}
}

// TestRunRecordsTornoVersion checks that the banner prints the output of
// "<torno> --version" and that every JSONL row carries it (D-037, T126).
func TestRunRecordsTornoVersion(t *testing.T) {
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

	if got := firstLine(stderr.String()); !strings.Contains(got, fakeTornoVersion) {
		t.Errorf("banner = %q, want it to print the torno version %q", got, fakeTornoVersion)
	}

	lines := reportLines(stdout.String())
	if len(lines) != 4 {
		t.Fatalf("report has %d rows, want 4:\n%s", len(lines), stdout.String())
	}
	for i, line := range lines {
		var got struct {
			TornoVersion string `json:"torno_version"`
		}
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatalf("row %d: %v", i, err)
		}
		if got.TornoVersion != fakeTornoVersion {
			t.Errorf("row %d torno_version = %q, want %q", i, got.TornoVersion, fakeTornoVersion)
		}
	}
}

// TestTornoVersionMissingOrEmpty checks that a binary whose --version fails or
// says nothing is a setup error, not an empty version in the report.
func TestTornoVersionMissingOrEmpty(t *testing.T) {
	requireTools(t)
	tests := []struct {
		name string
		body string
	}{
		{"fails", "if [[ \"${1:-}\" == \"--version\" ]]; then exit 1; fi\n"},
		{"empty", "if [[ \"${1:-}\" == \"--version\" ]]; then exit 0; fi\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "torno")
			writeFile(t, path, "#!/usr/bin/env bash\nset -euo pipefail\n"+tt.body)
			if err := os.Chmod(path, 0o755); err != nil {
				t.Fatal(err)
			}
			if _, err := tornoVersion(context.Background(), path); err == nil {
				t.Errorf("tornoVersion(%s) succeeded, want an error", tt.name)
			}
		})
	}
}

// durationRE matches a duration as FormatDuration renders it.
var durationRE = regexp.MustCompile(`\b(\d+h)?(\d+m)?\d+(\.\d+)?(ms|s)\b`)

// normalizeTimes replaces every duration in s by T.
func normalizeTimes(s string) string { return durationRE.ReplaceAllString(s, "T") }

// TestRunVerbose checks that -v adds a start line per run to the quiet output.
func TestRunVerbose(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	writeScenario(t, root, "one")

	var stderr bytes.Buffer
	code := run([]string{"--tasks", root, "--torno", fakeTorno(t), "--models", "a", "--seed", "7", "--jsonl", "-", "-v"},
		io.Discard, &stderr)
	if code != 0 {
		t.Fatalf("run = %d, want 0; stderr: %s", code, stderr.String())
	}
	got := reportLines(normalizeTimes(stderr.String()))
	want := []string{
		"torno-eval: 1 scenario x 1 model = 1 run, 1 in flight, " + fakeTornoVersion,
		"torno-eval: order seed 7 (rerun with --seed 7)",
		"[1/1] one a: running...",
		"[1/1] one a: PASS 2 turns $0.0010 T",
	}
	if len(got) < len(want) || !reflect.DeepEqual(got[:4], want) {
		t.Errorf("stderr =\n%s\nwant it to start with\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestRunVerbosePassesTornoVerbose checks that -v of torno-eval reaches each
// torno run, which is what makes the run print one line per agent event.
func TestRunVerbosePassesTornoVerbose(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	writeScenario(t, root, "one")
	argsLog := filepath.Join(t.TempDir(), "args")
	t.Setenv("FAKE_TORNO_ARGS", argsLog)

	code := run([]string{"--tasks", root, "--torno", fakeTorno(t), "--models", "a", "--jsonl", "-", "-v"},
		io.Discard, io.Discard)
	if code != 0 {
		t.Fatalf("run = %d, want 0", code)
	}
	if got := readLines(t, argsLog); !slices.Contains(got, "-v") {
		t.Errorf("torno args = %q, want a -v", got)
	}
}

// TestRunSignalCancels checks that a SIGINT stops the queue: the runs in flight
// are reported as cancelled with what they had already spent, the runs still
// queued are dropped from the report and the progress lines, and the command
// exits 130.
func TestRunSignalCancels(t *testing.T) {
	requireTools(t)
	root := t.TempDir()
	for _, name := range []string{"one", "two", "three"} {
		writeScenario(t, root, name)
	}
	marker := filepath.Join(t.TempDir(), "started")
	t.Setenv("FAKE_TORNO_MARKER", marker)
	path := filepath.Join(t.TempDir(), "results.jsonl")

	// Only the first run of the queue starts, so the test needs the order the
	// seed gives it.
	scs, err := scenarios(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(scs) != 3 {
		t.Fatalf("scenarios = %d, want 3", len(scs))
	}
	want := buildQueue(scs, []string{"a"}, 1, 7)[0].scenario.Name

	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- run([]string{
			"--tasks", root, "--torno", fakeTornoSlow(t), "--models", "a",
			"-j", "1", "--seed", "7", "--jsonl", path,
		}, io.Discard, &stderr)
	}()

	waitForFile(t, marker)
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}

	var code int
	select {
	case code = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("run did not return after SIGINT")
	}
	if code != 130 {
		t.Fatalf("run = %d, want 130", code)
	}

	// Only the interrupted run is in the report, marked cancelled, with the one
	// usage_update it had already emitted.
	lines := readLines(t, path)
	if len(lines) != 1 {
		t.Fatalf("the report has %d lines, want 1:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	var got struct {
		Scenario  string  `json:"scenario"`
		Model     string  `json:"model"`
		Pass      bool    `json:"pass"`
		Cancelled bool    `json:"cancelled"`
		Turns     int     `json:"turns"`
		CostUSD   float64 `json:"cost_usd"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatal(err)
	}
	if got.Scenario != want || got.Model != "a" || got.Pass || !got.Cancelled {
		t.Errorf("report line = %+v, want a cancelled run of %s/a", got, want)
	}
	if got.Turns != 1 || got.CostUSD != 0.25 {
		t.Errorf("report line = %+v, want the 1 turn and the $0.25 the run had spent", got)
	}

	out := stderr.String()
	if !strings.Contains(out, "[1/3] "+want+" a: cancelled 1 turns $0.2500") {
		t.Errorf("stderr =\n%s\nwant a cancelled line for the interrupted run", out)
	}
	for _, label := range []string{"[2/3]", "[3/3]"} {
		if strings.Contains(out, label) {
			t.Errorf("stderr =\n%s\nprints the run %s that never started", out, label)
		}
	}
	if !strings.Contains(out, "cancelled: 1 run not completed") {
		t.Errorf("stderr =\n%s\nwant the cancelled line in the summary", out)
	}
}

// TestRunQueueStopsAfterInterrupt checks that a cancelled queue starts no more
// runs: the jobs still queued are dropped instead of run.
func TestRunQueueStopsAfterInterrupt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	jobs := make([]job, 4)
	for i := range jobs {
		jobs[i] = job{idx: i + 1, model: "a"}
	}
	var (
		mu      sync.Mutex
		started []int
	)
	runQueue(ctx, jobs, 1, 1, func(j job) {
		mu.Lock()
		started = append(started, j.idx)
		mu.Unlock()
		cancel()
	})

	mu.Lock()
	defer mu.Unlock()
	if len(started) != 1 || started[0] != 1 {
		t.Errorf("started runs = %v, want only the first", started)
	}
}

// TestProgress checks the progress line of a finished run, with the reason of
// each kind of failure and the cut of a long one.
func TestProgress(t *testing.T) {
	long := strings.Repeat("x", 200)
	tests := []struct {
		name string
		r    eval.Result
		want string
	}{
		{
			"pass",
			eval.Result{Pass: true, Turns: 4, Usage: llm.Usage{CostUSD: 0.0123}, Duration: 83 * time.Second},
			"[3/9] fix a: PASS 4 turns $0.0123 1m23s",
		},
		{
			"hidden test",
			eval.Result{Turns: 2, Duration: 1500 * time.Millisecond, Reason: "hidden test TestHiddenInts failed"},
			"[3/9] fix a: FAIL 2 turns $0.0000 1.5s - hidden test TestHiddenInts failed",
		},
		{
			"cancelled",
			eval.Result{Cancelled: true, Turns: 2, Usage: llm.Usage{CostUSD: 0.25}, Duration: 3 * time.Second, Reason: "cancelled"},
			"[3/9] fix a: cancelled 2 turns $0.2500 3s",
		},
		{
			"max turns",
			eval.Result{Turns: 30, Usage: llm.Usage{CostUSD: 0.5}, Duration: 2 * time.Minute, Reason: "max turns reached (30)"},
			"[3/9] fix a: FAIL 30 turns $0.5000 2m0s - max turns reached (30)",
		},
		{
			"exit code",
			eval.Result{Turns: 1, Reason: "torno exit 1: provider error"},
			"[3/9] fix a: FAIL 1 turns $0.0000 0s - torno exit 1: provider error",
		},
		{
			"no reason falls back to the error",
			eval.Result{Error: "boom\nsecond line"},
			"[3/9] fix a: FAIL 0 turns $0.0000 0s - boom",
		},
		{
			"no reason and no error",
			eval.Result{},
			"[3/9] fix a: FAIL 0 turns $0.0000 0s - failed",
		},
		{
			"long reason is cut",
			eval.Result{Reason: long},
			"[3/9] fix a: FAIL 0 turns $0.0000 0s - " + long[:99] + "…",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			progress(&buf, styler{}, "[3/9] fix a", tt.r)
			if got := strings.TrimSuffix(buf.String(), "\n"); got != tt.want {
				t.Errorf("progress = %q, want %q", got, tt.want)
			}
		})
	}

	t.Run("colors", func(t *testing.T) {
		var buf bytes.Buffer
		progress(&buf, styler{color: true}, "x", eval.Result{Pass: true})
		progress(&buf, styler{color: true}, "x", eval.Result{Reason: "r"})
		if got := buf.String(); !strings.Contains(got, colorGreen+"PASS"+colorReset) ||
			!strings.Contains(got, colorRed+"FAIL"+colorReset) {
			t.Errorf("colored progress = %q, want PASS green and FAIL red", got)
		}
	})
}

// TestStartLine checks the line a run opens with, including the version of the
// torno binary the results come from (D-037) and the repetitions (R2).
func TestStartLine(t *testing.T) {
	tests := []struct {
		scenarios, models, reps, inFlight int
		version, path, want               string
	}{
		{1, 1, 1, 1, fakeTornoVersion, "",
			"torno-eval: 1 scenario x 1 model = 1 run, 1 in flight, " + fakeTornoVersion},
		{10, 3, 1, 3, fakeTornoVersion, "/r.jsonl",
			"torno-eval: 10 scenarios x 3 models = 30 runs, 3 in flight, " + fakeTornoVersion + ", results to /r.jsonl"},
		{2, 2, 3, 4, fakeTornoVersion, "",
			"torno-eval: 2 scenarios x 2 models x 3 reps = 12 runs, 4 in flight, " + fakeTornoVersion},
	}
	for _, tt := range tests {
		if got := startLine(tt.scenarios, tt.models, tt.reps, tt.inFlight, tt.version, tt.path); got != tt.want {
			t.Errorf("startLine(%d, %d, %d, %d, %q, %q) = %q, want %q",
				tt.scenarios, tt.models, tt.reps, tt.inFlight, tt.version, tt.path, got, tt.want)
		}
	}
}

// TestOrderLine checks the line that names the seed of the run order, so a
// batch can be replayed (R2).
func TestOrderLine(t *testing.T) {
	want := "torno-eval: order seed 42 (rerun with --seed 42)"
	if got := orderLine(42); got != want {
		t.Errorf("orderLine(42) = %q, want %q", got, want)
	}
}

// TestRunFailureReasons checks, end to end with a fake torno, the reason each
// kind of failure shows on its progress line.
func TestRunFailureReasons(t *testing.T) {
	requireTools(t)
	hidden := "#!/usr/bin/env bash\necho '--- FAIL: TestHiddenInts (0.00s)'\necho '--- FAIL: TestHiddenStrings (0.00s)'\nexit 1\n"
	tests := []struct {
		name   string
		verify string // verify.sh; empty keeps the passing one
		torno  string // stub body; empty prints the passing result
		want   string
	}{
		{"hidden tests", hidden, "", "hidden tests TestHiddenInts, TestHiddenStrings failed"},
		{"verify exit code", "#!/usr/bin/env bash\necho 'nope'\nexit 3\n", "", "verify.sh exit 3: nope"},
		{
			"max turns", "",
			`{"type":"result","subtype":"error_max_turns","is_error":true,"error":"max turns reached (7)","num_turns":7}`,
			"max turns reached (7)",
		},
		{
			"torno exit code", "",
			`{"type":"result","subtype":"error_during_execution","is_error":true,"error":"provider down","num_turns":1}`,
			"torno exit 1: provider down",
		},
		{"torno crash", "", "NOSTREAM", "no result line in stream"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeScenario(t, root, "one")
			if tt.verify != "" {
				writeFile(t, filepath.Join(root, "one", "verify.sh"), tt.verify)
			}
			bin := fakeTorno(t)
			if tt.torno != "" {
				bin = failingTorno(t, tt.torno)
			}
			var stderr bytes.Buffer
			code := run([]string{"--tasks", root, "--torno", bin, "--models", "a", "--jsonl", "-"},
				io.Discard, &stderr)
			if code != 0 {
				t.Fatalf("run = %d, want 0; stderr: %s", code, stderr.String())
			}
			var line string
			for _, l := range reportLines(stderr.String()) {
				if strings.HasPrefix(l, "[1/1] one a: FAIL") {
					line = l
				}
			}
			if line == "" || !strings.Contains(line, " - ") || !strings.Contains(line, tt.want) {
				t.Errorf("progress line = %q, want the reason %q", line, tt.want)
			}
		})
	}
}

// failingTorno writes a torno stub that prints body as its stream and exits 1;
// the body NOSTREAM prints nothing.
func failingTorno(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "torno")
	script := "#!/usr/bin/env bash\n" +
		"if [[ \"${1:-}\" == \"--version\" ]]; then printf '%s\\n' \"" + fakeTornoVersion + "\"; exit 0; fi\n"
	if body != "NOSTREAM" {
		script += "cat <<'JSON'\n" + body + "\nJSON\n"
	}
	writeFile(t, path, script+"exit 1\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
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
		Pass       bool   `json:"pass"`
		Error      string `json:"error"`
		FailReason string `json:"fail_reason"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout.String())), &got); err != nil {
		t.Fatalf("jsonl line %q: %v", stdout.String(), err)
	}
	if got.Pass || !strings.Contains(got.Error, "verify.sh") {
		t.Errorf("result = %+v, want a failed verify.sh", got)
	}
	if got.FailReason != "verify_failed" {
		t.Errorf("fail_reason = %q, want verify_failed", got.FailReason)
	}

	// The result line carries the failure and the first line of the reason.
	line := ""
	for _, l := range reportLines(stderr.String()) {
		if strings.HasPrefix(l, "[1/1] one a: FAIL") {
			line = l
		}
	}
	if want := "[1/1] one a: FAIL 2 turns $0.0010 T - verify.sh exit 1"; normalizeTimes(line) != want {
		t.Errorf("progress line = %q, want %q", normalizeTimes(line), want)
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

// TestDefaultTornoArgsEdit checks that the eval defaults run the edit profile
// and pass no --allow rule: the sandbox bounds bash and D-029's allow list is
// gone (D-030).
func TestDefaultTornoArgsEdit(t *testing.T) {
	if !consecutive(defaultTornoArgs, []string{"--permission-mode", "edit"}) {
		t.Errorf("defaultTornoArgs = %q, want the pair --permission-mode edit", defaultTornoArgs)
	}
	for _, arg := range defaultTornoArgs {
		if arg == "--allow" || strings.HasPrefix(arg, "--allow=") {
			t.Errorf("defaultTornoArgs = %q, want no --allow rule", defaultTornoArgs)
		}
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
		// The runs that go together are one a and one b: each waits for the
		// other's start, so the overlap asserted below does not depend on the
		// wall clock. The per-model cap of 1 is untouched by that wait — it is
		// what forces a second wave — and perModel still holds each model to
		// one run.
		t.Setenv("FAKE_TORNO_WAIT_FOR", "2")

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
		// A run here waits for no other start: one run at a time is what the
		// case proves, and a run waiting for a start that never comes would
		// only slow the test down.
		t.Setenv("FAKE_TORNO_WAIT_FOR", "1")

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
		// Each of the two runs holds until both have started, so the overlap
		// --per-model 2 allows is not left to the wall clock: a harness that
		// keeps the cap at 1 makes its run wait the whole ten seconds and then
		// fail on the timestamps.
		t.Setenv("FAKE_TORNO_WAIT_FOR", "2")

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
		"-j", "4", "-v", "--jsonl", path,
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
		if !start && !strings.Contains(line, ": PASS ") && !strings.Contains(line, ": FAIL ") {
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
		if len(f) == 5 && (f[0] == "a" || f[0] == "b") {
			rows[f[0]] = f
		}
	}
	for _, model := range []string{"a", "b"} {
		f, ok := rows[model]
		if !ok {
			t.Errorf("the table has no row for %s:\n%s", model, stderr.String())
			continue
		}
		if f[1] != "3/3" {
			t.Errorf("table row %s = %q, want 3/3 passes", model, f)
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
		"--seed", "7", "-j", "4", "--jsonl", path,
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

	// The queue order is the shuffled one: the report follows it, not the
	// order the runs finish in.
	scs, err := scenarios(root)
	if err != nil {
		t.Fatal(err)
	}
	queue := buildQueue(scs, []string{"a", "b"}, 1, 7)

	lines := readLines(t, path)
	if len(lines) != len(queue) {
		t.Fatalf("the report has %d lines, want %d", len(lines), len(queue))
	}
	for i, want := range queue {
		var got struct {
			Scenario string `json:"scenario"`
			Model    string `json:"model"`
		}
		if err := json.Unmarshal([]byte(lines[i]), &got); err != nil {
			t.Fatalf("line %d: %v", i, err)
		}
		if got.Scenario != want.scenario.Name || got.Model != want.model {
			t.Errorf("line %d = %s/%s, want %s/%s",
				i, got.Scenario, got.Model, want.scenario.Name, want.model)
		}
	}

	var models []string
	for _, j := range queue {
		if !slices.Contains(models, j.model) {
			models = append(models, j.model)
		}
	}
	var gotModels []string
	for _, line := range reportLines(stderr.String()) {
		if f := strings.Fields(line); len(f) == 5 && (f[0] == "a" || f[0] == "b") {
			gotModels = append(gotModels, f[0])
		}
	}
	if !reflect.DeepEqual(gotModels, models) {
		t.Errorf("table rows = %v, want the queue order %v", gotModels, models)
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
if [[ "${1:-}" == "--version" ]]; then printf '%s\n' "`+fakeTornoVersion+`"; exit 0; fi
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
//
// After logging its start a run waits until the log holds FAKE_TORNO_WAIT_FOR
// starts (one by default), so the overlap a case asserts does not depend on how
// fast the machine starts processes: a loaded runner that dispatches the second
// run after the first dwell has passed would otherwise see no overlap at all.
// The wait gives up after ten seconds, so a case whose cap really did break
// fails on the timestamps instead of hanging the test.
func fakeTornoTimed(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "torno")
	writeFile(t, path, `#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "--version" ]]; then printf '%s\n' "`+fakeTornoVersion+`"; exit 0; fi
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
# Wait until the runs the case expects in flight have all started, so their
# overlap does not depend on how fast this machine starts processes. A start
# that never comes is waited for at most ten seconds: the run carries on and
# the case fails on the timestamps instead of hanging the test.
wait_for="${FAKE_TORNO_WAIT_FOR:-1}"
if (( wait_for > 1 )); then
  deadline=$(( $(date +%s%N) + 10000000000 ))
  while (( $(grep -c '^start ' "${FAKE_TORNO_LOG}" || true) < wait_for )); do
    if (( $(date +%s%N) >= deadline )); then
      break
    fi
    sleep 0.01
  done
fi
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
if [[ "${1:-}" == "--version" ]]; then printf '%s\n' "`+fakeTornoVersion+`"; exit 0; fi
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

// usageStream is the usage_update a run killed before its result line leaves
// behind: one model call, its turns and its cost.
const usageStream = `{"type":"usage_update","usage":{"input_tokens":10,"output_tokens":5,"cost_usd":0.25}}`

// fakeTornoSlow writes an executable torno stub that prints one usage_update,
// writes the file named by FAKE_TORNO_MARKER and then hangs until the harness
// kills it, so a test can interrupt a run that is in flight.
func fakeTornoSlow(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "torno")
	writeFile(t, path, `#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "--version" ]]; then printf '%s\n' "`+fakeTornoVersion+`"; exit 0; fi
cat <<'JSON'
`+usageStream+`
JSON
: > "${FAKE_TORNO_MARKER}"
exec sleep 30
`)
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// waitForFile waits for a run in flight to write its marker file, so a signal
// is sent while the harness is inside the run, not before it starts.
func waitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("the run never started: %s was not written", path)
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

// consecutive reports whether args contains want as a run of consecutive
// entries.
func consecutive(args, want []string) bool {
	if len(want) == 0 {
		return true
	}
	for i := 0; i+len(want) <= len(args); i++ {
		if slices.Equal(args[i:i+len(want)], want) {
			return true
		}
	}
	return false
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

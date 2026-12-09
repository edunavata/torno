package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/edunavata/torno/eval/tasks"
	"github.com/edunavata/torno/internal/eval"
)

// compareFile writes a result file with the given rows and returns its path.
func compareFile(t *testing.T, dir, name string, rows ...eval.Result) string {
	t.Helper()
	var buf bytes.Buffer
	if err := eval.WriteJSONL(&buf, rows); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	writeFile(t, path, buf.String())
	return path
}

// compareArms is a pair of result files with a known answer: B passes both
// scenarios and A fails both, at one cent a run.
func compareArms(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	rows := func(pass bool, cost float64) []eval.Result {
		rs := []eval.Result{
			{Scenario: "s1", Pass: pass, Turns: 2},
			{Scenario: "s2", Pass: pass, Turns: 4},
		}
		for i := range rs {
			rs[i].Usage.CostUSD = cost
		}
		return rs
	}
	return compareFile(t, dir, "a.jsonl", rows(false, 0.01)...),
		compareFile(t, dir, "b.jsonl", rows(true, 0.02)...)
}

// TestCompareParseFlags checks the flags of the compare subcommand, including
// the flags written after the two files, which the flag package would leave
// unparsed.
func TestCompareParseFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want compareOptions
	}{
		{
			"defaults",
			[]string{"a.jsonl", "b.jsonl"},
			compareOptions{
				A: "a.jsonl", B: "b.jsonl",
				Opt: eval.CompareOptions{Metric: eval.MetricPass, Boot: eval.DefaultCompareBoot, Seed: eval.DefaultCompareSeed},
			},
		},
		{
			"flags first",
			[]string{"--metric", "cost", "--boot", "100", "--seed", "9", "--json", "a.jsonl", "b.jsonl"},
			compareOptions{
				A: "a.jsonl", B: "b.jsonl",
				Opt:  eval.CompareOptions{Metric: eval.MetricCost, Boot: 100, Seed: 9},
				JSON: true,
			},
		},
		{
			"flags after the files",
			[]string{"a.jsonl", "b.jsonl", "--metric", "cost", "--json"},
			compareOptions{
				A: "a.jsonl", B: "b.jsonl",
				Opt:  eval.CompareOptions{Metric: eval.MetricCost, Boot: eval.DefaultCompareBoot, Seed: eval.DefaultCompareSeed},
				JSON: true,
			},
		},
		{
			"seed zero",
			[]string{"a.jsonl", "b.jsonl", "--seed", "0"},
			compareOptions{
				A: "a.jsonl", B: "b.jsonl",
				Opt: eval.CompareOptions{Metric: eval.MetricPass, Boot: eval.DefaultCompareBoot, Seed: 0},
			},
		},
		{
			"subset",
			[]string{"a.jsonl", "b.jsonl", "--subset", "turns"},
			compareOptions{
				A: "a.jsonl", B: "b.jsonl",
				Opt: eval.CompareOptions{
					Metric: eval.MetricPass, Boot: eval.DefaultCompareBoot, Seed: eval.DefaultCompareSeed,
					Subset: "turns", Scenarios: tasks.Subsets["turns"],
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			got, err := parseCompare(tt.args, &stderr)
			if err != nil {
				t.Fatalf("parseCompare(%q) = %v", tt.args, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseCompare(%q) = %+v, want %+v", tt.args, got, tt.want)
			}
		})
	}
}

// TestCompareUsageErrors checks that a bad compare command line exits 64 with
// one error line and the hint to -h on stderr and nothing on stdout.
func TestCompareUsageErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no file", nil, "torno-eval: compare needs two result files, got 0\n"},
		{"one file", []string{"a.jsonl"}, "torno-eval: compare needs two result files, got 1\n"},
		{"three files", []string{"a.jsonl", "b.jsonl", "c.jsonl"}, "torno-eval: compare needs two result files, got 3\n"},
		{"bad metric", []string{"a", "b", "--metric", "speed"}, `torno-eval: invalid --metric "speed": must be pass or cost` + "\n"},
		{"unknown subset", []string{"a", "b", "--subset", "nope"}, `torno-eval: invalid --subset "nope": must be edges, turns` + "\n"},
		{"zero boot", []string{"a", "b", "--boot", "0"}, "torno-eval: invalid --boot 0: must be >= 1\n"},
		{"negative seed", []string{"a", "b", "--seed", "-1"}, "torno-eval: invalid --seed -1: must be >= 0\n"},
		{"unknown flag", []string{"a", "b", "--nope"}, "torno-eval: unknown flag: --nope\n"},
		{"missing value", []string{"a", "b", "--boot"}, "torno-eval: flag needs a value: --boot\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(append([]string{"compare"}, tt.args...), &stdout, &stderr); code != 64 {
				t.Errorf("run(compare %q) = %d, want 64", tt.args, code)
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

// TestCompareHelp checks that -h prints the usage of the subcommand and that
// it documents every flag and the defaults it uses.
func TestCompareHelp(t *testing.T) {
	var out string
	for _, arg := range []string{"-h", "--help"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"compare", arg}, &stdout, &stderr); code != 0 {
			t.Fatalf("run(compare %s) = %d, want 0", arg, code)
		}
		if stderr.Len() != 0 {
			t.Errorf("run(compare %s) wrote to stderr: %q", arg, stderr.String())
		}
		if out != "" && stdout.String() != out {
			t.Errorf("run(compare %s) help differs from the other spelling", arg)
		}
		out = stdout.String()
	}
	for _, want := range []string{
		"torno-eval compare", "usage:", "torno-eval compare A.jsonl B.jsonl",
		"--metric M", "--subset NAME", "--boot N", "--seed N", "--json", "-h, --help",
		"(default: pass)", "(default: 2000)", "(default: 1)", "Exit codes:",
		"64   usage error", eval.VerdictDifference, eval.VerdictNone,
		eval.VerdictNoPaired, eval.VerdictUndefinedCI,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("help lacks %q:\n%s", want, out)
		}
	}
}

// TestMainHelpCompare checks that the help of the harness documents the
// subcommand.
func TestMainHelpCompare(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-h"}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(-h) = %d, want 0", code)
	}
	out := stdout.String()
	for _, want := range []string{"torno-eval compare A.jsonl B.jsonl", "Compare:"} {
		if !strings.Contains(out, want) {
			t.Errorf("help lacks %q:\n%s", want, out)
		}
	}
}

// TestCompareRuns checks the subcommand end to end: the plain report of two
// result files, and the JSON object of --json.
func TestCompareRuns(t *testing.T) {
	aPath, bPath := compareArms(t)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"compare", aPath, bPath}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(compare) = %d, want 0 (stderr %q)", code, stderr.String())
	}
	out := stdout.String()
	seed := "seed " + strconv.FormatInt(eval.DefaultCompareSeed, 10)
	for _, want := range []string{
		"torno-eval compare: metric pass", seed, eval.VerdictDifference,
		"detectable: only effects of about ±0 pp or more",
		"bootstrap: 2000 of 2000 iterations valid",
		"bootstrap: cost ratio 0 of 2000 iterations valid (CI from a subset)",
		eval.CostPassNote,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want it empty", stderr.String())
	}

	stdout.Reset()
	if code := run([]string{"compare", aPath, bPath, "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(compare --json) = %d, want 0 (stderr %q)", code, stderr.String())
	}
	var obj map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &obj); err != nil {
		t.Fatalf("--json did not print one object: %v (%q)", err, stdout.String())
	}
	for k, want := range map[string]any{
		"metric": "pass", "paired": float64(2), "effect": float64(1), "verdict": eval.VerdictDifference,
		"effect_valid_iterations": float64(2000), "cost_ratio_valid_iterations": float64(0),
		"detectable_pp": float64(0),
	} {
		if got := obj[k]; !reflect.DeepEqual(got, want) {
			t.Errorf("JSON %s = %v, want %v", k, got, want)
		}
	}
}

// TestCompareReadError checks that a result file that cannot be read is one
// error (exit 1) on stderr.
func TestCompareReadError(t *testing.T) {
	_, bPath := compareArms(t)
	missing := filepath.Join(t.TempDir(), "nope.jsonl")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"compare", missing, bPath}, &stdout, &stderr); code != 1 {
		t.Errorf("run(compare) = %d, want 1", code)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want it empty", stdout.String())
	}
	if !strings.HasPrefix(stderr.String(), "torno-eval: open "+missing) {
		t.Errorf("stderr = %q, want it to name the file", stderr.String())
	}
}

// TestCompareSubset checks the --subset flag end to end: the comparison keeps
// only the scenarios of the named subset and names it in the report, in the
// table and in the JSON object alike (T250).
func TestCompareSubset(t *testing.T) {
	turns := tasks.Subsets["turns"]
	if len(turns) == 0 {
		t.Fatal("the turns subset is empty")
	}
	inside := turns[0]
	outside := outsideSubset(t, turns)
	dir := t.TempDir()
	rows := func(pass bool, scenario string) []eval.Result {
		return []eval.Result{{Scenario: scenario, Pass: pass, Turns: 2}}
	}
	aPath := compareFile(t, dir, "a.jsonl",
		append(rows(false, inside), rows(false, outside)...)...)
	bPath := compareFile(t, dir, "b.jsonl",
		append(rows(true, inside), rows(true, outside)...)...)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"compare", aPath, bPath, "--subset", "turns"}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(compare --subset) = %d, want 0 (stderr %q)", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "torno-eval compare: subset turns\n") {
		t.Errorf("report does not name the subset:\n%s", out)
	}
	if !strings.Contains(out, "paired: 1 scenario") {
		t.Errorf("report does not pair exactly the subset:\n%s", out)
	}
	if !strings.Contains(out, inside) {
		t.Errorf("report lacks the scenario of the subset %q:\n%s", inside, out)
	}
	if strings.Contains(out, outside) {
		t.Errorf("report holds the scenario outside the subset %q:\n%s", outside, out)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want it empty", stderr.String())
	}

	stdout.Reset()
	if code := run([]string{"compare", aPath, bPath, "--subset", "turns", "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(compare --json --subset) = %d, want 0 (stderr %q)", code, stderr.String())
	}
	var obj struct {
		Paired    int `json:"paired"`
		Scenarios []struct {
			Scenario string `json:"scenario"`
		} `json:"scenarios"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &obj); err != nil {
		t.Fatalf("--json did not print one object: %v (%q)", err, stdout.String())
	}
	if obj.Paired != 1 || len(obj.Scenarios) != 1 || obj.Scenarios[0].Scenario != inside {
		t.Errorf("JSON = %+v, want only %q paired", obj, inside)
	}

	// Without the flag the same files are what they were: both scenarios.
	stdout.Reset()
	if code := run([]string{"compare", aPath, bPath}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(compare) = %d, want 0 (stderr %q)", code, stderr.String())
	}
	out = stdout.String()
	if strings.Contains(out, "compare: subset") {
		t.Errorf("report names a subset it was not given:\n%s", out)
	}
	for _, name := range []string{inside, outside} {
		if !strings.Contains(out, name) {
			t.Errorf("report lacks %q without --subset:\n%s", name, out)
		}
	}
}

// outsideSubset returns a scenario of tasks.Names that is not in the subset,
// so a test can check that the comparison leaves it out.
func outsideSubset(t *testing.T, subset []string) string {
	t.Helper()
	for _, name := range tasks.Names {
		if !slices.Contains(subset, name) {
			return name
		}
	}
	t.Fatal("every scenario is in the subset")
	return ""
}

// TestCompareParseHelp checks that -h is reported as flag.ErrHelp, not as a
// usage error.
func TestCompareParseHelp(t *testing.T) {
	if _, err := parseCompare([]string{"-h"}, io.Discard); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("parseCompare(-h) = %v, want flag.ErrHelp", err)
	}
}

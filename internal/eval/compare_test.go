package eval

import (
	"bytes"
	"encoding/json"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// repRun is one repetition of a scenario in a fixture: its outcome, its cost
// and its turns.
type repRun struct {
	pass  bool
	cost  float64
	turns int
}

// compareRows builds the rows of one arm from one entry per scenario, in name
// order. The repetition index is decorative: the analysis counts the rows of a
// scenario.
func compareRows(spec map[string][]repRun) []Result {
	names := make([]string, 0, len(spec))
	for name := range spec {
		names = append(names, name)
	}
	slices.Sort(names)

	var rs []Result
	for _, name := range names {
		for i, r := range spec[name] {
			res := Result{Scenario: name, Rep: i + 1, Pass: r.pass, Turns: r.turns}
			res.Usage.CostUSD = r.cost
			rs = append(rs, res)
		}
	}
	return rs
}

// compare analyses two fixtures, with a fatal error on a bad fixture.
func compare(t *testing.T, a, b map[string][]repRun, opt CompareOptions) Compare {
	t.Helper()
	c, err := CompareArms(
		Arm{File: "a.jsonl", Rows: compareRows(a)},
		Arm{File: "b.jsonl", Rows: compareRows(b)},
		opt,
	)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// fail are n repetitions that did not pass, at 1 cent each.
func fail(n int) []repRun {
	return repeat(n, false)
}

// pass are n repetitions that passed, at 1 cent each.
func pass(n int) []repRun {
	return repeat(n, true)
}

// repeat builds n repetitions with the given outcome.
func repeat(n int, passed bool) []repRun {
	rs := make([]repRun, n)
	for i := range rs {
		rs[i] = repRun{pass: passed, cost: 0.01}
	}
	return rs
}

// near reports whether two numbers agree within the rounding of the sums.
func near(got, want float64) bool {
	return math.Abs(got-want) < 1e-9
}

// TestCompareIdenticalArms checks the known answer of two arms that ran the
// same scenarios with the same outcomes: the effect is 0, its interval
// includes 0, no scenario is more often better in one arm and the sign test
// has nothing to test.
func TestCompareIdenticalArms(t *testing.T) {
	spec := map[string][]repRun{
		"a": {{pass: true, cost: 0.01}, {cost: 0.01}, {pass: true, cost: 0.01}},
		"b": pass(3),
		"c": {{cost: 0.01}, {pass: true, cost: 0.01}, {cost: 0.01}},
	}
	c := compare(t, spec, spec, CompareOptions{})
	if c.Effect != 0 {
		t.Errorf("effect = %v, want 0", c.Effect)
	}
	if c.EffectLo > 0 || c.EffectHi < 0 {
		t.Errorf("CI [%v, %v] does not include 0", c.EffectLo, c.EffectHi)
	}
	if c.Verdict != VerdictNone {
		t.Errorf("verdict = %q, want %q", c.Verdict, VerdictNone)
	}
	if want := (SignTest{Tie: 3, P: 1}); c.Sign != want {
		t.Errorf("sign test = %+v, want %+v", c.Sign, want)
	}
	for _, d := range c.Paired {
		if d.Diff != 0 {
			t.Errorf("scenario %s: diff = %v, want 0", d.Scenario, d.Diff)
		}
	}
}

// TestCompareDifference checks the known answer of 10 scenarios that B always
// passes and A always fails: every per-scenario difference is 1, the effect
// and both interval bounds are 1, a difference is detected, the sign test p is
// 2/1024 and the report holds the verdict line.
func TestCompareDifference(t *testing.T) {
	aSpec, bSpec := map[string][]repRun{}, map[string][]repRun{}
	for i := 1; i <= 10; i++ {
		name := "s" + strconv.Itoa(i)
		aSpec[name] = fail(3)
		bSpec[name] = pass(3)
	}
	c := compare(t, aSpec, bSpec, CompareOptions{})
	if c.Effect != 1 || c.EffectLo != 1 || c.EffectHi != 1 {
		t.Errorf("effect = %v, CI [%v, %v], want 1 and [1, 1]", c.Effect, c.EffectLo, c.EffectHi)
	}
	if c.Verdict != VerdictDifference {
		t.Errorf("verdict = %q, want %q", c.Verdict, VerdictDifference)
	}
	if want := 2.0 / 1024; !near(c.Sign.P, want) {
		t.Errorf("sign p = %v, want %v", c.Sign.P, want)
	}
	if want := (SignTest{BBetter: 10, P: 2.0 / 1024}); c.Sign != want {
		t.Errorf("sign test = %+v, want %+v", c.Sign, want)
	}
	if c.Flaky != 0 {
		t.Errorf("flaky scenarios = %d, want 0", c.Flaky)
	}
	if c.A.PassRate != 0 || c.B.PassRate != 1 {
		t.Errorf("pass rate A = %v, B = %v, want 0 and 1", c.A.PassRate, c.B.PassRate)
	}
	if c.A.PassK != 0 || c.B.PassK != 1 {
		t.Errorf("pass^3 A = %v, B = %v, want 0 and 1", c.A.PassK, c.B.PassK)
	}

	var buf bytes.Buffer
	if err := WriteCompare(&buf, c); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"\n" + VerdictDifference + "\n", "flaky scenarios: 0\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
}

// TestCompareMixed checks a small mixed case: the per-scenario differences and
// their mean are known by hand.
func TestCompareMixed(t *testing.T) {
	// s1: A 1/2, B 2/2 -> +0.5. s2: both 2/2 -> 0. s3: A 0/2, B 1/2 -> +0.5.
	aSpec := map[string][]repRun{
		"s1": {{pass: true, cost: 0.01}, {cost: 0.01}},
		"s2": pass(2),
		"s3": fail(2),
	}
	bSpec := map[string][]repRun{
		"s1": pass(2),
		"s2": pass(2),
		"s3": {{pass: true, cost: 0.01}, {cost: 0.01}},
	}
	c := compare(t, aSpec, bSpec, CompareOptions{})
	if len(c.Paired) != 3 {
		t.Fatalf("paired = %d scenarios, want 3", len(c.Paired))
	}
	for i, want := range []float64{0.5, 0, 0.5} {
		if got := c.Paired[i].Diff; got != want {
			t.Errorf("scenario %s: diff = %v, want %v", c.Paired[i].Scenario, got, want)
		}
	}
	if want := 1.0 / 3; !near(c.Effect, want) {
		t.Errorf("effect = %v, want %v", c.Effect, want)
	}
	if want := (SignTest{BBetter: 2, Tie: 1, P: 0.5}); c.Sign != want {
		t.Errorf("sign test = %+v, want %+v", c.Sign, want)
	}
	if c.Flaky != 2 {
		t.Errorf("flaky scenarios = %d, want 2 (s1 in A, s3 in B)", c.Flaky)
	}
}

// TestCompareFlakyLine checks the line that counts the paired scenarios whose
// repetitions disagree within an arm.
func TestCompareFlakyLine(t *testing.T) {
	aSpec := map[string][]repRun{
		"s1": {{pass: true, cost: 0.01}, {cost: 0.01}},
		"s2": fail(2),
	}
	bSpec := map[string][]repRun{
		"s1": pass(2),
		"s2": fail(2),
	}
	c := compare(t, aSpec, bSpec, CompareOptions{Boot: 10})
	if c.Flaky != 1 {
		t.Errorf("flaky scenarios = %d, want 1 (s1 in A)", c.Flaky)
	}
	var buf bytes.Buffer
	if err := WriteCompare(&buf, c); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "flaky scenarios: 1\n") {
		t.Errorf("report lacks the flaky line:\n%s", buf.String())
	}
}

// TestCompareOnlyOneFile checks that a scenario present in one file only is
// listed and left out of the paired analysis.
func TestCompareOnlyOneFile(t *testing.T) {
	aSpec := map[string][]repRun{
		"both":   pass(1),
		"solo-a": pass(1),
	}
	bSpec := map[string][]repRun{
		"both":   pass(1),
		"solo-b": fail(2),
	}
	c := compare(t, aSpec, bSpec, CompareOptions{Boot: 10})
	if got := []string{c.Paired[0].Scenario}; !reflect.DeepEqual(got, []string{"both"}) {
		t.Errorf("paired = %q, want [both]", got)
	}
	if !reflect.DeepEqual(c.OnlyA, []string{"solo-a"}) {
		t.Errorf("only in A = %q, want [solo-a]", c.OnlyA)
	}
	if !reflect.DeepEqual(c.OnlyB, []string{"solo-b"}) {
		t.Errorf("only in B = %q, want [solo-b]", c.OnlyB)
	}
	if want := (SignTest{Tie: 1, P: 1}); c.Sign != want {
		t.Errorf("sign test = %+v, want %+v (an excluded scenario does not count)", c.Sign, want)
	}
}

// TestCompareBootstrapReproducible checks that the same seed gives the same
// intervals, so an output can be replayed.
func TestCompareBootstrapReproducible(t *testing.T) {
	aSpec := map[string][]repRun{
		"s1": {{pass: true, cost: 0.01}, {cost: 0.01}, {pass: true, cost: 0.01}},
		"s2": {{pass: true, cost: 0.01}, {cost: 0.01}},
	}
	bSpec := map[string][]repRun{
		"s1": {{pass: true, cost: 0.02}, {pass: true, cost: 0.02}, {cost: 0.02}},
		"s2": {{cost: 0.02}, {pass: true, cost: 0.02}},
	}
	opt := CompareOptions{Boot: 200, Seed: 7}
	first := compare(t, aSpec, bSpec, opt)
	second := compare(t, aSpec, bSpec, opt)
	if !reflect.DeepEqual(first, second) {
		t.Errorf("two runs with seed %d differ:\n%+v\n%+v", opt.Seed, first, second)
	}
	for _, x := range []float64{first.EffectLo, first.EffectHi, first.CostRatioLo, first.CostRatioHi} {
		if math.IsNaN(x) {
			t.Fatalf("seed %d left an interval undefined: %+v", opt.Seed, first)
		}
	}
}

// TestComparePassKUnequalReps checks pass^k when the scenarios of an arm do
// not all have the same number of repetitions: k is the repetitions of the
// scenario, and an arm's pass^k is the fraction of its scenarios where every
// repetition passed.
func TestComparePassKUnequalReps(t *testing.T) {
	aSpec := map[string][]repRun{
		"s1": pass(3),
		"s2": {{pass: true, cost: 0.01}, {cost: 0.01}},
		"s3": pass(1),
	}
	bSpec := map[string][]repRun{
		"s1": {{pass: true, cost: 0.01}, {pass: true, cost: 0.01}, {cost: 0.01}},
		"s2": pass(2),
		"s3": fail(1),
	}
	c := compare(t, aSpec, bSpec, CompareOptions{Boot: 10})
	if want := []int{1, 2, 3}; !reflect.DeepEqual(c.A.Reps, want) {
		t.Errorf("A reps = %v, want %v", c.A.Reps, want)
	}
	if c.A.Runs != 6 || c.A.Passes != 5 {
		t.Errorf("A = %d passes of %d runs, want 5 of 6", c.A.Passes, c.A.Runs)
	}
	if want := 5.0 / 6; !near(c.A.PassRate, want) {
		t.Errorf("A pass rate = %v, want %v", c.A.PassRate, want)
	}
	if want := 2.0 / 3; !near(c.A.PassK, want) {
		t.Errorf("A pass^k = %v, want %v (s1 and s3 passed every repetition)", c.A.PassK, want)
	}
	if want := 1.0 / 3; !near(c.B.PassK, want) {
		t.Errorf("B pass^k = %v, want %v (only s2 passed every repetition)", c.B.PassK, want)
	}
	if want := []int{1, 2, 3}; !reflect.DeepEqual(c.B.Reps, want) {
		t.Errorf("B reps = %v, want %v", c.B.Reps, want)
	}
}

// TestCompareCostNoPasses checks an arm without a passed run: its cost per
// passed run is not defined, the ratio is not defined, and both the report and
// the JSON object say so instead of writing a zero.
func TestCompareCostNoPasses(t *testing.T) {
	aSpec := map[string][]repRun{"s1": {{cost: 0.01}, {cost: 0.01}}}
	bSpec := map[string][]repRun{"s1": {{pass: true, cost: 0.02}, {cost: 0.02}}}
	c := compare(t, aSpec, bSpec, CompareOptions{Boot: 50})
	if !math.IsNaN(c.A.CostPerPass) {
		t.Errorf("A cost per pass = %v, want undefined", c.A.CostPerPass)
	}
	if !math.IsNaN(c.CostRatio) || !math.IsNaN(c.CostRatioLo) {
		t.Errorf("cost ratio = %v, CI [%v, %v], want undefined", c.CostRatio, c.CostRatioLo, c.CostRatioHi)
	}

	var buf bytes.Buffer
	if err := WriteCompare(&buf, c); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "cost/pass -") {
		t.Errorf("arm A line does not write - for an undefined cost per pass:\n%s", out)
	}
	if !strings.Contains(out, "ratio B/A -") {
		t.Errorf("report does not write - for an undefined ratio:\n%s", out)
	}

	buf.Reset()
	if err := WriteCompareJSON(&buf, c); err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(buf.Bytes(), &obj); err != nil {
		t.Fatal(err)
	}
	arms := obj["arms"].([]any)
	if got := arms[0].(map[string]any)["cost_per_pass"]; got != nil {
		t.Errorf("JSON cost_per_pass of A = %v, want null", got)
	}
	if got := arms[1].(map[string]any)["cost_per_pass"]; got != float64(0.04) {
		t.Errorf("JSON cost_per_pass of B = %v, want 0.04", got)
	}
	if got := obj["cost_ratio"]; got != nil {
		t.Errorf("JSON cost_ratio = %v, want null", got)
	}
	if got := obj["cost_ratio_ci"]; got != nil {
		t.Errorf("JSON cost_ratio_ci = %v, want null", got)
	}
}

// TestCompareMetricCost checks the cost metric: the effect is the mean of the
// per-scenario differences of cost per passed run and the ratio is the ratio
// of the arms' sums.
func TestCompareMetricCost(t *testing.T) {
	aSpec := map[string][]repRun{
		"s1": {{pass: true, cost: 0.02}},
		"s2": {{pass: true, cost: 0.04}},
	}
	bSpec := map[string][]repRun{
		"s1": {{pass: true, cost: 0.03}},
		"s2": {{pass: true, cost: 0.06}},
	}
	c := compare(t, aSpec, bSpec, CompareOptions{Metric: MetricCost, Boot: 100})
	if want := 0.015; !near(c.Effect, want) {
		t.Errorf("cost effect = %v, want %v", c.Effect, want)
	}
	if want := 1.5; !near(c.CostRatio, want) {
		t.Errorf("cost ratio = %v, want %v", c.CostRatio, want)
	}
	if c.Metric != MetricCost {
		t.Errorf("metric = %q, want %q", c.Metric, MetricCost)
	}
	var buf bytes.Buffer
	if err := WriteCompare(&buf, c); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "effect (cost): 0.0150") {
		t.Errorf("report does not name the cost effect:\n%s", buf.String())
	}
}

// TestCompareUnknownMetric checks that a metric the analysis does not know is
// an error, not a silent fallback.
func TestCompareUnknownMetric(t *testing.T) {
	if _, err := CompareArms(Arm{}, Arm{}, CompareOptions{Metric: "speed"}); err == nil {
		t.Error("CompareArms accepted an unknown metric")
	}
}

// TestCompareDefaults checks the defaults of a comparison that did not set its
// options: the pass metric and the default bootstrap.
func TestCompareDefaults(t *testing.T) {
	spec := map[string][]repRun{"s1": pass(1)}
	c := compare(t, spec, spec, CompareOptions{})
	if c.Metric != MetricPass {
		t.Errorf("metric = %q, want %q", c.Metric, MetricPass)
	}
	if c.Boot != DefaultCompareBoot {
		t.Errorf("boot = %d, want %d", c.Boot, DefaultCompareBoot)
	}
	if c.A.Label != "A" || c.B.Label != "B" {
		t.Errorf("labels = %q and %q, want A and B", c.A.Label, c.B.Label)
	}
}

// TestCompareCancelledIgnored checks that a run the harness cancelled is
// neither a pass nor a failure: it is out of the runs, the repetitions and the
// cost of the analysis.
func TestCompareCancelledIgnored(t *testing.T) {
	rows := []Result{
		{Scenario: "s1", Pass: true, Turns: 1},
		{Scenario: "s1", Cancelled: true, Turns: 9},
	}
	c, err := CompareArms(Arm{Rows: rows}, Arm{Rows: rows}, CompareOptions{Boot: 10})
	if err != nil {
		t.Fatal(err)
	}
	if c.A.Runs != 1 || c.A.Passes != 1 || !reflect.DeepEqual(c.A.Reps, []int{1}) {
		t.Errorf("A = %d runs, %d passes, reps %v, want 1 of 1 and [1]", c.A.Runs, c.A.Passes, c.A.Reps)
	}
	// The cancelled run spends 9 turns: only the run that passed is read.
	if c.A.MedianTurns != 1 {
		t.Errorf("A median turns = %v, want 1", c.A.MedianTurns)
	}
}

// TestCompareHumanReport checks the plain table and the summary lines: the
// per-arm summary, the scenarios only one file holds, the sign test, the flaky
// line and the verdict.
func TestCompareHumanReport(t *testing.T) {
	aSpec := map[string][]repRun{
		"both": fail(3),
		"solo": pass(3),
	}
	bSpec := map[string][]repRun{"both": pass(3)}
	c := compare(t, aSpec, bSpec, CompareOptions{Seed: 3, Boot: 50})

	var buf bytes.Buffer
	if err := WriteCompare(&buf, c); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	table, _, _ := strings.Cut(out, "arm A:")
	for _, want := range []string{
		"torno-eval compare: metric pass, bootstrap 50, seed 3\n",
		"A: a.jsonl\nB: b.jsonl\n",
		"SCENARIO",
		"REPS A/B",
		"COST/PASS A",
		"arm A: 2 scenarios, reps 3, 6 runs, pass 50.0%, pass^3 50.0%, cost/pass $0.0200, median turns 0",
		"only in A: 1 scenario (solo)",
		"only in B: none",
		"paired: 1 scenario",
		CostPassNote,
		"sign test: B better 1, A better 0, tie 0, p 1.0000",
		"flaky scenarios: 0",
		"\n" + VerdictDifference + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(table, "solo") {
		t.Errorf("the table holds a scenario only one file ran:\n%s", table)
	}
	if !strings.Contains(table, "both") {
		t.Errorf("the table does not hold the paired scenario:\n%s", table)
	}
}

// TestCompareVerdictNone checks the other verdict line when the interval
// includes 0: it ends with the note that names what the sample cannot see.
func TestCompareVerdictNone(t *testing.T) {
	spec := map[string][]repRun{"s1": {{pass: true, cost: 0.01}, {cost: 0.01}}}
	c := compare(t, spec, spec, CompareOptions{Boot: 20})
	var buf bytes.Buffer
	if err := WriteCompare(&buf, c); err != nil {
		t.Fatal(err)
	}
	want := VerdictNone + " (" + VerdictNoneNote + ")"
	if !strings.HasSuffix(strings.TrimSpace(buf.String()), want) {
		t.Errorf("report does not end with %q:\n%s", want, buf.String())
	}
	if got := verdictLine(VerdictNone); got != want {
		t.Errorf("verdictLine(%q) = %q, want %q", VerdictNone, got, want)
	}
}

// TestVerdictLine checks the verdict as the report writes it: only the verdict
// that detects no difference adds the note on what the sample cannot see, and
// every other verdict stands alone.
func TestVerdictLine(t *testing.T) {
	tests := []struct {
		name    string
		verdict string
		want    string
	}{
		{"a difference", VerdictDifference, VerdictDifference},
		{"no difference", VerdictNone, VerdictNone + " (" + VerdictNoneNote + ")"},
		{"no paired scenario", VerdictNoPaired, VerdictNoPaired},
		{"an undefined interval", VerdictUndefinedCI, VerdictUndefinedCI},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := verdictLine(tt.verdict); got != tt.want {
				t.Errorf("verdictLine(%q) = %q, want %q", tt.verdict, got, tt.want)
			}
		})
	}
}

// TestDetectablePP checks the minimum detectable effect of a report: half the
// width of the 95% interval of the pass effect in percentage points, rounded to
// the nearest point, and undefined when the effect is not a pass rate or the
// interval is undefined.
func TestDetectablePP(t *testing.T) {
	tests := []struct {
		name   string
		metric string
		lo, hi float64
		want   float64
		line   string
	}{
		{
			"half of a ten point interval", MetricPass, 0.05, 0.15, 5,
			"detectable: only effects of about ±5 pp or more",
		},
		{
			"rounded to the nearest point", MetricPass, 0.111, 0.222, 6,
			"detectable: only effects of about ±6 pp or more",
		},
		{
			"an interval of one point", MetricPass, 1, 1, 0,
			"detectable: only effects of about ±0 pp or more",
		},
		{"an undefined interval", MetricPass, math.NaN(), math.NaN(), math.NaN(), ""},
		{"a cost effect has no points", MetricCost, 0.05, 0.15, math.NaN(), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detectablePP(tt.metric, tt.lo, tt.hi)
			switch {
			case math.IsNaN(tt.want) && !math.IsNaN(got):
				t.Errorf("detectablePP(%s, %v, %v) = %v, want it undefined", tt.metric, tt.lo, tt.hi, got)
			case !math.IsNaN(tt.want) && got != tt.want:
				t.Errorf("detectablePP(%s, %v, %v) = %v, want %v", tt.metric, tt.lo, tt.hi, got, tt.want)
			}
			if tt.line != "" {
				if got := detectableText(detectablePP(tt.metric, tt.lo, tt.hi)); got != tt.line {
					t.Errorf("detectableText = %q, want %q", got, tt.line)
				}
			}
		})
	}
}

// TestCompareDetectableLine checks where the detectable line stands in the
// report: after the effect line for the pass metric, and nowhere when the metric
// or the interval has no percentage points to report.
func TestCompareDetectableLine(t *testing.T) {
	tests := []struct {
		name     string
		a, b     map[string][]repRun
		opt      CompareOptions
		wantLine bool
	}{
		{
			name: "the pass effect",
			a: map[string][]repRun{
				"s1": fail(2),
				"s2": {{pass: true, cost: 0.01}, {cost: 0.01}},
			},
			b: map[string][]repRun{
				"s1": pass(2),
				"s2": {{pass: true, cost: 0.01}, {cost: 0.01}},
			},
			opt:      CompareOptions{Boot: 50},
			wantLine: true,
		},
		{
			name: "the cost effect",
			a:    map[string][]repRun{"s1": {{pass: true, cost: 0.01}, {pass: true, cost: 0.02}}},
			b:    map[string][]repRun{"s1": {{pass: true, cost: 0.03}, {pass: true, cost: 0.04}}},
			opt:  CompareOptions{Metric: MetricCost, Boot: 50},
		},
		{
			name: "no paired scenario",
			a:    map[string][]repRun{"s1": fail(2)},
			b:    map[string][]repRun{"s2": pass(2)},
			opt:  CompareOptions{Boot: 50},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := compare(t, tt.a, tt.b, tt.opt)
			var buf bytes.Buffer
			if err := WriteCompare(&buf, c); err != nil {
				t.Fatal(err)
			}
			out := buf.String()
			if !tt.wantLine {
				if strings.Contains(out, "detectable:") {
					t.Errorf("report prints a detectable line without percentage points:\n%s", out)
				}
				return
			}
			effect := strings.Index(out, "effect ("+c.Metric+"):")
			line := detectableText(c.DetectablePP)
			if got := strings.Index(out, line); got < 0 {
				t.Fatalf("report lacks %q:\n%s", line, out)
			} else if got < effect {
				t.Errorf("detectable line %q stands before the effect line:\n%s", line, out)
			}
			if !strings.Contains(out, "95% CI [") || strings.Contains(out, "±- pp") {
				t.Errorf("report renders an undefined detectable effect:\n%s", out)
			}
		})
	}
}

// TestBootstrapText checks the line that counts the valid bootstrap iterations,
// with the note a confidence interval from fewer than 95% of them carries.
func TestBootstrapText(t *testing.T) {
	tests := []struct {
		name        string
		valid, boot int
		want        string
	}{
		{"every iteration", 2000, 2000, "2000 of 2000 iterations valid"},
		{"one invalid iteration", 1999, 2000, "1999 of 2000 iterations valid"},
		{"exactly 95 percent", 1900, 2000, "1900 of 2000 iterations valid"},
		{"fewer than 95 percent", 1899, 2000, "1899 of 2000 iterations valid (CI from a subset)"},
		{"no valid iteration", 0, 20, "0 of 20 iterations valid (CI from a subset)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := bootstrapText(tt.valid, tt.boot); got != tt.want {
				t.Errorf("bootstrapText(%d, %d) = %q, want %q", tt.valid, tt.boot, got, tt.want)
			}
		})
	}
}

// TestCompareBootstrapValidLines checks the two lines that count the valid
// bootstrap iterations: the effect keeps every iteration, and the cost ratio,
// which needs a pass in both arms of a resampled scenario, drops enough of them
// to carry the note.
func TestCompareBootstrapValidLines(t *testing.T) {
	aSpec := map[string][]repRun{
		"s1": {{pass: true, cost: 0.01}, {cost: 0.01}, {cost: 0.01}},
		"s2": {{pass: true, cost: 0.02}, {cost: 0.02}, {cost: 0.02}},
	}
	bSpec := map[string][]repRun{
		"s1": {{pass: true, cost: 0.03}, {cost: 0.03}, {cost: 0.03}},
		"s2": {{pass: true, cost: 0.04}, {cost: 0.04}, {cost: 0.04}},
	}
	opt := CompareOptions{Boot: 100, Seed: 3}
	c := compare(t, aSpec, bSpec, opt)
	if c.EffectN != opt.Boot {
		t.Errorf("effect iterations = %d of %d, want every iteration", c.EffectN, opt.Boot)
	}
	if c.CostRatioN >= opt.Boot*95/100 {
		t.Errorf("cost ratio iterations = %d of %d, want fewer than 95%%", c.CostRatioN, opt.Boot)
	}

	var buf bytes.Buffer
	if err := WriteCompare(&buf, c); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"bootstrap: " + bootstrapText(c.EffectN, c.Boot) + "\n",
		"bootstrap: cost ratio " + bootstrapText(c.CostRatioN, c.Boot) + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "bootstrap: 100 of 100 iterations valid\n") {
		t.Errorf("the effect line carries a note it should not:\n%s", out)
	}
}

// TestCompareVerdictInconclusive checks the two verdicts of a comparison that
// reaches no conclusion: two files that share no scenario, and paired scenarios
// whose cost per passed run is defined in neither arm, so the bootstrap defines
// no interval.
func TestCompareVerdictInconclusive(t *testing.T) {
	tests := []struct {
		name   string
		a, b   map[string][]repRun
		opt    CompareOptions
		want   string
		paired int
	}{
		{
			name: "no paired scenarios",
			a:    map[string][]repRun{"s1": pass(1)},
			b:    map[string][]repRun{"s2": pass(1)},
			want: VerdictNoPaired,
		},
		{
			name:   "CI undefined",
			a:      map[string][]repRun{"s1": fail(2)},
			b:      map[string][]repRun{"s1": fail(2)},
			opt:    CompareOptions{Metric: MetricCost, Boot: 20},
			want:   VerdictUndefinedCI,
			paired: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := compare(t, tt.a, tt.b, tt.opt)
			if len(c.Paired) != tt.paired {
				t.Fatalf("paired = %d scenarios, want %d", len(c.Paired), tt.paired)
			}
			if c.Verdict != tt.want {
				t.Errorf("verdict = %q, want %q", c.Verdict, tt.want)
			}
			var buf bytes.Buffer
			if err := WriteCompare(&buf, c); err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(strings.TrimSpace(buf.String()), tt.want) {
				t.Errorf("report does not end with %q:\n%s", tt.want, buf.String())
			}
		})
	}
}

// TestCompareJSON checks the --json object: one line with every number of the
// analysis, null where the data does not define one.
func TestCompareJSON(t *testing.T) {
	aSpec := map[string][]repRun{
		"s1": fail(2),
		"s2": fail(2),
	}
	bSpec := map[string][]repRun{
		"s1": pass(2),
		"s2": pass(2),
	}
	c := compare(t, aSpec, bSpec, CompareOptions{Seed: 5, Boot: 10})
	var buf bytes.Buffer
	if err := WriteCompareJSON(&buf, c); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(strings.TrimSpace(buf.String()), "\n"); n != 0 {
		t.Errorf("the JSON object spans %d extra lines, want one line", n)
	}
	var obj map[string]any
	if err := json.Unmarshal(buf.Bytes(), &obj); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"metric": "pass", "boot": float64(10), "seed": float64(5),
		"paired": float64(2), "flaky_scenarios": float64(0),
		"verdict":                     VerdictDifference,
		"effect_valid_iterations":     float64(10),
		"cost_ratio_valid_iterations": float64(0),
		"detectable_pp":               float64(0),
	}
	for k, v := range want {
		if got := obj[k]; !reflect.DeepEqual(got, v) {
			t.Errorf("%s = %v, want %v", k, got, v)
		}
	}
	arms := obj["arms"].([]any)
	a := arms[0].(map[string]any)
	if a["label"] != "A" || a["file"] != "a.jsonl" || a["runs"] != float64(4) || a["passes"] != float64(0) {
		t.Errorf("arm A = %v", a)
	}
	if !reflect.DeepEqual(a["reps"], []any{float64(2)}) {
		t.Errorf("arm A reps = %v, want [2]", a["reps"])
	}
	if a["pass_rate"] != float64(0) || a["pass_k"] != float64(0) {
		t.Errorf("arm A = %v, want a pass rate of 0 and a pass^2 of 0", a)
	}
	b := arms[1].(map[string]any)
	if b["pass_k"] != float64(1) || b["pass_rate"] != float64(1) {
		t.Errorf("arm B = %v, want every run passed", b)
	}
	ci, ok := obj["effect_ci"].([]any)
	if !ok || len(ci) != 2 {
		t.Fatalf("effect_ci = %v, want a two-sided interval", obj["effect_ci"])
	}
	if obj["effect"] != float64(1) || ci[0] != float64(1) || ci[1] != float64(1) {
		t.Errorf("effect %v CI %v, want 1 and [1, 1]", obj["effect"], ci)
	}
	sign := obj["sign"].(map[string]any)
	if sign["b_better"] != float64(2) || sign["a_better"] != float64(0) || sign["tie"] != float64(0) {
		t.Errorf("sign = %v", sign)
	}
	if p := sign["p"].(float64); !near(p, 0.5) {
		t.Errorf("sign p = %v, want 0.5", p)
	}
	scenarios := obj["scenarios"].([]any)
	if len(scenarios) != 2 {
		t.Fatalf("scenarios = %d entries, want 2", len(scenarios))
	}
	sc := scenarios[0].(map[string]any)
	for k, want := range map[string]any{
		"scenario": "s1", "reps_a": float64(2), "reps_b": float64(2),
		"passes_a": float64(0), "passes_b": float64(2),
		"pass_rate_a": float64(0), "pass_rate_b": float64(1),
		"diff": float64(1), "flaky": false,
	} {
		if got := sc[k]; !reflect.DeepEqual(got, want) {
			t.Errorf("scenario %s = %v, want %v", k, got, want)
		}
	}
	// s1 has no passed run in A: its cost per pass and its ratio are null.
	if sc["cost_ratio"] != nil || sc["cost_per_pass_a"] != nil {
		t.Errorf("scenario s1 = %v, want null costs in A", sc)
	}
	if sc["cost_per_pass_b"] != float64(0.01) {
		t.Errorf("scenario s1 cost_per_pass_b = %v, want 0.01", sc["cost_per_pass_b"])
	}
}

// TestLoadReport checks reading a result file: the rows and their fields, the
// blank lines, and the errors of a file that is not a report.
func TestLoadReport(t *testing.T) {
	roundTrip := []Result{
		{Scenario: "s1", Pass: true, Turns: 4, FailReason: ""},
		{Scenario: "s1", Pass: false, Turns: 8, FailReason: failMaxTurns},
	}
	roundTrip[0].Usage.CostUSD = 0.0125
	roundTrip[1].Usage.CostUSD = 0.5

	var buf bytes.Buffer
	if err := WriteJSONL(&buf, roundTrip); err != nil {
		t.Fatal(err)
	}
	content := strings.Replace(buf.String(), "\n", "\n\n", 1) // one blank line
	tests := []struct {
		name    string
		content string
		want    []Result
		wantErr string
	}{
		{name: "rows and a blank line", content: content, want: roundTrip},
		{name: "empty file", content: "", wantErr: "no result rows"},
		{name: "a line that is not a row", content: "{\"scenario\":\"s1\"}\nnot json\n", wantErr: "line 2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.jsonl")
			writeFile(t, path, tt.content)
			got, err := LoadReport(path)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("LoadReport = %v, want an error with %q", err, tt.wantErr)
				}
				if !strings.Contains(err.Error(), path) {
					t.Errorf("error %q does not name the file", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("LoadReport = %+v, want %+v", got, tt.want)
			}
		})
	}
	t.Run("missing file", func(t *testing.T) {
		if _, err := LoadReport(filepath.Join(t.TempDir(), "nope.jsonl")); err == nil {
			t.Error("LoadReport accepted a missing file")
		}
	})
}

// TestCompareReports checks the pair of files a comparison is loaded from.
func TestCompareReports(t *testing.T) {
	dir := t.TempDir()
	aPath := filepath.Join(dir, "a.jsonl")
	bPath := filepath.Join(dir, "b.jsonl")
	writeFile(t, aPath, `{"scenario":"s1","pass":false,"turns":3,"cost_usd":0.01}`+"\n")
	writeFile(t, bPath, `{"scenario":"s1","pass":true,"turns":5,"cost_usd":0.02}`+"\n")

	c, err := CompareReports(aPath, bPath, CompareOptions{Boot: 10})
	if err != nil {
		t.Fatal(err)
	}
	if c.A.File != aPath || c.B.File != bPath {
		t.Errorf("files = %q and %q, want the paths they were read from", c.A.File, c.B.File)
	}
	if c.Effect != 1 {
		t.Errorf("effect = %v, want 1", c.Effect)
	}
	if c.A.MedianTurns != 3 || c.B.MedianTurns != 5 {
		t.Errorf("median turns = %v and %v, want 3 and 5", c.A.MedianTurns, c.B.MedianTurns)
	}
}

// TestBinomialTwoSided checks the exact two-sided binomial p-value against
// values computed by hand.
func TestBinomialTwoSided(t *testing.T) {
	tests := []struct {
		name string
		b, a int
		want float64
	}{
		{"no non-tie", 0, 0, 1},
		{"one of one", 1, 0, 1},
		{"all ten", 10, 0, 2.0 / 1024},
		{"two of two", 2, 0, 0.5},
		{"balanced", 4, 4, 1},
		{"eight of ten", 8, 2, 0.109375},
		{"six of ten", 6, 4, 0.75390625},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := binomialTwoSided(tt.b, tt.a); !near(got, tt.want) {
				t.Errorf("binomialTwoSided(%d, %d) = %v, want %v", tt.b, tt.a, got, tt.want)
			}
		})
	}
}

// TestPercentileInterval checks the interval of a known distribution and the
// undefined interval of an empty one.
func TestPercentileInterval(t *testing.T) {
	if lo, hi := percentileInterval(nil); !math.IsNaN(lo) || !math.IsNaN(hi) {
		t.Errorf("interval of nothing = [%v, %v], want undefined", lo, hi)
	}
	vals := make([]float64, 100)
	for i := range vals {
		vals[i] = float64(i)
	}
	if lo, hi := percentileInterval(vals); lo != 2 || hi != 97 {
		t.Errorf("interval = [%v, %v], want [2, 97] of 0..99 (nearest rank)", lo, hi)
	}
}

// TestCompareTexts checks the small renderings of the report: repetitions,
// rates, differences, money and counts.
func TestCompareTexts(t *testing.T) {
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"one repetition count", repsText([]int{3}), "3"},
		{"a range", repsText([]int{2, 3, 4}), "2-4"},
		{"several counts", repsText([]int{1, 3}), "1,3"},
		{"no repetition", repsText(nil), "-"},
		{"rate", rateText(2.0 / 3), "66.7%"},
		{"undefined rate", rateText(math.NaN()), "-"},
		{"difference", diffText(0.5), "+50.0%"},
		{"money", moneyText(0.0175), "$0.0175"},
		{"undefined money", moneyText(math.NaN()), "-"},
		{"ratio", ratioText(1.5), "1.50"},
		{"undefined ratio", ratioText(math.NaN()), "-"},
		{"count", numText(8), "8"},
		{"fractional count", numText(8.5), "8.5"},
		{"undefined count", numText(math.NaN()), "-"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}

// TestCompareCostRatioPairedOnly checks that the cost ratio point estimate is
// taken over the paired scenarios, the population its interval resamples, and
// that a scenario only one file holds does not move it.
func TestCompareCostRatioPairedOnly(t *testing.T) {
	aSpec := map[string][]repRun{
		"s1": {{pass: true, cost: 0.02}},
		"s2": {{pass: true, cost: 0.90}}, // only in A
	}
	bSpec := map[string][]repRun{"s1": {{pass: true, cost: 0.03}}}
	c := compare(t, aSpec, bSpec, CompareOptions{Boot: 100})
	if want := 1.5; !near(c.CostRatio, want) {
		t.Errorf("cost ratio = %v, want %v (s1 only)", c.CostRatio, want)
	}
	if c.CostRatio < c.CostRatioLo || c.CostRatio > c.CostRatioHi {
		t.Errorf("ratio %v outside its CI [%v, %v]", c.CostRatio, c.CostRatioLo, c.CostRatioHi)
	}
}

// TestCompareCostEffectFreeArm checks that a scenario where A cost nothing per
// pass still takes part in the cost effect, in the point estimate and in the
// bootstrap alike.
func TestCompareCostEffectFreeArm(t *testing.T) {
	aSpec := map[string][]repRun{"s1": {{pass: true, cost: 0}}}
	bSpec := map[string][]repRun{"s1": {{pass: true, cost: 0.05}}}
	c := compare(t, aSpec, bSpec, CompareOptions{Metric: MetricCost, Boot: 50})
	if !near(c.Effect, 0.05) || !near(c.EffectLo, 0.05) || !near(c.EffectHi, 0.05) {
		t.Errorf("effect = %v, CI [%v, %v], want 0.05 and [0.05, 0.05]", c.Effect, c.EffectLo, c.EffectHi)
	}
}

// TestCompareSubsetRestricts checks that the Scenarios option keeps only those
// scenarios: a scenario outside the subset takes no part in the arm summary,
// the pairing or the only-in-one-file lists, and the report names the subset
// (T250).
func TestCompareSubsetRestricts(t *testing.T) {
	opt := CompareOptions{Subset: "turns", Scenarios: []string{"s1"}, Boot: 10}
	aSpec := map[string][]repRun{"s1": fail(2), "s2": fail(2)}
	bSpec := map[string][]repRun{"s1": pass(2), "s2": pass(2), "s3": pass(2)}
	c := compare(t, aSpec, bSpec, opt)

	if c.Subset != "turns" {
		t.Errorf("subset = %q, want turns", c.Subset)
	}
	if len(c.Paired) != 1 || c.Paired[0].Scenario != "s1" {
		t.Errorf("paired = %v, want only s1", c.Paired)
	}
	if len(c.OnlyA) != 0 || len(c.OnlyB) != 0 {
		t.Errorf("only in A = %v, only in B = %v, want none: s2 and s3 are outside the subset", c.OnlyA, c.OnlyB)
	}
	if c.A.Scenarios != 1 || c.A.Runs != 2 || c.B.Runs != 2 {
		t.Errorf("arm A = %d scenarios, %d runs; arm B = %d runs, want 1, 2 and 2",
			c.A.Scenarios, c.A.Runs, c.B.Runs)
	}

	var buf bytes.Buffer
	if err := WriteCompare(&buf, c); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "torno-eval compare: subset turns\n") {
		t.Errorf("report does not name the subset:\n%s", out)
	}
	if strings.Contains(out, "s2") || strings.Contains(out, "s3") {
		t.Errorf("report holds a scenario outside the subset:\n%s", out)
	}
}

// TestCompareNoSubsetKeepsEveryScenario checks that a comparison without a
// subset is what it was: every scenario of the two files takes part.
func TestCompareNoSubsetKeepsEveryScenario(t *testing.T) {
	aSpec := map[string][]repRun{"s1": fail(2), "s2": fail(2)}
	bSpec := map[string][]repRun{"s1": pass(2), "s2": pass(2)}
	c := compare(t, aSpec, bSpec, CompareOptions{Boot: 10})
	if c.Subset != "" {
		t.Errorf("subset = %q, want it empty", c.Subset)
	}
	if len(c.Paired) != 2 {
		t.Errorf("paired = %d scenarios, want 2", len(c.Paired))
	}
	var buf bytes.Buffer
	if err := WriteCompare(&buf, c); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "torno-eval compare: subset") {
		t.Errorf("report names a subset it was not given:\n%s", buf.String())
	}
}

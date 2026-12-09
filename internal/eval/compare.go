package eval

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
)

// Metrics of a compare run: the quantity the paired effect measures (R3).
const (
	// MetricPass compares the pass rate of the two arms.
	MetricPass = "pass"
	// MetricCost compares the cost per passed run of the two arms.
	MetricCost = "cost"
)

// Defaults of a compare run.
const (
	// DefaultCompareBoot is the number of bootstrap resamples.
	DefaultCompareBoot = 2000
	// DefaultCompareSeed is the seed of the bootstrap, so an output reproduces.
	DefaultCompareSeed int64 = 1
)

// The verdict lines of a comparison: the effect interval either excludes 0, it
// includes 0, or the data does not define it at all.
const (
	// VerdictDifference is the verdict of an effect interval that excludes 0.
	VerdictDifference = "difference detected"
	// VerdictNone is the verdict of an effect interval that includes 0.
	VerdictNone = "no difference detected (CI includes 0)"
	// VerdictNoPaired is the verdict when the two files share no scenario, so
	// there is nothing to compare.
	VerdictNoPaired = "inconclusive: no paired scenarios"
	// VerdictUndefinedCI is the verdict when the paired scenarios define no
	// effect interval.
	VerdictUndefinedCI = "inconclusive: CI undefined"
	// VerdictNoneNote is what the report adds to the VerdictNone line: an
	// interval that includes 0 does not say the two arms are the same, it says
	// this sample cannot tell them apart.
	VerdictNoneNote = "smaller effects are not visible with this sample"
)

// CostPassNote is the note the report puts by the cost per passed run: the
// per-arm figure and the ratio do not cover the same scenarios.
const CostPassNote = "cost/pass is per arm over every scenario it ran, and per scenario only where that arm solved it; the ratio covers all paired scenarios"

// LoadReport reads the JSONL result file at path: one row per line, as
// WriteJSONL writes them. Blank lines are skipped; a line that is not a JSON
// object, an unreadable file and a file without rows are errors that name the
// file.
func LoadReport(path string) ([]Result, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()

	var (
		rs []Result
		sc = bufio.NewScanner(f)
	)
	sc.Buffer(make([]byte, 0, 64<<10), maxLine)
	for line := 1; sc.Scan(); line++ {
		b := bytes.TrimSpace(sc.Bytes())
		if len(b) == 0 {
			continue
		}
		var row jsonResult
		if err := json.Unmarshal(b, &row); err != nil {
			return nil, fmt.Errorf("%s: line %d: %w", path, line, err)
		}
		res := Result{
			Scenario: row.Scenario, Model: row.Model, Arm: row.Arm, Rep: row.Rep,
			Pass: row.Pass, Cancelled: row.Cancelled,
			Turns: row.Turns, FailReason: row.FailReason,
		}
		res.Usage.CostUSD = row.CostUSD
		rs = append(rs, res)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(rs) == 0 {
		return nil, fmt.Errorf("%s: no result rows", path)
	}
	return rs, nil
}

// Arm is one side of a comparison: the rows of one result file and what names
// it in the output.
type Arm struct {
	// Label names the arm in the output; empty means A or B by position.
	Label string
	// File is the result file the rows came from, for the header.
	File string
	Rows []Result
}

// CompareOptions configures a comparison.
type CompareOptions struct {
	// Metric is the metric of the paired effect: MetricPass (default when
	// empty) or MetricCost.
	Metric string
	// Boot is the number of bootstrap resamples; 0 means DefaultCompareBoot.
	Boot int
	// Seed seeds the bootstrap. 0 is a valid seed; the command line defaults
	// to DefaultCompareSeed.
	Seed int64
	// Subset names the scenario subset the comparison is restricted to, as
	// its report says; empty means the comparison is over every scenario of
	// the two files.
	Subset string
	// Scenarios restricts the comparison to these scenario names: a row of
	// any other scenario takes no part in it. Empty means every scenario.
	Scenarios []string
}

// ArmStats summarises one arm. A value the data does not define is NaN: the
// pass rate, pass^k and the median turns of an arm without runs, and the cost
// per passed run of an arm without passed runs.
type ArmStats struct {
	Label     string
	File      string
	Scenarios int
	// Reps are the distinct repetition counts of the arm's scenarios, in
	// ascending order: how many runs it holds of one scenario (a batch without
	// repetitions has one).
	Reps        []int
	Runs        int
	Passes      int
	PassRate    float64
	PassK       float64
	CostUSD     float64
	CostPerPass float64
	MedianTurns float64
}

// ScenarioDiff is one scenario present in both arms: its runs, pass rate and
// cost per passed run in each arm, and the difference B - A of the metric.
type ScenarioDiff struct {
	Scenario string
	RepsA    int
	RepsB    int
	PassA    float64
	PassB    float64
	// Diff is the pass rate of B minus the pass rate of A.
	Diff    float64
	PassesA int
	PassesB int
	CostA   float64
	CostB   float64
	// CostPerPassA and CostPerPassB are NaN when the arm has no passed run in
	// the scenario.
	CostPerPassA float64
	CostPerPassB float64
	// CostRatio is CostPerPassB / CostPerPassA, NaN when either side is not
	// defined (or A is 0).
	CostRatio float64
	// Flaky reports that the repetitions of the scenario disagree within an
	// arm: they hold both a pass and a failure.
	Flaky bool
}

// SignTest is the sign test over the paired scenarios: how many of them are
// better in B, better in A and tied (pass rates), and the exact two-sided
// binomial p over the non-ties (1 when there is none).
type SignTest struct {
	BBetter int
	ABetter int
	Tie     int
	P       float64
}

// Compare is the paired analysis of two result files of the same scenarios.
type Compare struct {
	Metric string
	Boot   int
	Seed   int64
	// Subset names the scenario subset the comparison is restricted to, empty
	// when it is over every scenario of the two files.
	Subset string
	A, B   ArmStats
	// OnlyA and OnlyB are the scenarios present in one file only, in name
	// order. They are listed in the output and left out of the paired
	// analysis.
	OnlyA []string
	OnlyB []string
	// Paired holds the scenarios present in both files, in name order.
	Paired []ScenarioDiff
	// Effect is the mean of the per-scenario differences B - A of Metric:
	// pass rates in points, or dollars per passed run. NaN when no paired
	// scenario defines it.
	Effect             float64
	EffectLo, EffectHi float64
	// CostRatio is the cost per passed run of B over the one of A, with its
	// interval. Both are NaN when an arm has no passed run.
	CostRatio                float64
	CostRatioLo, CostRatioHi float64
	// EffectN and CostRatioN are how many of the Boot bootstrap iterations
	// defined a value. An iteration that defined none takes no part in the
	// interval, so a CI whose count is below Boot rests on a subset of the
	// resamples.
	EffectN, CostRatioN int
	// DetectablePP is the minimum detectable effect of the pass rate: half the
	// width of the 95% CI of the pass effect, in percentage points, rounded to
	// the nearest point. It is NaN when the metric is not pass — points of a
	// pass rate say nothing about a cost effect — or when the interval is
	// undefined.
	DetectablePP float64
	Sign         SignTest
	// Flaky is how many paired scenarios are flaky within an arm.
	Flaky   int
	Verdict string
}

// CompareReports loads the two result files and compares them.
func CompareReports(aPath, bPath string, opt CompareOptions) (Compare, error) {
	aRows, err := LoadReport(aPath)
	if err != nil {
		return Compare{}, err
	}
	bRows, err := LoadReport(bPath)
	if err != nil {
		return Compare{}, err
	}
	return CompareArms(
		Arm{Label: "A", File: aPath, Rows: aRows},
		Arm{Label: "B", File: bPath, Rows: bRows},
		opt,
	)
}

// CompareArms runs the paired analysis of two arms: the per-arm summary, the
// paired scenarios with their differences, the clustered bootstrap interval of
// the effect and of the cost ratio B/A, the sign test and the verdict (R3).
func CompareArms(a, b Arm, opt CompareOptions) (Compare, error) {
	metric := opt.Metric
	if metric == "" {
		metric = MetricPass
	}
	if metric != MetricPass && metric != MetricCost {
		return Compare{}, fmt.Errorf("unknown metric %q: must be %s or %s", opt.Metric, MetricPass, MetricCost)
	}
	boot := opt.Boot
	if boot <= 0 {
		boot = DefaultCompareBoot
	}
	if a.Label == "" {
		a.Label = "A"
	}
	if b.Label == "" {
		b.Label = "B"
	}
	// A subset restricts the comparison: the rows of every other scenario are
	// left out of both arms, so they are neither paired nor listed as only in
	// one file (T250).
	if len(opt.Scenarios) > 0 {
		a.Rows = filterRows(a.Rows, opt.Scenarios)
		b.Rows = filterRows(b.Rows, opt.Scenarios)
	}

	aBy, bBy := groupRows(a.Rows), groupRows(b.Rows)
	c := Compare{
		Metric: metric, Boot: boot, Seed: opt.Seed, Subset: opt.Subset,
		A: armStats(a.Label, a.File, aBy),
		B: armStats(b.Label, b.File, bBy),
	}
	for _, name := range unionNames(aBy, bBy) {
		ra, inA := aBy[name]
		rb, inB := bBy[name]
		switch {
		case !inA:
			c.OnlyB = append(c.OnlyB, name)
		case !inB:
			c.OnlyA = append(c.OnlyA, name)
		default:
			d := scenarioDiff(name, ra, rb)
			c.Paired = append(c.Paired, d)
			if d.Flaky {
				c.Flaky++
			}
			switch {
			case d.Diff > 0:
				c.Sign.BBetter++
			case d.Diff < 0:
				c.Sign.ABetter++
			default:
				c.Sign.Tie++
			}
		}
	}
	c.Sign.P = binomialTwoSided(c.Sign.BBetter, c.Sign.ABetter)
	c.Effect = pairedEffect(c.Paired, metric)
	c.CostRatio = ratioOfSums(c.Paired)

	effects, ratios := bootstrap(c.Seed, c.Paired, aBy, bBy, boot, metric)
	c.EffectLo, c.EffectHi = percentileInterval(effects)
	c.CostRatioLo, c.CostRatioHi = percentileInterval(ratios)
	c.EffectN, c.CostRatioN = len(effects), len(ratios)
	c.DetectablePP = detectablePP(metric, c.EffectLo, c.EffectHi)
	c.Verdict = verdictFor(len(c.Paired), c.EffectLo, c.EffectHi)
	return c, nil
}

// scenarioRows holds the runs of one scenario in one arm, with their passed
// runs and their cost.
type scenarioRows struct {
	rows   []Result
	passes int
	cost   float64
}

// filterRows keeps the rows whose scenario is one of names, in their order.
func filterRows(rows []Result, names []string) []Result {
	keep := make(map[string]bool, len(names))
	for _, name := range names {
		keep[name] = true
	}
	out := make([]Result, 0, len(rows))
	for _, r := range rows {
		if keep[r.Scenario] {
			out = append(out, r)
		}
	}
	return out
}

// groupRows groups the rows of one arm by scenario, in name order when iterated
// over unionNames. A run the harness cancelled is neither a pass nor a failure
// and takes no part in the comparison, and neither do rows without a scenario.
func groupRows(rows []Result) map[string]*scenarioRows {
	by := make(map[string]*scenarioRows)
	for _, r := range rows {
		if r.Cancelled || r.Scenario == "" {
			continue
		}
		g := by[r.Scenario]
		if g == nil {
			g = &scenarioRows{}
			by[r.Scenario] = g
		}
		g.rows = append(g.rows, r)
		g.cost += r.Usage.CostUSD
		if r.Pass {
			g.passes++
		}
	}
	return by
}

// unionNames returns every scenario of either arm, in name order.
func unionNames(a, b map[string]*scenarioRows) []string {
	names := make([]string, 0, len(a)+len(b))
	for name := range a {
		names = append(names, name)
	}
	for name := range b {
		if _, ok := a[name]; !ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// armStats summarises the scenarios of one arm.
func armStats(label, file string, by map[string]*scenarioRows) ArmStats {
	s := ArmStats{
		Label: label, File: file, Scenarios: len(by),
		PassRate: math.NaN(), PassK: math.NaN(), CostPerPass: math.NaN(), MedianTurns: math.NaN(),
	}
	var (
		turns   []float64
		reps    []int
		allPass int
	)
	for _, g := range by {
		n := len(g.rows)
		s.Runs += n
		s.Passes += g.passes
		s.CostUSD += g.cost
		reps = append(reps, n)
		if g.passes == n {
			allPass++
		}
		for _, r := range g.rows {
			turns = append(turns, float64(r.Turns))
		}
	}
	slices.Sort(reps)
	s.Reps = slices.Compact(reps)
	if s.Runs > 0 {
		s.PassRate = float64(s.Passes) / float64(s.Runs)
		s.MedianTurns = median(turns)
	}
	if s.Scenarios > 0 {
		s.PassK = float64(allPass) / float64(s.Scenarios)
	}
	if s.Passes > 0 {
		s.CostPerPass = s.CostUSD / float64(s.Passes)
	}
	return s
}

// scenarioDiff compares one scenario present in both arms.
func scenarioDiff(name string, a, b *scenarioRows) ScenarioDiff {
	d := ScenarioDiff{
		Scenario: name,
		RepsA:    len(a.rows), RepsB: len(b.rows),
		PassesA: a.passes, PassesB: b.passes,
		CostA: a.cost, CostB: b.cost,
		CostPerPassA: math.NaN(), CostPerPassB: math.NaN(), CostRatio: math.NaN(),
	}
	d.PassA = float64(a.passes) / float64(len(a.rows))
	d.PassB = float64(b.passes) / float64(len(b.rows))
	d.Diff = d.PassB - d.PassA
	if a.passes > 0 {
		d.CostPerPassA = a.cost / float64(a.passes)
	}
	if b.passes > 0 {
		d.CostPerPassB = b.cost / float64(b.passes)
	}
	if !math.IsNaN(d.CostPerPassA) && !math.IsNaN(d.CostPerPassB) && d.CostPerPassA != 0 {
		d.CostRatio = d.CostPerPassB / d.CostPerPassA
	}
	d.Flaky = flaky(a) || flaky(b)
	return d
}

// flaky reports that the repetitions of one scenario in one arm disagree:
// they hold both a pass and a failure.
func flaky(g *scenarioRows) bool {
	return g.passes > 0 && g.passes < len(g.rows)
}

// pairedEffect is the mean of the per-scenario differences B - A of metric. A
// scenario whose cost per passed run is not defined in either arm takes no part
// in the cost effect. It is NaN when no scenario defines it.
func pairedEffect(paired []ScenarioDiff, metric string) float64 {
	if metric == MetricCost {
		var (
			sum float64
			n   int
		)
		for _, d := range paired {
			if math.IsNaN(d.CostPerPassA) || math.IsNaN(d.CostPerPassB) {
				continue
			}
			sum += d.CostPerPassB - d.CostPerPassA
			n++
		}
		if n == 0 {
			return math.NaN()
		}
		return sum / float64(n)
	}
	if len(paired) == 0 {
		return math.NaN()
	}
	var sum float64
	for _, d := range paired {
		sum += d.Diff
	}
	return sum / float64(len(paired))
}

// ratioOfSums is the cost per passed run of B over the one of A on the paired
// scenarios, the same population the bootstrap interval resamples: the ratio of
// the two arms' summed cost over their summed passes (a failing arm pays for its
// failures). It is NaN when an arm has no passed run there or when A spent
// nothing per pass.
func ratioOfSums(paired []ScenarioDiff) float64 {
	var costA, costB float64
	var passA, passB int
	for _, d := range paired {
		costA += d.CostA
		costB += d.CostB
		passA += d.PassesA
		passB += d.PassesB
	}
	if passA == 0 || passB == 0 || costA == 0 {
		return math.NaN()
	}
	return (costB / float64(passB)) / (costA / float64(passA))
}

// bootstrap runs a clustered bootstrap over the paired scenarios: boot
// iterations, each drawing scenarios with replacement and, within every drawn
// scenario, repetitions of each arm with replacement. It returns the effect of
// every iteration (the mean of B - A over the scenarios whose value is defined)
// and the cost per passed run ratio B/A of every iteration (the ratio of the
// resampled sums), skipping the iterations where a ratio is undefined.
func bootstrap(seed int64, paired []ScenarioDiff, aBy, bBy map[string]*scenarioRows, boot int, metric string) (effects, ratios []float64) {
	names := make([]string, len(paired))
	for i, d := range paired {
		names[i] = d.Scenario
	}
	rng := rand.New(rand.NewPCG(uint64(seed), 0))
	for range boot {
		var (
			sum          float64
			n            int
			costA, costB float64
			passA, passB int
		)
		for range names {
			name := names[rng.IntN(len(names))]
			ra := resample(aBy[name].rows, rng)
			rb := resample(bBy[name].rows, rng)
			if v, ok := metricDiff(ra, rb, metric); ok {
				sum += v
				n++
			}
			costA += sumCost(ra)
			costB += sumCost(rb)
			passA += countPasses(ra)
			passB += countPasses(rb)
		}
		if n > 0 {
			effects = append(effects, sum/float64(n))
		}
		// A ratio needs a passed run in both arms; an arm that spent nothing
		// per pass has no ratio either.
		if passA > 0 && passB > 0 && costA > 0 {
			ratios = append(ratios, (costB/float64(passB))/(costA/float64(passA)))
		}
	}
	return effects, ratios
}

// resample draws len(rows) repetitions from rows, with replacement.
func resample(rows []Result, rng *rand.Rand) []Result {
	out := make([]Result, len(rows))
	for i := range out {
		out[i] = rows[rng.IntN(len(rows))]
	}
	return out
}

// metricDiff is the per-scenario difference B - A of metric over the given
// repetitions. The second result is false when the cost per passed run is not
// defined: an arm had no passed run in the resampled repetitions.
func metricDiff(ra, rb []Result, metric string) (float64, bool) {
	if metric == MetricCost {
		ca, oka := costPerPass(ra)
		cb, okb := costPerPass(rb)
		if !oka || !okb {
			return 0, false
		}
		return cb - ca, true
	}
	return passRate(rb) - passRate(ra), true
}

// passRate is the fraction of passed runs.
func passRate(rows []Result) float64 {
	return float64(countPasses(rows)) / float64(len(rows))
}

// costPerPass is the total cost of the runs over its passed runs, and whether
// it is defined (a run without a pass costs nothing per pass).
func costPerPass(rows []Result) (float64, bool) {
	passes := countPasses(rows)
	if passes == 0 {
		return 0, false
	}
	return sumCost(rows) / float64(passes), true
}

// countPasses is how many of the runs passed.
func countPasses(rows []Result) int {
	n := 0
	for _, r := range rows {
		if r.Pass {
			n++
		}
	}
	return n
}

// sumCost is the total cost of the runs.
func sumCost(rows []Result) float64 {
	var sum float64
	for _, r := range rows {
		sum += r.Usage.CostUSD
	}
	return sum
}

// percentileInterval is the 95% percentile interval of the values, both bounds
// NaN when there is none.
func percentileInterval(vals []float64) (float64, float64) {
	if len(vals) == 0 {
		return math.NaN(), math.NaN()
	}
	sorted := slices.Clone(vals)
	slices.Sort(sorted)
	return percentile(sorted, 0.025), percentile(sorted, 0.975)
}

// percentile is the value at the p quantile of the sorted values, by nearest
// rank.
func percentile(sorted []float64, p float64) float64 {
	i := min(max(int(p*float64(len(sorted))), 0), len(sorted)-1)
	return sorted[i]
}

// verdictFor is the verdict of a comparison: no paired scenario leaves nothing
// to compare, an interval the paired scenarios do not define detects nothing,
// and a difference is detected when the interval excludes 0.
func verdictFor(paired int, lo, hi float64) string {
	switch {
	case paired == 0:
		return VerdictNoPaired
	case math.IsNaN(lo) || math.IsNaN(hi):
		return VerdictUndefinedCI
	case lo > 0 || hi < 0:
		return VerdictDifference
	}
	return VerdictNone
}

// detectablePP is the minimum detectable effect of the pass metric: half the
// width of the 95% interval of the effect, in percentage points, rounded to the
// nearest point. It is NaN when the metric is not the pass rate or when the
// interval is undefined.
func detectablePP(metric string, lo, hi float64) float64 {
	if metric != MetricPass || math.IsNaN(lo) || math.IsNaN(hi) {
		return math.NaN()
	}
	return math.Round(100 * (hi - lo) / 2)
}

// detectableText renders the minimum detectable effect: an effect of that size
// in percentage points is the smallest this sample can see.
func detectableText(pp float64) string {
	return "detectable: only effects of about ±" + numText(pp) + " pp or more"
}

// bootstrapText renders how many of the boot iterations defined a value, with a
// note when the interval rests on fewer than 95% of them.
func bootstrapText(valid, boot int) string {
	s := strconv.Itoa(valid) + " of " + strconv.Itoa(boot) + " iterations valid"
	if valid*100 < boot*95 {
		s += " (CI from a subset)"
	}
	return s
}

// median is the median of the values, NaN when there is none.
func median(xs []float64) float64 {
	if len(xs) == 0 {
		return math.NaN()
	}
	sorted := slices.Clone(xs)
	slices.Sort(sorted)
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

// binomialTwoSided is the exact two-sided binomial p-value of b successes in
// b+a trials with p = 0.5: 2 * P(X <= min(b, a)), capped at 1. There is no
// test to run without a non-tie, so it is 1.
func binomialTwoSided(b, a int) float64 {
	n := b + a
	if n == 0 {
		return 1
	}
	k := min(b, a)
	var tail float64
	for i := 0; i <= k; i++ {
		tail += binomialCoefficient(n, i) * math.Pow(0.5, float64(n))
	}
	return math.Min(1, 2*tail)
}

// binomialCoefficient is C(n, k), 0 outside the range.
func binomialCoefficient(n, k int) float64 {
	if k < 0 || k > n {
		return 0
	}
	k = min(k, n-k)
	c := 1.0
	for i := range k {
		c = c * float64(n-i) / float64(i+1)
	}
	return c
}

// WriteCompare writes the human report of a comparison: one row per paired
// scenario, the per-arm summary, the scenarios only one file holds, the paired
// effect and the cost ratio with their intervals, the minimum detectable effect
// of the pass rate, the bootstrap iterations that were valid, the note on what
// the cost per passed run covers, the sign test, the number of flaky scenarios
// and the verdict. The verdict of a comparison that detects no difference names
// what the sample could not see. A comparison restricted to a subset opens with
// the line that names it.
func WriteCompare(w io.Writer, c Compare) error {
	var buf bytes.Buffer
	if c.Subset != "" {
		fmt.Fprintf(&buf, "torno-eval compare: subset %s\n", c.Subset)
	}
	fmt.Fprintf(&buf, "torno-eval compare: metric %s, bootstrap %d, seed %d\n", c.Metric, c.Boot, c.Seed)
	fmt.Fprintf(&buf, "A: %s\nB: %s\n\n", c.A.File, c.B.File)

	tw := tabwriter.NewWriter(&buf, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SCENARIO\tREPS A/B\tPASS A\tPASS B\tDIFF\tFLAKY\tCOST/PASS A\tCOST/PASS B\tRATIO")
	for _, d := range c.Paired {
		fmt.Fprintf(tw, "%s\t%d/%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			d.Scenario, d.RepsA, d.RepsB,
			passText(d.PassesA, d.RepsA), passText(d.PassesB, d.RepsB),
			diffText(d.Diff), yesNo(d.Flaky),
			moneyText(d.CostPerPassA), moneyText(d.CostPerPassB), ratioText(d.CostRatio))
	}
	tw.Flush()

	fmt.Fprintln(&buf, "arm "+c.A.Label+": "+armLine(c.A))
	fmt.Fprintln(&buf, "arm "+c.B.Label+": "+armLine(c.B))
	fmt.Fprintln(&buf, "only in "+c.A.Label+": "+onlyLine(c.OnlyA))
	fmt.Fprintln(&buf, "only in "+c.B.Label+": "+onlyLine(c.OnlyB))
	fmt.Fprintf(&buf, "paired: %s\n", plural(len(c.Paired), "scenario"))
	fmt.Fprintf(&buf, "effect (%s): %s, 95%% CI [%s, %s]\n",
		c.Metric, effectText(c.Effect), effectText(c.EffectLo), effectText(c.EffectHi))
	if !math.IsNaN(c.DetectablePP) {
		fmt.Fprintln(&buf, detectableText(c.DetectablePP))
	}
	fmt.Fprintf(&buf, "bootstrap: %s\n", bootstrapText(c.EffectN, c.Boot))
	fmt.Fprintf(&buf, "bootstrap: cost ratio %s\n", bootstrapText(c.CostRatioN, c.Boot))
	fmt.Fprintf(&buf, "cost/pass %s %s, %s %s, ratio %s/%s %s, 95%% CI [%s, %s]\n",
		c.A.Label, moneyText(c.A.CostPerPass), c.B.Label, moneyText(c.B.CostPerPass),
		c.B.Label, c.A.Label, ratioText(c.CostRatio),
		ratioText(c.CostRatioLo), ratioText(c.CostRatioHi))
	fmt.Fprintln(&buf, CostPassNote)
	fmt.Fprintf(&buf, "sign test: %s better %d, %s better %d, tie %d, p %.4f\n",
		c.B.Label, c.Sign.BBetter, c.A.Label, c.Sign.ABetter, c.Sign.Tie, c.Sign.P)
	fmt.Fprintf(&buf, "flaky scenarios: %d\n\n", c.Flaky)
	fmt.Fprintln(&buf, verdictLine(c.Verdict))

	_, err := w.Write(buf.Bytes())
	return err
}

// verdictLine is the verdict as the report writes it: a comparison that detects
// no difference adds what this sample cannot see.
func verdictLine(verdict string) string {
	if verdict == VerdictNone {
		return verdict + " (" + VerdictNoneNote + ")"
	}
	return verdict
}

// armLine is the summary of one arm: scenarios, repetitions, runs, pass rate,
// pass^k, cost per passed run and median turns.
func armLine(s ArmStats) string {
	return fmt.Sprintf("%d scenarios, reps %s, %d runs, pass %s, %s, cost/pass %s, median turns %s",
		s.Scenarios, repsText(s.Reps), s.Runs, rateText(s.PassRate),
		passKText(s), moneyText(s.CostPerPass), numText(s.MedianTurns))
}

// passKText is the pass^k of one arm: the fraction of its scenarios where every
// repetition passed, with k named when the arm ran every scenario the same
// number of times.
func passKText(s ArmStats) string {
	k := "^k"
	if len(s.Reps) == 1 {
		k = "^" + strconv.Itoa(s.Reps[0])
	}
	return "pass" + k + " " + rateText(s.PassK)
}

// repsText renders the distinct repetition counts of an arm: 3, 2-3 or 1,3.
func repsText(reps []int) string {
	switch len(reps) {
	case 0:
		return "-"
	case 1:
		return strconv.Itoa(reps[0])
	}
	if reps[len(reps)-1]-reps[0] == len(reps)-1 {
		return strconv.Itoa(reps[0]) + "-" + strconv.Itoa(reps[len(reps)-1])
	}
	parts := make([]string, len(reps))
	for i, n := range reps {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ",")
}

// onlyLine lists the scenarios one file holds alone.
func onlyLine(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return fmt.Sprintf("%s (%s)", plural(len(names), "scenario"), strings.Join(names, ", "))
}

// passText renders the passed runs out of the repetitions of a scenario.
func passText(passes, reps int) string {
	return fmt.Sprintf("%d/%d %s", passes, reps, rateText(float64(passes)/float64(reps)))
}

// rateText renders a fraction as a percentage with one decimal, "-" when it is
// not defined.
func rateText(rate float64) string {
	if math.IsNaN(rate) {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", 100*rate)
}

// diffText renders a difference of pass rates in percentage points, signed.
func diffText(diff float64) string {
	if math.IsNaN(diff) {
		return "-"
	}
	return fmt.Sprintf("%+.1f%%", 100*diff)
}

// effectText renders an effect, NaN as "-".
func effectText(x float64) string {
	if math.IsNaN(x) {
		return "-"
	}
	return fmt.Sprintf("%.4f", x)
}

// moneyText renders a dollar amount with four decimals, "-" when it is not
// defined.
func moneyText(x float64) string {
	if math.IsNaN(x) {
		return "-"
	}
	return fmt.Sprintf("$%.4f", x)
}

// ratioText renders a ratio with two decimals, "-" when it is not defined.
func ratioText(x float64) string {
	if math.IsNaN(x) {
		return "-"
	}
	return fmt.Sprintf("%.2f", x)
}

// numText renders a count that may be fractional, "-" when it is not defined.
func numText(x float64) string {
	if math.IsNaN(x) {
		return "-"
	}
	return strconv.FormatFloat(x, 'g', -1, 64)
}

// yesNo renders a flag as yes or no.
func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// compareJSON is the object of --json: every number of the analysis, with null
// for a value the data does not define.
type compareJSON struct {
	Metric    string         `json:"metric"`
	Boot      int            `json:"boot"`
	Seed      int64          `json:"seed"`
	Arms      []armJSON      `json:"arms"`
	OnlyA     []string       `json:"only_a"`
	OnlyB     []string       `json:"only_b"`
	Paired    int            `json:"paired"`
	Scenarios []scenarioJSON `json:"scenarios"`
	Effect    *float64       `json:"effect"`
	EffectCI  []float64      `json:"effect_ci"`
	// EffectValidIterations and CostRatioValidIterations are how many of the
	// boot iterations defined the effect and the cost ratio; the rest are out of
	// their intervals, which then rest on a subset of the resamples.
	EffectValidIterations    int       `json:"effect_valid_iterations"`
	CostRatioValidIterations int       `json:"cost_ratio_valid_iterations"`
	DetectablePP             *float64  `json:"detectable_pp"`
	CostRatio                *float64  `json:"cost_ratio"`
	CostRatioCI              []float64 `json:"cost_ratio_ci"`
	Sign                     signJSON  `json:"sign"`
	Flaky                    int       `json:"flaky_scenarios"`
	Verdict                  string    `json:"verdict"`
}

// armJSON is one arm of the JSON object.
type armJSON struct {
	Label       string   `json:"label"`
	File        string   `json:"file"`
	Scenarios   int      `json:"scenarios"`
	Reps        []int    `json:"reps"`
	Runs        int      `json:"runs"`
	Passes      int      `json:"passes"`
	PassRate    *float64 `json:"pass_rate"`
	PassK       *float64 `json:"pass_k"`
	CostUSD     float64  `json:"cost_usd"`
	CostPerPass *float64 `json:"cost_per_pass"`
	MedianTurns *float64 `json:"median_turns"`
}

// scenarioJSON is one paired scenario of the JSON object.
type scenarioJSON struct {
	Scenario     string   `json:"scenario"`
	RepsA        int      `json:"reps_a"`
	RepsB        int      `json:"reps_b"`
	PassesA      int      `json:"passes_a"`
	PassesB      int      `json:"passes_b"`
	PassA        float64  `json:"pass_rate_a"`
	PassB        float64  `json:"pass_rate_b"`
	Diff         float64  `json:"diff"`
	CostA        float64  `json:"cost_usd_a"`
	CostB        float64  `json:"cost_usd_b"`
	CostPerPassA *float64 `json:"cost_per_pass_a"`
	CostPerPassB *float64 `json:"cost_per_pass_b"`
	CostRatio    *float64 `json:"cost_ratio"`
	Flaky        bool     `json:"flaky"`
}

// signJSON is the sign test of the JSON object.
type signJSON struct {
	BBetter int     `json:"b_better"`
	ABetter int     `json:"a_better"`
	Tie     int     `json:"tie"`
	P       float64 `json:"p"`
}

// WriteCompareJSON writes the comparison as one JSON object with every number,
// null for a value the data does not define. The valid iterations are numbers,
// not the note the report adds, so a consumer can judge the interval itself.
func WriteCompareJSON(w io.Writer, c Compare) error {
	obj := compareJSON{
		Metric: c.Metric, Boot: c.Boot, Seed: c.Seed,
		Arms:  []armJSON{armOf(c.A), armOf(c.B)},
		OnlyA: nonNil(c.OnlyA), OnlyB: nonNil(c.OnlyB),
		Paired:                   len(c.Paired),
		Effect:                   optional(c.Effect),
		EffectValidIterations:    c.EffectN,
		CostRatioValidIterations: c.CostRatioN,
		DetectablePP:             optional(c.DetectablePP),
		CostRatio:                optional(c.CostRatio),
		Sign:                     signJSON{BBetter: c.Sign.BBetter, ABetter: c.Sign.ABetter, Tie: c.Sign.Tie, P: c.Sign.P},
		Flaky:                    c.Flaky, Verdict: c.Verdict,
	}
	for _, d := range c.Paired {
		obj.Scenarios = append(obj.Scenarios, scenarioJSON{
			Scenario: d.Scenario, RepsA: d.RepsA, RepsB: d.RepsB,
			PassesA: d.PassesA, PassesB: d.PassesB,
			PassA: d.PassA, PassB: d.PassB, Diff: d.Diff,
			CostA: d.CostA, CostB: d.CostB,
			CostPerPassA: optional(d.CostPerPassA), CostPerPassB: optional(d.CostPerPassB),
			CostRatio: optional(d.CostRatio), Flaky: d.Flaky,
		})
	}
	obj.EffectCI = optionalPair(c.EffectLo, c.EffectHi)
	obj.CostRatioCI = optionalPair(c.CostRatioLo, c.CostRatioHi)
	if err := json.NewEncoder(w).Encode(obj); err != nil {
		return fmt.Errorf("write compare json: %w", err)
	}
	return nil
}

// armOf is the JSON form of one arm.
func armOf(s ArmStats) armJSON {
	return armJSON{
		Label: s.Label, File: s.File, Scenarios: s.Scenarios, Reps: nonNil(s.Reps),
		Runs: s.Runs, Passes: s.Passes,
		PassRate: optional(s.PassRate), PassK: optional(s.PassK),
		CostUSD: s.CostUSD, CostPerPass: optional(s.CostPerPass),
		MedianTurns: optional(s.MedianTurns),
	}
}

// optional is x as a JSON number, nil when it is not defined.
func optional(x float64) *float64 {
	if math.IsNaN(x) {
		return nil
	}
	return &x
}

// optionalPair is a two-sided interval, nil when it is not defined.
func optionalPair(lo, hi float64) []float64 {
	if math.IsNaN(lo) || math.IsNaN(hi) {
		return nil
	}
	return []float64{lo, hi}
}

// nonNil is the slice as a non-nil slice, so an empty list is [] and never
// null.
func nonNil[T any](xs []T) []T {
	if xs == nil {
		return []T{}
	}
	return xs
}

#!/usr/bin/env bash
# Hidden checks for the dep-resolver scenario.
# torno-eval-canary-a072ba68-5236-4776-a9d7-76197e5615b5
# Runs in the directory that holds the candidate's module.
set -euo pipefail

go build ./...

cat > deps_hidden_test.go <<'EOF'
package deps

import (
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

// hg builds a graph from lines such as "a: b c" (Add) and "a ~ b c" (Want).
func hg(lines ...string) *Graph {
	g := New()
	for _, line := range lines {
		if name, rest, ok := strings.Cut(line, ":"); ok {
			g.Add(strings.TrimSpace(name), strings.Fields(rest)...)
		} else if name, rest, ok := strings.Cut(line, "~"); ok {
			g.Want(strings.TrimSpace(name), strings.Fields(rest)...)
		}
	}
	return g
}

func hjoin(names []string) string { return strings.Join(names, " ") }

func TestHiddenPlanOrder(t *testing.T) {
	tests := []struct {
		name    string
		lines   []string
		targets []string
		want    string
	}{
		{"one", []string{"a:"}, []string{"a"}, "a"},
		{"chain", []string{"a: b", "b: c", "c:"}, []string{"a"}, "c b a"},
		{"smallest ready first, not depth first", []string{"a: d", "b:", "c:", "d:"}, []string{"a", "b", "c"}, "b c d a"},
		{"diamond", []string{"top: left right", "left: base", "right: base", "base:"}, []string{"top"}, "base left right top"},
		{"only what is reached", []string{"a: b", "b:", "x: y", "y:"}, []string{"a"}, "b a"},
		{"duplicate targets", []string{"a: b", "b:"}, []string{"a", "a", "b", "a"}, "b a"},
		{"target is also a dependency", []string{"a: b", "b:", "c:"}, []string{"c", "b", "a"}, "b a c"},
		{"upper case first", []string{"a:", "B:", "c: a B"}, []string{"c"}, "B a c"},
		{"prefix order", []string{"a1:", "a:", "z: a1 a"}, []string{"z"}, "a a1 z"},
		{"independent items sort", []string{"m:", "k:", "z:", "b:"}, []string{"z", "m", "b", "k"}, "b k m z"},
		{"a late small name waits for its dependency", []string{"a: z", "b:", "c:", "z:"}, []string{"a", "b", "c"}, "b c z a"},
		{"a freed small name goes at once", []string{"b: y", "a: b", "y:", "c:"}, []string{"a", "c"}, "c y b a"},
		{"repeated Add adds up", []string{"a: b", "a: c", "a: b", "b:", "c:"}, []string{"a"}, "b c a"},
		{"Add with no requirements keeps them", []string{"a: b", "a:", "b:"}, []string{"a"}, "b a"},
		{"no targets", []string{"a:"}, nil, ""},
		{"empty graph, no targets", nil, nil, ""},
		{"wide", []string{"r: e d c b a", "a:", "b:", "c:", "d:", "e:"}, []string{"r"}, "a b c d e r"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := hg(tt.lines...).Plan(tt.targets...)
			if err != nil {
				t.Fatalf("Plan error: %v", err)
			}
			if hjoin(got) != tt.want {
				t.Fatalf("Plan = %q, want %q", hjoin(got), tt.want)
			}
		})
	}
}

func TestHiddenOptional(t *testing.T) {
	tests := []struct {
		name    string
		lines   []string
		targets []string
		want    string
	}{
		{"wanted item in the plan goes first", []string{"a:", "b:", "a ~ b"}, []string{"a", "b"}, "b a"},
		{"wanted item not in the plan is not added", []string{"a:", "b:", "a ~ b"}, []string{"a"}, "a"},
		{"wanted item reached through a requirement", []string{"a: c", "c: b", "b:", "a ~ b", "c ~ a"}, []string{"a"}, "b c a"},
		{"undefined wanted item is ignored", []string{"a:", "a ~ ghost"}, []string{"a"}, "a"},
		{"Want does not define the wanting name", []string{"b:", "ghost ~ b"}, []string{"b"}, "b"},
		{"want on itself is ignored", []string{"a:", "a ~ a"}, []string{"a"}, "a"},
		{"dropped when the wanted item requires the wanter", []string{"a:", "b: a", "a ~ b"}, []string{"a", "b"}, "a b"},
		{"dropped through a longer hard path", []string{"a:", "b: c", "c: a", "a ~ b"}, []string{"b"}, "a c b"},
		{"mutual wants keep the first pair", []string{"a:", "b:", "a ~ b", "b ~ a"}, []string{"a", "b"}, "b a"},
		{"mutual wants, other order of calls", []string{"b ~ a", "a ~ b", "a:", "b:"}, []string{"b", "a"}, "b a"},
		{"a cycle of wants keeps what does not close it", []string{"a:", "b:", "c:", "a ~ b", "b ~ c", "c ~ a"}, []string{"a", "b", "c"}, "c b a"},
		{"a kept want blocks a later one through it", []string{"a:", "b:", "c:", "a ~ b", "b ~ c", "c ~ b"}, []string{"c", "b", "a"}, "c b a"},
		{"want changes the order of free items", []string{"a:", "b:", "c:", "a ~ c"}, []string{"a", "b", "c"}, "b c a"},
		{"want pulls an item before a smaller one", []string{"m:", "a:", "z:", "m ~ z", "a ~ m"}, []string{"a", "m", "z"}, "z m a"},
		{"want and require together", []string{"a: b", "b:", "a ~ b"}, []string{"a"}, "b a"},
		{"wants repeated", []string{"a:", "b:", "a ~ b", "a ~ b b"}, []string{"a", "b"}, "b a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := hg(tt.lines...).Plan(tt.targets...)
			if err != nil {
				t.Fatalf("Plan error: %v", err)
			}
			if hjoin(got) != tt.want {
				t.Fatalf("Plan = %q, want %q", hjoin(got), tt.want)
			}
		})
	}
}

func TestHiddenMissing(t *testing.T) {
	tests := []struct {
		name    string
		lines   []string
		targets []string
		want    MissingError
	}{
		{"target", []string{"a:"}, []string{"x"}, MissingError{"", "x"}},
		{"smallest target", []string{"a:"}, []string{"y", "x"}, MissingError{"", "x"}},
		{"requirement", []string{"a: b"}, []string{"a"}, MissingError{"a", "b"}},
		{"deep requirement", []string{"a: b", "b: c", "c: d"}, []string{"a"}, MissingError{"c", "d"}},
		{"smallest item first", []string{"a: m", "b: n", "c: a b"}, []string{"c"}, MissingError{"a", "m"}},
		{"smallest required of one item", []string{"a: z y"}, []string{"a"}, MissingError{"a", "y"}},
		{"a missing target wins over a missing requirement", []string{"a: b"}, []string{"a", "zz"}, MissingError{"", "zz"}},
		{"a want is not a requirement", []string{"a: b", "b:"}, []string{"a", "q"}, MissingError{"", "q"}},
		{"missing wins over a cycle", []string{"a: b", "b: a c"}, []string{"a"}, MissingError{"b", "c"}},
		{"empty graph", nil, []string{"a"}, MissingError{"", "a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan, err := hg(tt.lines...).Plan(tt.targets...)
			if plan != nil {
				t.Errorf("Plan = %v with an error, want nil", plan)
			}
			var me *MissingError
			if !errors.As(err, &me) {
				t.Fatalf("error = %v, want a *MissingError", err)
			}
			if *me != tt.want {
				t.Errorf("MissingError = %+v, want %+v", *me, tt.want)
			}
			if !errors.Is(err, ErrMissing) || errors.Is(err, ErrCycle) {
				t.Errorf("errors.Is: ErrMissing=%v ErrCycle=%v", errors.Is(err, ErrMissing), errors.Is(err, ErrCycle))
			}
			if _, lerr := hg(tt.lines...).Levels(tt.targets...); !errors.As(lerr, &me) || *me != tt.want {
				t.Errorf("Levels error = %v, want the same MissingError", lerr)
			}
		})
	}
}

func TestHiddenMissingNotReached(t *testing.T) {
	g := hg("a: b", "b:", "x: ghost", "w ~ ghost", "a ~ phantom")
	got, err := g.Plan("a")
	if err != nil || hjoin(got) != "b a" {
		t.Fatalf("Plan = %v, %v, want b a", got, err)
	}
	g.Add("ghost")
	if got, err := g.Plan("x"); err != nil || hjoin(got) != "ghost x" {
		t.Fatalf("Plan(x) after Add = %v, %v", got, err)
	}
}

func TestHiddenCycles(t *testing.T) {
	tests := []struct {
		name    string
		lines   []string
		targets []string
		want    string
	}{
		{"self", []string{"a: a"}, []string{"a"}, "a a"},
		{"two", []string{"a: b", "b: a"}, []string{"a"}, "a b a"},
		{"two entered from b", []string{"a: b", "b: a"}, []string{"b"}, "a b a"},
		{"three", []string{"a: b", "b: c", "c: a"}, []string{"a"}, "a b c a"},
		{"three entered from c", []string{"a: b", "b: c", "c: a"}, []string{"c"}, "a b c a"},
		{"entered through a name that is not on it", []string{"x: b", "b: c", "c: b"}, []string{"x"}, "b c b"},
		{"smallest name on a cycle, not the first met", []string{"z: m", "m: c", "c: m", "a: z"}, []string{"a"}, "c m c"},
		{"shortest through the start", []string{"a: b c", "b: a", "c: d", "d: a"}, []string{"a"}, "a b a"},
		{"shortest even when it needs a larger name", []string{"a: b c", "b: d", "d: e", "e: a", "c: a"}, []string{"a"}, "a c a"},
		{"smallest among the shortest", []string{"a: c b", "b: a", "c: a"}, []string{"a"}, "a b a"},
		{"smallest among the shortest, three long", []string{"a: c b", "b: e d", "c: f", "d: a", "e: a", "f: a"}, []string{"a"}, "a b d a"},
		{"smallest by a later element", []string{"a: b c", "b: d e", "c: e", "d: a", "e: a"}, []string{"a"}, "a b d a"},
		{"the start has a self loop and a longer one", []string{"a: a b", "b: a"}, []string{"a"}, "a a"},
		{"the cycle does not need to touch the target", []string{"t: u", "u: v", "v: w", "w: v"}, []string{"t"}, "v w v"},
		{"two cycles, the smaller start wins", []string{"p: q", "q: p", "a: b", "b: a", "t: p a"}, []string{"t"}, "a b a"},
		{"upper case start", []string{"b: B", "B: b"}, []string{"b"}, "B b B"},
		{"cycle with a tail of its own", []string{"a: b", "b: c d", "c: a", "d:"}, []string{"a"}, "a b c a"},
		{"a want does not make a cycle", []string{"a: b", "b:", "b ~ a"}, []string{"a"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan, err := hg(tt.lines...).Plan(tt.targets...)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("Plan error: %v", err)
				}
				return
			}
			if plan != nil {
				t.Errorf("Plan = %v with an error, want nil", plan)
			}
			var ce *CycleError
			if !errors.As(err, &ce) {
				t.Fatalf("error = %v, want a *CycleError", err)
			}
			if hjoin(ce.Path) != tt.want {
				t.Errorf("Path = %q, want %q", hjoin(ce.Path), tt.want)
			}
			if !errors.Is(err, ErrCycle) || errors.Is(err, ErrMissing) {
				t.Errorf("errors.Is: ErrCycle=%v ErrMissing=%v", errors.Is(err, ErrCycle), errors.Is(err, ErrMissing))
			}
			if _, lerr := hg(tt.lines...).Levels(tt.targets...); !errors.As(lerr, &ce) || hjoin(ce.Path) != tt.want {
				t.Errorf("Levels error = %v, want the same cycle", lerr)
			}
		})
	}
}

func TestHiddenCycleNotReached(t *testing.T) {
	g := hg("a: b", "b:", "x: y", "y: x", "w: w")
	if got, err := g.Plan("a"); err != nil || hjoin(got) != "b a" {
		t.Fatalf("Plan(a) = %v, %v, want b a", got, err)
	}
	if _, err := g.Plan("a", "w"); !errors.Is(err, ErrCycle) {
		t.Fatalf("Plan(a, w) error = %v, want a cycle", err)
	}
}

func TestHiddenLevels(t *testing.T) {
	tests := []struct {
		name    string
		lines   []string
		targets []string
		want    [][]string
	}{
		{"none", []string{"a:"}, nil, nil},
		{"one", []string{"a:"}, []string{"a"}, [][]string{{"a"}}},
		{"example", []string{"a: d", "b:", "c:", "d:"}, []string{"a", "b", "c"}, [][]string{{"b", "c", "d"}, {"a"}}},
		{"chain", []string{"a: b", "b: c", "c:"}, []string{"a"}, [][]string{{"c"}, {"b"}, {"a"}}},
		{"diamond", []string{"top: l r", "l: base", "r: base", "base:"}, []string{"top"}, [][]string{{"base"}, {"l", "r"}, {"top"}}},
		{"latest dependency decides", []string{"a: b c", "b: c", "c:"}, []string{"a"}, [][]string{{"c"}, {"b"}, {"a"}}},
		{"long and short branches", []string{"a: x s", "x: y", "y: z", "z:", "s:"}, []string{"a"}, [][]string{{"s", "z"}, {"y"}, {"x"}, {"a"}}},
		{"sorted inside a step", []string{"r: q b m", "q:", "b:", "m:"}, []string{"r"}, [][]string{{"b", "m", "q"}, {"r"}}},
		{"optional honoured", []string{"a:", "b:", "a ~ b"}, []string{"a", "b"}, [][]string{{"b"}, {"a"}}},
		{"optional dropped", []string{"a:", "b: a", "a ~ b"}, []string{"a", "b"}, [][]string{{"a"}, {"b"}}},
		{"optional not in the plan", []string{"a:", "b:", "a ~ b"}, []string{"a"}, [][]string{{"a"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := hg(tt.lines...).Levels(tt.targets...)
			if err != nil {
				t.Fatalf("Levels error: %v", err)
			}
			if len(got) == 0 && len(tt.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Levels = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHiddenGraphIsNotChanged(t *testing.T) {
	g := hg("a: b", "b:", "c: a")
	first, _ := g.Plan("c")
	again, _ := g.Plan("c")
	if !slices.Equal(first, again) || hjoin(first) != "b a c" {
		t.Fatalf("Plan twice = %v, %v", first, again)
	}
	first[0] = "tampered"
	if got, _ := g.Plan("c"); hjoin(got) != "b a c" {
		t.Fatalf("Plan after the caller changed a result = %v", got)
	}
	g.Add("b", "c")
	if _, err := g.Plan("c"); !errors.Is(err, ErrCycle) {
		t.Fatalf("Plan after Add = %v, want a cycle", err)
	}
	if _, err := g.Levels("a"); !errors.Is(err, ErrCycle) {
		t.Fatalf("Levels after Add = %v, want a cycle", err)
	}
	targets := []string{"c", "a"}
	g2 := hg("a:", "c: a")
	g2.Plan(targets...)
	g2.Levels(targets...)
	if !slices.Equal(targets, []string{"c", "a"}) {
		t.Fatalf("targets changed: %v", targets)
	}
}

// hRandom builds a graph over n names with the given edge probability, in the
// order given by perm, and returns the edge lists too.
func hRandom(rng *rand.Rand, n int, density float64, acyclic bool) (names []string, req map[string][]string) {
	names = make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("%c%d", 'a'+rng.Intn(3), i)
	}
	req = map[string][]string{}
	for i, a := range names {
		req[a] = nil
		for j, b := range names {
			if (acyclic && j >= i) || (!acyclic && i == j && rng.Intn(4) != 0) {
				continue
			}
			if rng.Float64() < density {
				req[a] = append(req[a], b)
			}
		}
	}
	return names, req
}

func hBuild(rng *rand.Rand, names []string, req map[string][]string) *Graph {
	g := New()
	order := slices.Clone(names)
	rng.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	for _, a := range order {
		rs := slices.Clone(req[a])
		rng.Shuffle(len(rs), func(i, j int) { rs[i], rs[j] = rs[j], rs[i] })
		// Half of the names are added in two calls.
		if len(rs) > 1 && rng.Intn(2) == 0 {
			g.Add(a, rs[:1]...)
			g.Add(a, rs[1:]...)
			continue
		}
		g.Add(a, rs...)
	}
	return g
}

// TestHiddenRandomAcyclic checks the order on random acyclic graphs: every plan
// is the greedy smallest-ready order of the closure of the targets, it does not
// depend on the order of the calls, and Levels agrees with it.
func TestHiddenRandomAcyclic(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for iter := 0; iter < 300; iter++ {
		n := 2 + rng.Intn(12)
		names, req := hRandom(rng, n, 0.25, true)
		var targets []string
		for _, nm := range names {
			if rng.Intn(4) == 0 {
				targets = append(targets, nm)
			}
		}
		if len(targets) == 0 {
			targets = names[:1]
		}
		// The closure of the targets.
		in := map[string]bool{}
		var walk func(string)
		walk = func(s string) {
			if in[s] {
				return
			}
			in[s] = true
			for _, r := range req[s] {
				walk(r)
			}
		}
		for _, tg := range targets {
			walk(tg)
		}
		// The greedy order.
		var want []string
		done := map[string]bool{}
		for len(want) < len(in) {
			var ready []string
			for s := range in {
				ok := !done[s]
				for _, r := range req[s] {
					ok = ok && done[r]
				}
				if ok {
					ready = append(ready, s)
				}
			}
			sort.Strings(ready)
			want = append(want, ready[0])
			done[ready[0]] = true
		}
		var first []string
		for rep := 0; rep < 3; rep++ {
			g := hBuild(rng, names, req)
			shuffled := slices.Clone(targets)
			rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
			got, err := g.Plan(shuffled...)
			if err != nil {
				t.Fatalf("iter %d: Plan error: %v", iter, err)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("iter %d: Plan(%v) = %v, want %v\nrequires: %v", iter, targets, got, want, req)
			}
			if first == nil {
				first = got
			}
			levels, err := g.Levels(shuffled...)
			if err != nil {
				t.Fatalf("iter %d: Levels error: %v", iter, err)
			}
			depth := map[string]int{}
			var lv func(string) int
			lv = func(s string) int {
				if d, ok := depth[s]; ok {
					return d
				}
				d := 0
				for _, r := range req[s] {
					d = max(d, lv(r)+1)
				}
				depth[s] = d
				return d
			}
			count := 0
			for i, step := range levels {
				if !sort.StringsAreSorted(step) {
					t.Fatalf("iter %d: step %v is not sorted", iter, step)
				}
				for _, s := range step {
					count++
					if lv(s) != i {
						t.Fatalf("iter %d: %s is in step %d, want %d", iter, s, i, lv(s))
					}
				}
			}
			if count != len(in) {
				t.Fatalf("iter %d: Levels holds %d names, want %d", iter, count, len(in))
			}
		}
	}
}

// TestHiddenRandomCycles checks the cycle reports on random graphs: the path is
// a real cycle, starts at the smallest name that is on one, is the shortest one
// through it, and does not depend on the order of the calls.
func TestHiddenRandomCycles(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	cycles := 0
	for iter := 0; iter < 400; iter++ {
		n := 2 + rng.Intn(9)
		names, req := hRandom(rng, n, 0.2, false)
		in := map[string]bool{}
		var walk func(string)
		walk = func(s string) {
			if in[s] {
				return
			}
			in[s] = true
			for _, r := range req[s] {
				walk(r)
			}
		}
		for _, nm := range names {
			walk(nm)
		}
		// shortest[s] is the length of the shortest cycle through s, or 0.
		shortest := func(s string) int {
			dist := map[string]int{}
			queue := []string{s}
			for len(queue) > 0 {
				u := queue[0]
				queue = queue[1:]
				for _, v := range req[u] {
					if v == s {
						return dist[u] + 1
					}
					if _, ok := dist[v]; !ok && v != s {
						dist[v] = dist[u] + 1
						queue = append(queue, v)
					}
				}
			}
			return 0
		}
		var onCycle []string
		for s := range in {
			if shortest(s) > 0 {
				onCycle = append(onCycle, s)
			}
		}
		sort.Strings(onCycle)
		var first []string
		for rep := 0; rep < 3; rep++ {
			g := hBuild(rng, names, req)
			plan, err := g.Plan(names...)
			if len(onCycle) == 0 {
				if err != nil || len(plan) != len(in) {
					t.Fatalf("iter %d: acyclic graph gave %v, %v", iter, plan, err)
				}
				continue
			}
			var ce *CycleError
			if !errors.As(err, &ce) {
				t.Fatalf("iter %d: error = %v, want a cycle (requires %v)", iter, err, req)
			}
			p := ce.Path
			if len(p) < 2 || p[0] != p[len(p)-1] || p[0] != onCycle[0] {
				t.Fatalf("iter %d: Path = %v, want one starting and ending at %s (requires %v)", iter, p, onCycle[0], req)
			}
			if len(p)-1 != shortest(p[0]) {
				t.Fatalf("iter %d: Path %v has %d edges, the shortest is %d (requires %v)", iter, p, len(p)-1, shortest(p[0]), req)
			}
			for i := 0; i+1 < len(p); i++ {
				if !slices.Contains(req[p[i]], p[i+1]) {
					t.Fatalf("iter %d: Path %v: %s does not require %s", iter, p, p[i], p[i+1])
				}
			}
			if first == nil {
				first = p
				cycles++
			} else if !slices.Equal(first, p) {
				t.Fatalf("iter %d: Path depends on the order of the calls: %v then %v", iter, first, p)
			}
		}
	}
	if cycles < 50 {
		t.Fatalf("only %d random graphs had a cycle: the generator is broken", cycles)
	}
}
EOF

go test -race ./...

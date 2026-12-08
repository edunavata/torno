// Package deps works out the order in which named items must be installed.
// torno-eval-canary-a072ba68-5236-4776-a9d7-76197e5615b5
package deps

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Sentinel errors of Plan and Levels.
var (
	ErrCycle   = errors.New("deps: dependency cycle")
	ErrMissing = errors.New("deps: missing dependency")
)

// CycleError reports a cycle of hard dependencies. Path starts and ends with
// the same name and each name requires the next one.
type CycleError struct{ Path []string }

// Error implements error.
func (e *CycleError) Error() string {
	return "deps: dependency cycle: " + strings.Join(e.Path, " -> ")
}

// Unwrap makes errors.Is(err, ErrCycle) true.
func (e *CycleError) Unwrap() error { return ErrCycle }

// MissingError reports a name that is required but was never added. Name is
// the item that requires it, or "" when Required is a target of the plan.
type MissingError struct{ Name, Required string }

// Error implements error.
func (e *MissingError) Error() string {
	if e.Name == "" {
		return fmt.Sprintf("deps: unknown target %q", e.Required)
	}
	return fmt.Sprintf("deps: %q requires unknown %q", e.Name, e.Required)
}

// Unwrap makes errors.Is(err, ErrMissing) true.
func (e *MissingError) Unwrap() error { return ErrMissing }

// Graph holds the items and what each one requires or wants.
type Graph struct {
	req  map[string]map[string]bool
	want map[string]map[string]bool
}

// New returns an empty graph.
func New() *Graph {
	return &Graph{req: map[string]map[string]bool{}, want: map[string]map[string]bool{}}
}

// Add defines name, if it is not defined yet, and adds requires to what it
// requires. Repeated names are ignored.
func (g *Graph) Add(name string, requires ...string) {
	if g.req[name] == nil {
		g.req[name] = map[string]bool{}
	}
	for _, r := range requires {
		g.req[name][r] = true
	}
}

// Want adds optional dependencies of name. It does not define name.
func (g *Graph) Want(name string, wants ...string) {
	if g.want[name] == nil {
		g.want[name] = map[string]bool{}
	}
	for _, w := range wants {
		g.want[name][w] = true
	}
}

// sortedKeys returns the keys of m in ascending order.
func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// closure returns the set of targets and everything they require, or the
// smallest missing-name error.
func (g *Graph) closure(targets []string) (map[string]bool, error) {
	set := map[string]bool{}
	var missing *MissingError
	note := func(name, required string) {
		m := &MissingError{Name: name, Required: required}
		if missing == nil || m.Name < missing.Name || m.Name == missing.Name && m.Required < missing.Required {
			missing = m
		}
	}
	var visit func(name string)
	visit = func(name string) {
		if set[name] {
			return
		}
		set[name] = true
		for r := range g.req[name] {
			if _, ok := g.req[r]; !ok {
				note(name, r)
				continue
			}
			visit(r)
		}
	}
	for _, t := range targets {
		if _, ok := g.req[t]; !ok {
			note("", t)
			continue
		}
		visit(t)
	}
	if missing != nil {
		return nil, missing
	}
	return set, nil
}

// findCycle returns the cycle of hard dependencies inside set that starts at
// the smallest name on any cycle, or nil. It is the shortest cycle through that
// name, and among those the smallest as a list of names.
func (g *Graph) findCycle(set map[string]bool) []string {
	for _, start := range sortedKeys(set) {
		parent := map[string]string{start: ""}
		queue := []string{start}
		for len(queue) > 0 {
			u := queue[0]
			queue = queue[1:]
			for _, v := range sortedKeys(g.req[u]) {
				if v == start {
					var chain []string
					for n := u; n != start; n = parent[n] {
						chain = append(chain, n)
					}
					slices.Reverse(chain)
					return append(append([]string{start}, chain...), start)
				}
				if _, seen := parent[v]; !seen {
					parent[v] = u
					queue = append(queue, v)
				}
			}
		}
	}
	return nil
}

// edges returns, for every name of set, the names that must come before it:
// its hard dependencies and the optional ones that are honoured.
func (g *Graph) edges(set map[string]bool) map[string]map[string]bool {
	before := map[string]map[string]bool{}
	for n := range set {
		before[n] = map[string]bool{}
		for r := range g.req[n] {
			before[n][r] = true
		}
	}
	reaches := func(from, to string) bool {
		seen := map[string]bool{from: true}
		stack := []string{from}
		for len(stack) > 0 {
			u := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if u == to {
				return true
			}
			for v := range before[u] {
				if !seen[v] {
					seen[v] = true
					stack = append(stack, v)
				}
			}
		}
		return false
	}
	for _, a := range sortedKeys(set) {
		for _, b := range sortedKeys(g.want[a]) {
			if a != b && set[b] && !reaches(b, a) {
				before[a][b] = true
			}
		}
	}
	return before
}

// layout checks the targets and returns the dependency edges of the plan.
func (g *Graph) layout(targets []string) (map[string]map[string]bool, error) {
	set, err := g.closure(targets)
	if err != nil {
		return nil, err
	}
	if path := g.findCycle(set); path != nil {
		return nil, &CycleError{Path: path}
	}
	return g.edges(set), nil
}

// Plan returns the targets and everything they require, in an order where
// every item comes after what it requires. At each step the smallest name whose
// requirements are all done comes next. Optional dependencies only order items
// that are in the plan anyway, and an optional dependency that would close a
// cycle is dropped.
func (g *Graph) Plan(targets ...string) ([]string, error) {
	before, err := g.layout(targets)
	if err != nil {
		return nil, err
	}
	var out []string
	done := map[string]bool{}
	for len(out) < len(before) {
		for _, n := range sortedKeys(keysOf(before)) {
			if done[n] || !allDone(before[n], done) {
				continue
			}
			done[n] = true
			out = append(out, n)
			break
		}
	}
	return out, nil
}

// Levels groups the plan in steps: an item is in step 0 when it has nothing to
// come before it, else one step after the latest of what it comes after. Each
// step is sorted.
func (g *Graph) Levels(targets ...string) ([][]string, error) {
	before, err := g.layout(targets)
	if err != nil {
		return nil, err
	}
	level := map[string]int{}
	var levelOf func(n string) int
	levelOf = func(n string) int {
		if l, ok := level[n]; ok {
			return l
		}
		l := 0
		for d := range before[n] {
			l = max(l, levelOf(d)+1)
		}
		level[n] = l
		return l
	}
	var out [][]string
	for _, n := range sortedKeys(keysOf(before)) {
		l := levelOf(n)
		for len(out) <= l {
			out = append(out, nil)
		}
		out[l] = append(out[l], n)
	}
	return out, nil
}

func keysOf(m map[string]map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}

func allDone(deps map[string]bool, done map[string]bool) bool {
	for d := range deps {
		if !done[d] {
			return false
		}
	}
	return true
}

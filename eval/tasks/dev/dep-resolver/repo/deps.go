// Package deps works out the order in which named items must be installed.
package deps

import (
	"errors"
	"fmt"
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
func (e *CycleError) Error() string { return "deps: dependency cycle" }

// Unwrap makes errors.Is(err, ErrCycle) true.
func (e *CycleError) Unwrap() error { return ErrCycle }

// MissingError reports a name that is required but was never added. Name is
// the item that requires it, or "" when Required is a target of the plan.
type MissingError struct{ Name, Required string }

// Error implements error.
func (e *MissingError) Error() string {
	return fmt.Sprintf("deps: %q requires unknown %q", e.Name, e.Required)
}

// Unwrap makes errors.Is(err, ErrMissing) true.
func (e *MissingError) Unwrap() error { return ErrMissing }

// Graph holds the items and what each one requires or wants.
type Graph struct {
	order []string
	req   map[string][]string
}

// New returns an empty graph.
func New() *Graph { return &Graph{req: map[string][]string{}} }

// Add defines name, if it is not defined yet, and adds requires to what it
// requires.
func (g *Graph) Add(name string, requires ...string) {
	if _, ok := g.req[name]; !ok {
		g.order = append(g.order, name)
	}
	g.req[name] = append(g.req[name], requires...)
}

// Want adds optional dependencies of name. It does not define name.
func (g *Graph) Want(name string, wants ...string) {
	// TODO: optional dependencies are not kept.
}

// Plan returns the targets and everything they require, in an order where
// every item comes after what it requires.
func (g *Graph) Plan(targets ...string) ([]string, error) {
	// TODO: the order is the one of a depth-first walk, not alphabetical; a
	// cycle is not reported; an unknown name is not an error.
	var out []string
	seen := map[string]bool{}
	var visit func(name string)
	visit = func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		for _, r := range g.req[name] {
			visit(r)
		}
		out = append(out, name)
	}
	for _, t := range targets {
		visit(t)
	}
	return out, nil
}

// Levels groups the plan in steps that could run at the same time.
func (g *Graph) Levels(targets ...string) ([][]string, error) {
	// TODO: not written yet.
	return nil, nil
}

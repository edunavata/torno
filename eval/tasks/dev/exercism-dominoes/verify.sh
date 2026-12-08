#!/usr/bin/env bash
# Hidden checks for the exercism-dominoes scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > dominoes_hidden_test.go <<'EOF'
package dominoes

import (
	"errors"
	"reflect"
	"sort"
	"testing"
)

func TestHiddenMakeChain(t *testing.T) {
	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			c, ok := MakeChain(tc.dominoes)
			if ok != tc.valid {
				t.Fatalf("MakeChain(%v)\nexpected 'ok' result: %t, actual 'ok': %t", tc.dominoes, tc.valid, ok)
			}
			if ok {
				// There can be a variety of "valid" chains. Verify the chain is valid.
				if err := verifyChain(tc.dominoes, c); err != nil {
					t.Fatalf("MakeChain(%v)\nverifying chain failed with error: %v\nchain: %v", tc.dominoes, err, c)
				}
			}
		})
	}
}

var (
	errWrongLengthChain          = errors.New("wrong length chain")
	errChainIsNotLegalAdj        = errors.New("chain is not legal - adjacent mismatch")
	errChainIsNotLegalEnd        = errors.New("chain is not legal - ends mismatch")
	errChainSetNotSameAsInputSet = errors.New("chain dominoes not same as input")
)

func verifyChain(input, chain []Domino) error {
	if len(input) != len(chain) {
		return errWrongLengthChain
	}

	switch len(input) {
	case 0:
		return nil
	case 1:
		if input[0] != chain[0] {
			return errChainSetNotSameAsInputSet
		}
		return nil
	}

	// Check adjacent pairs.
	for i := range len(chain) - 1 {
		if chain[i][1] != chain[i+1][0] {
			return errChainIsNotLegalAdj
		}
	}
	// Check end dominoes.
	if chain[0][0] != chain[len(chain)-1][1] {
		return errChainIsNotLegalEnd
	}

	// Make copies of input and chain.
	cinput := copyDominoes(input)
	cchain := copyDominoes(chain)

	sortDominoes(cinput)
	sortDominoes(cchain)

	// Compare for equality (same set in input and chain).
	if !reflect.DeepEqual(cinput, cchain) {
		return errChainSetNotSameAsInputSet
	}
	return nil
}

func copyDominoes(d []Domino) (c []Domino) {
	c = make([]Domino, len(d))
	// Put each domino in "canonical position" [a,b] where a <= b.
	for i := range d {
		c[i] = d[i]
		if c[i][0] > c[i][1] {
			c[i][0], c[i][1] = c[i][1], c[i][0]
		}
	}
	return c
}

func sortDominoes(d []Domino) {
	sort.Slice(d,
		func(i, j int) bool {
			if d[i][0] < d[j][0] {
				return true
			}
			if d[i][0] > d[j][0] {
				return false
			}
			return d[i][1] < d[j][1]
		})
}
EOF

cat > cases_hidden_test.go <<'EOF'
package dominoes

// This is an auto-generated file. Do not change it manually. Run the generator to update the file.
// See https://github.com/exercism/go#synchronizing-tests-and-instructions
// Source: exercism/problem-specifications
// Commit: 25c2ae5 build(deps): bump fast-uri from 3.1.0 to 3.1.2 (#2653)

type testCase struct {
	description string
	dominoes    []Domino
	valid       bool // true => can chain, false => cannot chain
}

var testCases = []testCase{
	{
		description: "empty input = empty output",
		dominoes:    []Domino{},
		valid:       true,
	},
	{
		description: "singleton input = singleton output",
		dominoes:    []Domino{{1, 1}},
		valid:       true,
	},
	{
		description: "singleton that can't be chained",
		dominoes:    []Domino{{1, 2}},
		valid:       false,
	},
	{
		description: "three elements",
		dominoes:    []Domino{{1, 2}, {3, 1}, {2, 3}},
		valid:       true,
	},
	{
		description: "can reverse dominoes",
		dominoes:    []Domino{{1, 2}, {1, 3}, {2, 3}},
		valid:       true,
	},
	{
		description: "can't be chained",
		dominoes:    []Domino{{1, 2}, {4, 1}, {2, 3}},
		valid:       false,
	},
	{
		description: "disconnected - simple",
		// This meets the requirement of being possibly-Eulerian.
		// All vertices have even degree.
		// Nevertheless, there is no chain here, as there's no way to get from 1 to 2.
		// This test (and the two following) prevent solutions from using the even-degree test as the sole criterion,
		// as that is not a sufficient condition.
		dominoes: []Domino{{1, 1}, {2, 2}},
		valid:    false,
	},
	{
		description: "disconnected - double loop",
		dominoes:    []Domino{{1, 2}, {2, 1}, {3, 4}, {4, 3}},
		valid:       false,
	},
	{
		description: "disconnected - single isolated",
		dominoes:    []Domino{{1, 2}, {2, 3}, {3, 1}, {4, 4}},
		valid:       false,
	},
	{
		description: "need backtrack",
		// Some solutions may make a chain out of (1, 2), (2, 3), (3, 1)
		// then decide that since there are no more dominoes containing a 1,
		// there is no chain possible.
		// There is indeed a chain here, so this test checks for this line of reasoning.
		// You need to place the (2, 4) after the (1, 2) rather than the (2, 3).
		dominoes: []Domino{{1, 2}, {2, 3}, {3, 1}, {2, 4}, {2, 4}},
		valid:    true,
	},
	{
		description: "separate loops",
		dominoes:    []Domino{{1, 2}, {2, 3}, {3, 1}, {1, 1}, {2, 2}, {3, 3}},
		valid:       true,
	},
	{
		description: "nine elements",
		dominoes:    []Domino{{1, 2}, {5, 3}, {3, 1}, {1, 2}, {2, 4}, {1, 6}, {2, 3}, {3, 4}, {5, 6}},
		valid:       true,
	},
	{
		description: "separate three-domino loops",
		// Some solutions only check if each stone has at least two other neighbors,
		// but this test case should still fail due to the separate loops not being linked.
		dominoes: []Domino{{1, 2}, {2, 3}, {3, 1}, {4, 5}, {5, 6}, {6, 4}},
		valid:    false,
	},
}
EOF

go test ./...

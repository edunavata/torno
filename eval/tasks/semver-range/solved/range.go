package semver

import (
	"fmt"
	"strings"
)

// Range is a set of version constraints: the OR of alternatives, each of
// which is an AND of comparators.
type Range struct {
	alternatives [][]comparator
}

// comparator is one operator applied to one version.
type comparator struct {
	op  operator
	ver Version
}

// operator is the comparison of a comparator.
type operator int

const (
	// opAny matches every release version, like the comparator "*".
	opAny operator = iota
	opEqual
	opLess
	opLessEqual
	opGreater
	opGreaterEqual
)

// ParseRange parses a range expression such as ">=1.2.3 <2.0.0" or
// "^1.2.3 || ~1.2".
func ParseRange(expr string) (Range, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return Range{alternatives: [][]comparator{{anyComparator()}}}, nil
	}
	r := Range{}
	for _, alt := range strings.Split(expr, "||") {
		cs, err := parseAlternative(alt)
		if err != nil {
			return Range{}, err
		}
		r.alternatives = append(r.alternatives, cs)
	}
	return r, nil
}

// Contains reports whether v satisfies r.
func (r Range) Contains(v Version) bool {
	for _, alt := range r.alternatives {
		if matchesAlternative(alt, v) {
			return true
		}
	}
	return false
}

// matchesAlternative reports whether v satisfies every comparator of alt and,
// when v has a pre-release, whether alt holds a comparator with the same
// major.minor.patch tuple and a pre-release of its own.
func matchesAlternative(alt []comparator, v Version) bool {
	for _, c := range alt {
		if !c.matches(v) {
			return false
		}
	}
	if len(v.Pre) == 0 {
		return true
	}
	for _, c := range alt {
		if c.op == opAny || len(c.ver.Pre) == 0 {
			continue
		}
		if c.ver.Major == v.Major && c.ver.Minor == v.Minor && c.ver.Patch == v.Patch {
			return true
		}
	}
	return false
}

// matches reports whether v satisfies the comparator.
func (c comparator) matches(v Version) bool {
	if c.op == opAny {
		return true
	}
	n := Compare(v, c.ver)
	switch c.op {
	case opEqual:
		return n == 0
	case opLess:
		return n < 0
	case opLessEqual:
		return n <= 0
	case opGreater:
		return n > 0
	case opGreaterEqual:
		return n >= 0
	}
	return false
}

// anyComparator returns the comparator of "*".
func anyComparator() comparator {
	return comparator{op: opAny}
}

// parseAlternative parses the whitespace-separated comparators of one
// alternative.
func parseAlternative(s string) ([]comparator, error) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return nil, fmt.Errorf("semver: empty alternative in %q", s)
	}
	cs := make([]comparator, 0, len(fields))
	for _, field := range fields {
		got, err := parseComparator(field)
		if err != nil {
			return nil, err
		}
		cs = append(cs, got...)
	}
	return cs, nil
}

// parseComparator parses one comparator, such as ">=1.2.3", "1.2" or
// "^1.2.3-alpha", into the comparators it is short for.
func parseComparator(s string) ([]comparator, error) {
	op := ""
	rest := s
	for _, prefix := range []string{"<=", ">=", "<", ">", "=", "^", "~"} {
		if strings.HasPrefix(s, prefix) {
			op, rest = prefix, s[len(prefix):]
			break
		}
	}
	p, err := parsePartial(rest)
	if err != nil {
		return nil, fmt.Errorf("semver: bad comparator %q: %w", s, err)
	}
	if p.anyX() && len(p.pre) > 0 {
		return nil, fmt.Errorf("semver: bad comparator %q: a pre-release needs all three components", s)
	}
	switch op {
	case "^":
		return p.caret(), nil
	case "~":
		return p.tilde(), nil
	case "<", "<=", ">", ">=":
		return p.compare(op, s)
	}
	return p.equal(), nil
}

// partial is the version of a comparator, with x or missing components, such
// as "1.2" or "1.x.5".
type partial struct {
	// comp holds the numeric value of each component, zero for x and
	// missing ones.
	comp [3]uint64

	// x is true for a component written as x, X or * and for a missing
	// one. Everything after the first x is an x too.
	x [3]bool

	// pre holds the pre-release identifiers, or nil.
	pre []string
}

// parsePartial parses one to three components, each a number or an x, and an
// optional pre-release.
func parsePartial(s string) (partial, error) {
	p := partial{x: [3]bool{true, true, true}}
	if s == "" {
		return partial{}, fmt.Errorf("missing version")
	}
	if strings.Contains(s, "+") {
		return partial{}, fmt.Errorf("build metadata is not allowed in a range")
	}
	version := s
	if i := strings.IndexByte(version, '-'); i >= 0 {
		pre, err := parseIdentifiers(version[i+1:], false)
		if err != nil {
			return partial{}, err
		}
		p.pre = pre
		version = version[:i]
	}
	parts := strings.Split(version, ".")
	if len(parts) > 3 {
		return partial{}, fmt.Errorf("%q has more than three components", version)
	}
	for i, part := range parts {
		if isX(part) {
			continue
		}
		n, err := parseNumber(part)
		if err != nil {
			return partial{}, err
		}
		p.comp[i] = n
		p.x[i] = false
	}
	// Everything after the first x is ignored: 1.x.5 is 1.x.
	for i := 0; i < 3; i++ {
		if p.x[i] {
			for j := i; j < 3; j++ {
				p.x[j] = true
				p.comp[j] = 0
			}
			break
		}
	}
	return p, nil
}

// isX reports whether a component is an x-range component.
func isX(s string) bool {
	return s == "x" || s == "X" || s == "*"
}

// anyX reports whether the partial has an x component.
func (p partial) anyX() bool {
	return p.x[0] || p.x[1] || p.x[2]
}

// version returns the partial as a full version, with every x and missing
// component as zero.
func (p partial) version() Version {
	return Version{Major: p.comp[0], Minor: p.comp[1], Patch: p.comp[2], Pre: p.pre}
}

// equal desugars a comparator without an operator, or with "=".
func (p partial) equal() []comparator {
	if p.x[0] {
		return []comparator{anyComparator()}
	}
	if !p.x[1] && !p.x[2] {
		return []comparator{{op: opEqual, ver: p.version()}}
	}
	lower, upper := p.rangeBounds()
	return []comparator{
		{op: opGreaterEqual, ver: lower},
		{op: opLess, ver: upper},
	}
}

// rangeBounds returns the bounds of an x-range: the lower one fills the x and
// missing components with zero, and the upper one increases the last component
// before the first x by one.
func (p partial) rangeBounds() (Version, Version) {
	lower := p.version()
	upper := p.version()
	last := 0
	for i := 0; i < 3; i++ {
		if !p.x[i] {
			last = i
		}
	}
	switch last {
	case 0:
		upper.Major++
	case 1:
		upper.Minor++
	default:
		upper.Patch++
	}
	return lower, upper
}

// caret desugars a "^" comparator.
func (p partial) caret() []comparator {
	if p.x[0] {
		return []comparator{anyComparator()}
	}
	lower := p.version()
	var upper Version
	switch {
	case p.x[1]:
		upper = Version{Major: p.comp[0] + 1}
	case p.x[2]:
		if p.comp[0] == 0 {
			upper = Version{Minor: p.comp[1] + 1}
		} else {
			upper = Version{Major: p.comp[0] + 1}
		}
	case p.comp[0] > 0:
		upper = Version{Major: p.comp[0] + 1}
	case p.comp[1] > 0:
		upper = Version{Minor: p.comp[1] + 1}
	default:
		upper = Version{Patch: p.comp[2] + 1}
	}
	return []comparator{
		{op: opGreaterEqual, ver: lower},
		{op: opLess, ver: upper},
	}
}

// tilde desugars a "~" comparator.
func (p partial) tilde() []comparator {
	if p.x[0] {
		return []comparator{anyComparator()}
	}
	lower := p.version()
	var upper Version
	if p.x[1] {
		upper = Version{Major: lower.Major + 1}
	} else {
		upper = Version{Major: lower.Major, Minor: lower.Minor + 1}
	}
	return []comparator{
		{op: opGreaterEqual, ver: lower},
		{op: opLess, ver: upper},
	}
}

// compare desugars a comparator with one of the comparison operators, which
// need a full numeric version.
func (p partial) compare(op, s string) ([]comparator, error) {
	if p.anyX() {
		return nil, fmt.Errorf("semver: bad comparator %q: %s needs a full version", s, op)
	}
	got := opEqual
	switch op {
	case "<":
		got = opLess
	case "<=":
		got = opLessEqual
	case ">":
		got = opGreater
	case ">=":
		got = opGreaterEqual
	}
	return []comparator{{op: got, ver: p.version()}}, nil
}

package semver

import "fmt"

// Range is a set of version constraints: the OR of alternatives, each of
// which is an AND of comparators.
type Range struct {
	// TODO(T211): the parsed comparators are missing.
	expr string
}

// ParseRange parses a range expression such as ">=1.2.3 <2.0.0".
func ParseRange(expr string) (Range, error) {
	// TODO(T211): no expression is understood yet.
	return Range{}, fmt.Errorf("semver: cannot parse range %q", expr)
}

// Contains reports whether v satisfies r.
func (r Range) Contains(v Version) bool {
	// TODO(T211): no range matches anything yet.
	return false
}

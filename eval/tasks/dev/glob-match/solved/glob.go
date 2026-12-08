// Package glob matches names against shell-like patterns.
package glob

import "strings"

// Match reports whether name matches pattern. A malformed pattern matches
// nothing; Compile reports the reason.
func Match(pattern, name string) bool {
	p, err := Compile(pattern)
	if err != nil {
		return false
	}
	return p.Match(name)
}

// Pattern is a compiled glob pattern.
type Pattern struct {
	segs []segment
}

// Compile parses pattern and returns it ready to match names. It fails when
// the pattern is malformed: an unclosed or empty class, a backwards range in a
// class, or a backslash with nothing to escape.
func Compile(pattern string) (*Pattern, error) {
	segs, err := parsePattern(pattern)
	if err != nil {
		return nil, err
	}
	return &Pattern{segs: segs}, nil
}

// Match reports whether name matches the pattern.
func (p *Pattern) Match(name string) bool {
	return matchSegments(p.segs, strings.Split(name, "/"))
}

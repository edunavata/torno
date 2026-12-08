// Package ivset is a set of integers kept as sorted half-open intervals.
package ivset

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ErrSyntax is wrapped by the errors of Parse.
var ErrSyntax = errors.New("ivset: syntax error")

// Interval is the half-open range [Lo, Hi) of integers. It is empty when
// Lo >= Hi.
type Interval struct{ Lo, Hi int }

// Empty reports whether the interval holds no integer.
func (iv Interval) Empty() bool { return iv.Lo >= iv.Hi }

// Set is a set of integers. The zero value is the empty set.
type Set struct{ ivs []Interval }

// New returns the set that is the union of ivs.
func New(ivs ...Interval) *Set {
	s := &Set{}
	for _, iv := range ivs {
		s.Add(iv)
	}
	return s
}

// Add puts every integer of iv into the set.
func (s *Set) Add(iv Interval) {
	// TODO: intervals that touch, such as [1,3) and [3,5), are not merged, and
	// an empty iv is stored.
	s.ivs = append(s.ivs, iv)
	slices.SortFunc(s.ivs, func(a, b Interval) int { return a.Lo - b.Lo })
	out := s.ivs[:1]
	for _, cur := range s.ivs[1:] {
		last := &out[len(out)-1]
		if cur.Lo < last.Hi {
			last.Hi = max(last.Hi, cur.Hi)
			continue
		}
		out = append(out, cur)
	}
	s.ivs = out
}

// Remove takes every integer of iv out of the set.
func (s *Set) Remove(iv Interval) {
	// TODO: only the intervals that iv covers whole are removed; the ones it
	// cuts are kept as they are.
	out := s.ivs[:0]
	for _, cur := range s.ivs {
		if iv.Lo <= cur.Lo && cur.Hi <= iv.Hi {
			continue
		}
		out = append(out, cur)
	}
	s.ivs = out
}

// Contains reports whether x is in the set.
func (s *Set) Contains(x int) bool {
	for _, iv := range s.ivs {
		if iv.Lo <= x && x < iv.Hi {
			return true
		}
	}
	return false
}

// ContainsInterval reports whether every integer of iv is in the set.
func (s *Set) ContainsInterval(iv Interval) bool {
	for _, cur := range s.ivs {
		if cur.Lo <= iv.Lo && iv.Hi <= cur.Hi {
			return true
		}
	}
	return false
}

// Overlaps reports whether the set shares an integer with iv.
func (s *Set) Overlaps(iv Interval) bool {
	for _, cur := range s.ivs {
		if cur.Lo < iv.Hi && iv.Lo < cur.Hi {
			return true
		}
	}
	return false
}

// Intervals returns a copy of the intervals, in ascending order.
func (s *Set) Intervals() []Interval {
	return slices.Clone(s.ivs)
}

// Len returns the number of integers in the set.
func (s *Set) Len() int {
	n := 0
	for _, iv := range s.ivs {
		n += iv.Hi - iv.Lo
	}
	return n
}

// Equal reports whether both sets hold the same integers.
func (s *Set) Equal(o *Set) bool { return slices.Equal(s.ivs, o.ivs) }

// Union returns a new set with the integers of either set.
func (s *Set) Union(o *Set) *Set {
	r := &Set{ivs: s.ivs}
	for _, iv := range o.ivs {
		r.Add(iv)
	}
	return r
}

// Intersect returns a new set with the integers of both sets.
func (s *Set) Intersect(o *Set) *Set {
	r := &Set{}
	for _, a := range s.ivs {
		for _, b := range o.ivs {
			if iv := (Interval{max(a.Lo, b.Lo), min(a.Hi, b.Hi)}); !iv.Empty() {
				r.Add(iv)
			}
		}
	}
	return r
}

// Subtract returns a new set with the integers of s that are not in o.
func (s *Set) Subtract(o *Set) *Set {
	r := &Set{ivs: s.ivs}
	for _, iv := range o.ivs {
		r.Remove(iv)
	}
	return r
}

// Complement returns a new set with the integers of [lo, hi) that are not in
// the set.
func (s *Set) Complement(lo, hi int) *Set {
	// TODO: not written yet.
	return &Set{}
}

// String formats the set as its intervals in ascending order, such as
// "[1,3) [5,9)", or "{}" when it is empty.
func (s *Set) String() string {
	if len(s.ivs) == 0 {
		return "{}"
	}
	parts := make([]string, len(s.ivs))
	for i, iv := range s.ivs {
		parts[i] = fmt.Sprintf("[%d,%d)", iv.Lo, iv.Hi)
	}
	return strings.Join(parts, " ")
}

// Parse reads the text String produces.
func Parse(text string) (*Set, error) {
	// TODO: not written yet.
	return nil, fmt.Errorf("%w: not implemented", ErrSyntax)
}

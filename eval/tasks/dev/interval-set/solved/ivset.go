// Package ivset is a set of integers kept as sorted half-open intervals.
// torno-eval-canary-f5cff1ad-7254-44d8-bf47-25a67154e586
package ivset

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// ErrSyntax is wrapped by the errors of Parse.
var ErrSyntax = errors.New("ivset: syntax error")

// Interval is the half-open range [Lo, Hi) of integers. It is empty when
// Lo >= Hi.
type Interval struct{ Lo, Hi int }

// Empty reports whether the interval holds no integer.
func (iv Interval) Empty() bool { return iv.Lo >= iv.Hi }

// Set is a set of integers. The zero value is the empty set. Its intervals are
// always sorted, non-empty, disjoint and not touching one another.
type Set struct{ ivs []Interval }

// New returns the set that is the union of ivs.
func New(ivs ...Interval) *Set {
	s := &Set{}
	for _, iv := range ivs {
		s.Add(iv)
	}
	return s
}

// Add puts every integer of iv into the set, merging with any interval it
// overlaps or touches. An empty iv changes nothing.
func (s *Set) Add(iv Interval) {
	if iv.Empty() {
		return
	}
	out := make([]Interval, 0, len(s.ivs)+1)
	placed := false
	for _, cur := range s.ivs {
		switch {
		case cur.Hi < iv.Lo:
			out = append(out, cur)
		case iv.Hi < cur.Lo:
			if !placed {
				out = append(out, iv)
				placed = true
			}
			out = append(out, cur)
		default:
			iv.Lo = min(iv.Lo, cur.Lo)
			iv.Hi = max(iv.Hi, cur.Hi)
		}
	}
	if !placed {
		out = append(out, iv)
	}
	s.ivs = out
}

// Remove takes every integer of iv out of the set, splitting the intervals it
// cuts in the middle. An empty iv changes nothing.
func (s *Set) Remove(iv Interval) {
	if iv.Empty() {
		return
	}
	out := make([]Interval, 0, len(s.ivs)+1)
	for _, cur := range s.ivs {
		if cur.Hi <= iv.Lo || iv.Hi <= cur.Lo {
			out = append(out, cur)
			continue
		}
		if cur.Lo < iv.Lo {
			out = append(out, Interval{cur.Lo, iv.Lo})
		}
		if iv.Hi < cur.Hi {
			out = append(out, Interval{iv.Hi, cur.Hi})
		}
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

// ContainsInterval reports whether every integer of iv is in the set. An empty
// iv is always contained.
func (s *Set) ContainsInterval(iv Interval) bool {
	if iv.Empty() {
		return true
	}
	for _, cur := range s.ivs {
		if cur.Lo <= iv.Lo && iv.Hi <= cur.Hi {
			return true
		}
	}
	return false
}

// Overlaps reports whether the set shares an integer with iv. An empty iv
// overlaps nothing.
func (s *Set) Overlaps(iv Interval) bool {
	if iv.Empty() {
		return false
	}
	for _, cur := range s.ivs {
		if cur.Lo < iv.Hi && iv.Lo < cur.Hi {
			return true
		}
	}
	return false
}

// Intervals returns a copy of the canonical intervals, in ascending order. An
// empty set returns an empty, non-nil slice.
func (s *Set) Intervals() []Interval {
	return append([]Interval{}, s.ivs...)
}

// Len returns the number of integers in the set, or math.MaxInt when there are
// more than that.
func (s *Set) Len() int {
	var n uint64
	for _, iv := range s.ivs {
		w := uint64(iv.Hi) - uint64(iv.Lo)
		if w > math.MaxInt || n+w > math.MaxInt {
			return math.MaxInt
		}
		n += w
	}
	return int(n)
}

// Equal reports whether both sets hold the same integers.
func (s *Set) Equal(o *Set) bool { return slices.Equal(s.ivs, o.ivs) }

// Union returns a new set with the integers of either set.
func (s *Set) Union(o *Set) *Set {
	r := &Set{ivs: slices.Clone(s.ivs)}
	for _, iv := range o.ivs {
		r.Add(iv)
	}
	return r
}

// Intersect returns a new set with the integers of both sets.
func (s *Set) Intersect(o *Set) *Set {
	r := &Set{}
	for i, j := 0, 0; i < len(s.ivs) && j < len(o.ivs); {
		a, b := s.ivs[i], o.ivs[j]
		if iv := (Interval{max(a.Lo, b.Lo), min(a.Hi, b.Hi)}); !iv.Empty() {
			r.ivs = append(r.ivs, iv)
		}
		if a.Hi < b.Hi {
			i++
		} else {
			j++
		}
	}
	return r
}

// Subtract returns a new set with the integers of s that are not in o.
func (s *Set) Subtract(o *Set) *Set {
	r := &Set{ivs: slices.Clone(s.ivs)}
	for _, iv := range o.ivs {
		r.Remove(iv)
	}
	return r
}

// Complement returns a new set with the integers of [lo, hi) that are not in
// the set. It is empty when lo >= hi.
func (s *Set) Complement(lo, hi int) *Set {
	return New(Interval{lo, hi}).Subtract(s)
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

// Parse reads the text String produces: "{}" or intervals "[lo,hi)" separated
// by white space.
func Parse(text string) (*Set, error) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return nil, fmt.Errorf("%w: empty text", ErrSyntax)
	}
	if len(fields) == 1 && fields[0] == "{}" {
		return &Set{}, nil
	}
	s := &Set{}
	for _, field := range fields {
		body, ok := strings.CutPrefix(field, "[")
		if ok {
			body, ok = strings.CutSuffix(body, ")")
		}
		lo, hi, ok2 := strings.Cut(body, ",")
		if !ok || !ok2 {
			return nil, fmt.Errorf("%w: bad interval %q", ErrSyntax, field)
		}
		l, err1 := parseBound(lo)
		h, err2 := parseBound(hi)
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("%w: bad bound in %q", ErrSyntax, field)
		}
		if l > h {
			return nil, fmt.Errorf("%w: %q has lo > hi", ErrSyntax, field)
		}
		s.Add(Interval{l, h})
	}
	return s, nil
}

// parseBound reads an optional minus sign and decimal digits, nothing else.
func parseBound(s string) (int, error) {
	if s == "" || s[0] == '+' {
		return 0, errors.New("bad bound")
	}
	return strconv.Atoi(s)
}

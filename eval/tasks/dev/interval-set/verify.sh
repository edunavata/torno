#!/usr/bin/env bash
# Hidden checks for the interval-set scenario.
# torno-eval-canary-f5cff1ad-7254-44d8-bf47-25a67154e586
# Runs in the directory that holds the candidate's module.
set -euo pipefail

go build ./...

cat > ivset_hidden_test.go <<'EOF'
package ivset

import (
	"errors"
	"math"
	"reflect"
	"testing"
)

// hiv builds a list of intervals from pairs of bounds.
func hiv(b ...int) []Interval {
	out := []Interval{}
	for i := 0; i+1 < len(b); i += 2 {
		out = append(out, Interval{b[i], b[i+1]})
	}
	return out
}

// hset builds a set from pairs of bounds with Add only.
func hset(b ...int) *Set { return New(hiv(b...)...) }

// hwant fails when the canonical intervals of s are not the pairs b.
func hwant(t *testing.T, s *Set, b ...int) {
	t.Helper()
	got := s.Intervals()
	want := hiv(b...)
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("intervals = %v, want %v", got, want)
	}
}

func TestHiddenAddCanonical(t *testing.T) {
	tests := []struct {
		name string
		adds []int
		want []int
	}{
		{"empty set", nil, nil},
		{"one", []int{1, 3}, []int{1, 3}},
		{"empty interval", []int{3, 3}, nil},
		{"reversed interval", []int{5, 2}, nil},
		{"apart", []int{1, 3, 4, 6}, []int{1, 3, 4, 6}},
		{"touching", []int{1, 3, 3, 5}, []int{1, 5}},
		{"touching reversed order", []int{3, 5, 1, 3}, []int{1, 5}},
		{"overlapping", []int{1, 4, 3, 8}, []int{1, 8}},
		{"inside", []int{1, 10, 3, 5}, []int{1, 10}},
		{"covers several", []int{1, 2, 4, 5, 7, 8, 0, 9}, []int{0, 9}},
		{"bridge two", []int{1, 3, 5, 7, 3, 5}, []int{1, 7}},
		{"bridge with a gap left", []int{1, 3, 6, 8, 2, 5}, []int{1, 5, 6, 8}},
		{"unsorted", []int{8, 9, 1, 2, 4, 5}, []int{1, 2, 4, 5, 8, 9}},
		{"empty interval keeps the set", []int{1, 2, 7, 7, 4, 5}, []int{1, 2, 4, 5}},
		{"negative", []int{-5, -2, -2, 1}, []int{-5, 1}},
		{"max end", []int{math.MaxInt - 3, math.MaxInt, 5, 6}, []int{5, 6, math.MaxInt - 3, math.MaxInt}},
		{"min end touching", []int{math.MinInt, 0, 0, 4}, []int{math.MinInt, 4}},
		{"whole range", []int{math.MinInt, math.MaxInt}, []int{math.MinInt, math.MaxInt}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Set{}
			for _, iv := range hiv(tt.adds...) {
				s.Add(iv)
			}
			hwant(t, s, tt.want...)
			hwant(t, hset(tt.adds...), tt.want...)
		})
	}
}

func TestHiddenRemove(t *testing.T) {
	tests := []struct {
		name   string
		start  []int
		remove []int
		want   []int
	}{
		{"from empty", nil, []int{1, 2}, nil},
		{"split in the middle", []int{1, 9}, []int{3, 5}, []int{1, 3, 5, 9}},
		{"cut the head", []int{1, 9}, []int{0, 3}, []int{3, 9}},
		{"cut the tail", []int{1, 9}, []int{7, 20}, []int{1, 7}},
		{"all of it", []int{1, 9}, []int{0, 100}, nil},
		{"exactly it", []int{1, 9}, []int{1, 9}, nil},
		{"the gap between", []int{1, 3, 4, 6}, []int{3, 4}, []int{1, 3, 4, 6}},
		{"touching below", []int{5, 9}, []int{1, 5}, []int{5, 9}},
		{"touching above", []int{5, 9}, []int{9, 12}, []int{5, 9}},
		{"one integer out of the middle", []int{1, 9}, []int{4, 5}, []int{1, 4, 5, 9}},
		{"several at once", []int{0, 4, 6, 10, 12, 16}, []int{2, 14}, []int{0, 2, 14, 16}},
		{"empty interval", []int{1, 9}, []int{4, 4}, []int{1, 9}},
		{"reversed interval", []int{1, 9}, []int{6, 2}, []int{1, 9}},
		{"from the whole range", []int{math.MinInt, math.MaxInt}, []int{0, 1}, []int{math.MinInt, 0, 1, math.MaxInt}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := hset(tt.start...)
			for _, iv := range hiv(tt.remove...) {
				s.Remove(iv)
			}
			hwant(t, s, tt.want...)
		})
	}
}

func TestHiddenContains(t *testing.T) {
	s := hset(1, 3, 4, 6, 10, 11)
	for _, x := range []int{1, 2, 4, 5, 10} {
		if !s.Contains(x) {
			t.Errorf("Contains(%d) = false, want true", x)
		}
	}
	for _, x := range []int{math.MinInt, 0, 3, 6, 7, 11, 12, math.MaxInt} {
		if s.Contains(x) {
			t.Errorf("Contains(%d) = true, want false", x)
		}
	}
	if (&Set{}).Contains(0) {
		t.Error("the empty set contains 0")
	}
	if !hset(math.MinInt, math.MaxInt).Contains(math.MinInt) || hset(math.MinInt, math.MaxInt).Contains(math.MaxInt) {
		t.Error("[MinInt,MaxInt) must hold MinInt and lack MaxInt")
	}
}

func TestHiddenContainsOverlaps(t *testing.T) {
	tests := []struct {
		name     string
		set      []int
		iv       Interval
		contains bool
		overlaps bool
	}{
		{"inside", []int{1, 5}, Interval{2, 4}, true, true},
		{"equal", []int{1, 5}, Interval{1, 5}, true, true},
		{"one past the end", []int{1, 5}, Interval{2, 6}, false, true},
		{"touching only", []int{1, 3}, Interval{3, 4}, false, false},
		{"touching below", []int{3, 5}, Interval{1, 3}, false, false},
		{"across a merged touch", []int{1, 3, 3, 5}, Interval{2, 4}, true, true},
		{"across a gap", []int{1, 3, 4, 6}, Interval{2, 5}, false, true},
		{"inside a gap", []int{1, 3, 6, 8}, Interval{4, 5}, false, false},
		{"empty in the empty set", nil, Interval{3, 3}, true, false},
		{"empty inside", []int{1, 5}, Interval{2, 2}, true, false},
		{"empty outside", []int{1, 5}, Interval{9, 9}, true, false},
		{"reversed", []int{1, 5}, Interval{4, 2}, true, false},
		{"the empty set", nil, Interval{1, 2}, false, false},
		{"second interval", []int{1, 2, 5, 9}, Interval{6, 8}, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := hset(tt.set...)
			if got := s.ContainsInterval(tt.iv); got != tt.contains {
				t.Errorf("ContainsInterval(%v) = %v, want %v", tt.iv, got, tt.contains)
			}
			if got := s.Overlaps(tt.iv); got != tt.overlaps {
				t.Errorf("Overlaps(%v) = %v, want %v", tt.iv, got, tt.overlaps)
			}
		})
	}
}

func TestHiddenLen(t *testing.T) {
	tests := []struct {
		name string
		set  []int
		want int
	}{
		{"empty", nil, 0},
		{"one", []int{1, 2}, 1},
		{"merged", []int{1, 3, 3, 5, 10, 12}, 6},
		{"negative", []int{-5, 5}, 10},
		{"half the range", []int{0, math.MaxInt}, math.MaxInt},
		{"the whole range", []int{math.MinInt, math.MaxInt}, math.MaxInt},
		{"negative half", []int{math.MinInt, 0}, math.MaxInt},
		{"two halves", []int{math.MinInt, -1, 1, math.MaxInt}, math.MaxInt},
		{"just under", []int{math.MaxInt - 10, math.MaxInt}, 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hset(tt.set...).Len(); got != tt.want {
				t.Fatalf("Len() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestHiddenAlgebra(t *testing.T) {
	s := hset(1, 4, 6, 9)
	tests := []struct {
		name string
		got  *Set
		want []int
	}{
		{"union bridges", s.Union(hset(4, 6)), []int{1, 9}},
		{"union apart", s.Union(hset(11, 12)), []int{1, 4, 6, 9, 11, 12}},
		{"union with empty", s.Union(&Set{}), []int{1, 4, 6, 9}},
		{"empty union", (&Set{}).Union(s), []int{1, 4, 6, 9}},
		{"intersect", s.Intersect(hset(3, 7, 8, 20)), []int{3, 4, 6, 7, 8, 9}},
		{"intersect touching", s.Intersect(hset(4, 6)), nil},
		{"intersect inside", s.Intersect(hset(2, 3)), []int{2, 3}},
		{"intersect with empty", s.Intersect(&Set{}), nil},
		{"intersect a big one with many", hset(0, 100).Intersect(hset(1, 2, 3, 4, 5, 6)), []int{1, 2, 3, 4, 5, 6}},
		{"intersect many with a big one", hset(1, 2, 3, 4, 5, 6).Intersect(hset(0, 100)), []int{1, 2, 3, 4, 5, 6}},
		{"intersect two lists", hset(0, 5, 10, 15, 20, 25).Intersect(hset(3, 12, 14, 22)), []int{3, 5, 10, 12, 14, 15, 20, 22}},
		{"subtract the middle", s.Subtract(hset(2, 3, 7, 8)), []int{1, 2, 3, 4, 6, 7, 8, 9}},
		{"subtract everything", s.Subtract(hset(0, 10)), nil},
		{"subtract nothing", s.Subtract(&Set{}), []int{1, 4, 6, 9}},
		{"subtract from empty", (&Set{}).Subtract(s), nil},
		{"complement window", s.Complement(0, 10), []int{0, 1, 4, 6, 9, 10}},
		{"complement inner", s.Complement(2, 7), []int{4, 6}},
		{"complement inside one interval", s.Complement(2, 3), nil},
		{"complement of empty", (&Set{}).Complement(3, 8), []int{3, 8}},
		{"complement empty window", s.Complement(5, 5), nil},
		{"complement reversed window", s.Complement(9, 0), nil},
		{"complement touching start", s.Complement(1, 6), []int{4, 6}},
		{"complement of whole range", hset(0, 1).Complement(math.MinInt, math.MaxInt), []int{math.MinInt, 0, 1, math.MaxInt}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hwant(t, tt.got, tt.want...)
		})
	}
	hwant(t, s, 1, 4, 6, 9)
}

func TestHiddenOperandsUntouched(t *testing.T) {
	a := hset(1, 4, 6, 9)
	b := hset(3, 7)
	_ = a.Union(b)
	_ = a.Intersect(b)
	_ = a.Subtract(b)
	_ = a.Complement(0, 20)
	hwant(t, a, 1, 4, 6, 9)
	hwant(t, b, 3, 7)
}

func TestHiddenNoSharedMemory(t *testing.T) {
	a := hset(1, 4, 6, 9)
	b := hset(20, 30)

	u := a.Union(&Set{})
	u.Add(Interval{4, 6})
	u.Remove(Interval{1, 2})
	hwant(t, a, 1, 4, 6, 9)

	e := (&Set{}).Union(a)
	e.Remove(Interval{1, 4})
	e.Add(Interval{50, 60})
	hwant(t, a, 1, 4, 6, 9)

	d := a.Subtract(&Set{})
	d.Remove(Interval{0, 100})
	hwant(t, a, 1, 4, 6, 9)

	got := a.Intervals()
	got[0] = Interval{100, 200}
	hwant(t, a, 1, 4, 6, 9)

	n := New(a.Intervals()...)
	n.Add(Interval{4, 6})
	hwant(t, a, 1, 4, 6, 9)

	x := a.Union(b)
	y := x.Union(&Set{})
	y.Remove(Interval{25, 26})
	hwant(t, x, 1, 4, 6, 9, 20, 30)
}

func TestHiddenEqual(t *testing.T) {
	tests := []struct {
		name string
		a, b *Set
		want bool
	}{
		{"both empty", &Set{}, New(), true},
		{"same", hset(1, 3), hset(1, 3), true},
		{"built differently", hset(1, 3, 3, 5), hset(1, 5), true},
		{"different", hset(1, 3), hset(1, 4), false},
		{"empty and not", &Set{}, hset(1, 2), false},
		{"after remove", hset(1, 9).Subtract(hset(3, 5)), hset(1, 3, 5, 9), true},
		{"empty added", hset(1, 3, 7, 7), hset(1, 3), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.a.Equal(tt.b); got != tt.want {
				t.Errorf("Equal = %v, want %v", got, tt.want)
			}
			if got := tt.b.Equal(tt.a); got != tt.want {
				t.Errorf("reverse Equal = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHiddenString(t *testing.T) {
	tests := []struct {
		set  []int
		want string
	}{
		{nil, "{}"},
		{[]int{1, 3}, "[1,3)"},
		{[]int{5, 9, 1, 3}, "[1,3) [5,9)"},
		{[]int{1, 3, 3, 5}, "[1,5)"},
		{[]int{-4, -1, 2, 3}, "[-4,-1) [2,3)"},
		{[]int{7, 7}, "{}"},
		{[]int{math.MinInt, math.MaxInt}, "[-9223372036854775808,9223372036854775807)"},
	}
	for _, tt := range tests {
		if got := hset(tt.set...).String(); got != tt.want {
			t.Errorf("String() of %v = %q, want %q", tt.set, got, tt.want)
		}
	}
	if got := (&Set{}).String(); got != "{}" {
		t.Errorf("zero Set String() = %q, want {}", got)
	}
}

func TestHiddenParse(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []int
	}{
		{"empty set", "{}", nil},
		{"padded empty set", "  {}\n", nil},
		{"one", "[1,3)", []int{1, 3}},
		{"two", "[1,3) [5,9)", []int{1, 3, 5, 9}},
		{"unsorted and touching", "[5,9) [1,3) [3,4)", []int{1, 4, 5, 9}},
		{"overlapping", "[1,6) [4,9)", []int{1, 9}},
		{"tabs and newlines", "\t[1,3)\n\n[5,9)  \r\n", []int{1, 3, 5, 9}},
		{"negative", "[-5,-2) [-1,0)", []int{-5, -2, -1, 0}},
		{"empty interval", "[3,3)", nil},
		{"empty interval among others", "[1,2) [9,9) [4,5)", []int{1, 2, 4, 5}},
		{"zero", "[0,1)", []int{0, 1}},
		{"limits", "[-9223372036854775808,9223372036854775807)", []int{math.MinInt, math.MaxInt}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := Parse(tt.text)
			if err != nil {
				t.Fatalf("Parse(%q) error: %v", tt.text, err)
			}
			hwant(t, s, tt.want...)
		})
	}
}

func TestHiddenParseErrors(t *testing.T) {
	for _, text := range []string{
		"",
		"   \n",
		"[5,3)",
		"[1,3) [9,2)",
		"[1, 3)",
		"[1 ,3)",
		"[1,3)[5,9)",
		"[1,3), [5,9)",
		"{[1,3)}",
		"{} {}",
		"{} [1,2)",
		"[1,3]",
		"(1,3)",
		"[1,3",
		"1,3)",
		"1,3",
		"[1;3)",
		"[1,3,5)",
		"[,3)",
		"[1,)",
		"[,)",
		"[a,3)",
		"[1,3.5)",
		"[+1,3)",
		"[1,+3)",
		"[0x1,3)",
		"[--1,3)",
		"[1,9223372036854775808)",
		"[-9223372036854775809,0)",
		"[1,3) x",
		"[]",
	} {
		s, err := Parse(text)
		if err == nil {
			t.Errorf("Parse(%q) = %v, want an error", text, s)
			continue
		}
		if !errors.Is(err, ErrSyntax) {
			t.Errorf("Parse(%q) error = %v, want one that wraps ErrSyntax", text, err)
		}
		if s != nil {
			t.Errorf("Parse(%q) returned a non-nil set with an error", text)
		}
	}
}

func TestHiddenParseRoundTrip(t *testing.T) {
	for _, s := range []*Set{
		{},
		hset(1, 3),
		hset(-9, -2, 0, 4, 100, 101),
		hset(math.MinInt, math.MaxInt),
		hset(1, 9).Subtract(hset(3, 5)),
	} {
		got, err := Parse(s.String())
		if err != nil {
			t.Fatalf("Parse(%q) error: %v", s.String(), err)
		}
		if !got.Equal(s) {
			t.Errorf("Parse(%q) = %v", s.String(), got)
		}
	}
}

// TestHiddenAgainstModel checks the whole algebra against a plain bitmap on a
// small window, over many pseudo-random sets.
func TestHiddenAgainstModel(t *testing.T) {
	const w = 24
	seed := uint32(12345)
	next := func(n int) int {
		seed = seed*1664525 + 1013904223
		return int(seed>>8) % n
	}
	build := func() (*Set, [w]bool) {
		var bits [w]bool
		s := &Set{}
		for i := 0; i < 1+next(6); i++ {
			lo, hi := next(w), next(w+1)
			add := next(3) != 0
			iv := Interval{lo, hi}
			if add {
				s.Add(iv)
			} else {
				s.Remove(iv)
			}
			for x := lo; x < hi; x++ {
				bits[x] = add
			}
		}
		return s, bits
	}
	check := func(t *testing.T, what string, s *Set, bits [w]bool) {
		t.Helper()
		n := 0
		for x := 0; x < w; x++ {
			if s.Contains(x) != bits[x] {
				t.Fatalf("%s: Contains(%d) = %v, want %v (set %v)", what, x, s.Contains(x), bits[x], s)
			}
			if bits[x] {
				n++
			}
		}
		if s.Len() != n {
			t.Fatalf("%s: Len() = %d, want %d (set %v)", what, s.Len(), n, s)
		}
		prev := -2
		for _, iv := range s.Intervals() {
			if iv.Empty() || iv.Lo <= prev {
				t.Fatalf("%s: not canonical: %v", what, s)
			}
			prev = iv.Hi
		}
	}
	for i := 0; i < 400; i++ {
		a, abits := build()
		b, bbits := build()
		check(t, "a", a, abits)
		var u, in, sub, comp [w]bool
		lo, hi := next(w), next(w+1)
		for x := 0; x < w; x++ {
			u[x] = abits[x] || bbits[x]
			in[x] = abits[x] && bbits[x]
			sub[x] = abits[x] && !bbits[x]
			comp[x] = x >= lo && x < hi && !abits[x]
		}
		check(t, "union", a.Union(b), u)
		check(t, "intersect", a.Intersect(b), in)
		check(t, "subtract", a.Subtract(b), sub)
		cs := a.Complement(lo, hi)
		check(t, "complement", cs, comp)
		for _, iv := range cs.Intervals() {
			if iv.Lo < lo || iv.Hi > hi {
				t.Fatalf("complement %v leaves the window [%d,%d)", cs, lo, hi)
			}
		}
		again, err := Parse(a.String())
		if err != nil || !again.Equal(a) {
			t.Fatalf("round trip of %v gave %v, %v", a, again, err)
		}
	}
}
EOF

go test -race ./...

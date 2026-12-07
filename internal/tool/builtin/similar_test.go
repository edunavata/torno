package builtin

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

// TestRatio pins the ratio down against values computed by hand from Python's
// difflib.SequenceMatcher.ratio(): matching characters (at most the smaller
// count per byte) of the matching blocks over the total length.
func TestRatio(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want float64
	}{
		{name: "two empty strings are identical", a: "", b: "", want: 1},
		{name: "identical", a: "abc", b: "abc", want: 1},
		{name: "one empty", a: "abc", b: "", want: 0},
		{name: "disjoint", a: "abc", b: "xyz", want: 0},
		{name: "one changed character", a: "abcd", b: "abce", want: 0.75},
		{name: "same characters reordered", a: "ab", b: "ba", want: 0.5},
		{name: "one changed token", a: "two three four", b: "two THREE four", want: 0.6428571428571429},
		{name: "one extra space", a: "hello world", b: "hello  world", want: 0.9565217391304348},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ratio(tc.a, tc.b); math.Abs(got-tc.want) > 1e-9 {
				t.Errorf("ratio(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

// TestClosestHintBigOldStringIsQuick checks that a near-4 KB old_string over a
// 2000-line file of near-identical lines still returns a hint quickly: the
// search must not compute the exact ratio of every window.
func TestClosestHintBigOldStringIsQuick(t *testing.T) {
	var file strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&file, "func f%04d() { return 1234567890 }\n", i%100)
	}
	// 110 lines of 36 bytes (3960 bytes, under the byte limit), the first one
	// changed, so that the window at line 500 is the one worth scoring.
	var old strings.Builder
	for i := range 110 {
		head := "f"
		if i == 0 {
			head = "g"
		}
		fmt.Fprintf(&old, "func %s%04d() { return 1234567890 }\n", head, (500+i)%100)
	}
	start := time.Now()
	hint, err := closestHint(context.Background(), file.String(), old.String())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hint, "closest match") {
		t.Errorf("hint = %q, want a closest match", hint)
	}
	if elapsed > 2*time.Second {
		t.Errorf("closestHint took %v, want under 2s", elapsed)
	}
	t.Logf("closestHint of a %d-byte old_string took %v", old.Len(), elapsed)
}

// TestLineDelta pins the tolerance down: only trailing whitespace and one
// uniform indentation difference may pass, nothing else.
func TestLineDelta(t *testing.T) {
	tests := []struct {
		name      string
		want, got string
		extra     string
		dir       int
		ok        bool
	}{
		{name: "identical", want: "a", got: "a", ok: true},
		{name: "trailing whitespace", want: "a", got: "a  ", ok: true},
		{name: "deeper", want: "    a", got: "        a", extra: "    ", dir: 1, ok: true},
		{name: "shallower", want: "        a", got: "    a", extra: "    ", dir: -1, ok: true},
		{name: "tabs", want: "\ta", got: "\t\ta", extra: "\t", dir: 1, ok: true},
		{name: "tabs and spaces do not mix", want: "\ta", got: "    a"},
		{name: "changed token", want: "a b", got: "a c"},
		{name: "changed token and deeper", want: "a b", got: "    a c"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			extra, dir, ok := lineDelta(tc.want, tc.got)
			if ok != tc.ok || extra != tc.extra || dir != tc.dir {
				t.Errorf("lineDelta(%q, %q) = %q, %d, %v; want %q, %d, %v", tc.want, tc.got, extra, dir, ok, tc.extra, tc.dir, tc.ok)
			}
		})
	}
}

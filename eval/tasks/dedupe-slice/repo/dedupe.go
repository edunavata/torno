// Package dedupe removes repeated values from slices.
package dedupe

import "sort"

// Strings returns in with the duplicates removed.
func Strings(in []string) []string {
	sort.Strings(in)
	out := in[:0]
	for i, s := range in {
		if i > 0 && in[i-1] == s {
			continue
		}
		out = append(out, s)
	}
	return out
}

// Ints returns in with the duplicates removed.
func Ints(in []int) []int {
	sort.Ints(in)
	out := in[:0]
	for i, n := range in {
		if i > 0 && in[i-1] == n {
			continue
		}
		out = append(out, n)
	}
	return out
}

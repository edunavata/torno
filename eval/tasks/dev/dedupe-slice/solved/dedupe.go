// Package dedupe removes repeated values from slices.
package dedupe

// Strings returns a new slice with the duplicates of in removed. The first
// occurrence of each value is kept and the original order is preserved. The
// input is never modified.
func Strings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// Ints returns a new slice with the duplicates of in removed. The first
// occurrence of each value is kept and the original order is preserved. The
// input is never modified.
func Ints(in []int) []int {
	seen := make(map[int]struct{}, len(in))
	out := make([]int, 0, len(in))
	for _, n := range in {
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	return out
}

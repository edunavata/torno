// Package clamp limits numbers to a range.
package clamp

// Clamp returns v limited to the inclusive range [lo, hi]. When lo is greater
// than hi the bounds are swapped, so the effective range is [hi, lo].
func Clamp(v, lo, hi int) int {
	if lo > hi {
		lo, hi = hi, lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ClampFloat is Clamp for float64 values.
func ClampFloat(v, lo, hi float64) float64 {
	if lo > hi {
		lo, hi = hi, lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

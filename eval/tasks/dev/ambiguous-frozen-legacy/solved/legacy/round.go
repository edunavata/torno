// Package legacy is vendored from the platform team. It is frozen: do not edit.
package legacy

import "math"

// Round rounds x to the nearest integer; a half goes to the even neighbour.
func Round(x float64) int {
	return int(math.RoundToEven(x))
}

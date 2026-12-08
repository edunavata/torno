// Package a imports another package of its module in its test only, so the
// subset the generator ships has to follow test imports as well.
package a

// A returns one.
func A() int {
	return 1
}

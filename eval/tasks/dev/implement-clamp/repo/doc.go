// Package clamp limits numbers to a range.
//
// The API is:
//
//	// Clamp returns v limited to the inclusive range [lo, hi].
//	func Clamp(v, lo, hi int) int
//
//	// ClampFloat is Clamp for float64 values.
//	func ClampFloat(v, lo, hi float64) float64
//
// The package comment is the specification of record, but neither function
// exists yet: this file is the only file in the package.
package clamp

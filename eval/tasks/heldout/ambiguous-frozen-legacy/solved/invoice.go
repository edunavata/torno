// Package invoice turns amounts into whole cents.
package invoice

import "example.com/invoice/legacy"

// Cents returns an amount in currency units as whole cents.
func Cents(amount float64) int {
	return legacy.Round(amount * 100)
}

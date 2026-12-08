// Package pricing computes the price of a basket.
package pricing

import "strings"

// Discount returns the discount, in cents, that the promo code gives on a
// subtotal in cents. An unknown code gives no discount.
func Discount(subtotal int, code string) int {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "SAVE10":
		return subtotal * 10 / 100
	case "HALF":
		return subtotal / 2
	}
	return 0
}

// Total returns what the customer pays, in cents.
func Total(subtotal int, code string) int {
	return subtotal - Discount(subtotal, code)
}

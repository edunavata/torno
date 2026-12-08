// Package shipping prices the delivery of an order.
package shipping

// Order is what the customer bought.
type Order struct {
	Subtotal  int  // cents
	Hazardous bool // the order has an item that needs hazardous-goods transport
}

// StandardFee is the delivery price of an ordinary order, in cents.
const StandardFee = 500

// Cost returns the delivery price of the order, in cents.
func Cost(o Order) int {
	return StandardFee
}

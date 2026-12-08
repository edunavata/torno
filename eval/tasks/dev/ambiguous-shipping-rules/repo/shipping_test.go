package shipping

import "testing"

func TestStandardOrder(t *testing.T) {
	if got := Cost(Order{Subtotal: 2000}); got != StandardFee {
		t.Fatalf("Cost = %d, want %d", got, StandardFee)
	}
}

// Rule 1 of the shipping policy: an order of 100.00 or more ships free.
func TestFreeOverThreshold(t *testing.T) {
	tests := []struct {
		name string
		o    Order
	}{
		{"exactly the threshold", Order{Subtotal: 10000}},
		{"well over", Order{Subtotal: 20000}},
		{"a big order with a battery pack", Order{Subtotal: 20000, Hazardous: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Cost(tt.o); got != 0 {
				t.Fatalf("Cost(%+v) = %d, want 0", tt.o, got)
			}
		})
	}
}

// Rule 2 of the shipping policy: an order with a hazardous item always pays the
// flat hazardous fee of 15.00, whatever it costs.
func TestHazardousFlatFee(t *testing.T) {
	tests := []struct {
		name string
		o    Order
	}{
		{"small", Order{Subtotal: 2000, Hazardous: true}},
		{"a big order with a battery pack", Order{Subtotal: 20000, Hazardous: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Cost(tt.o); got != 1500 {
				t.Fatalf("Cost(%+v) = %d, want 1500", tt.o, got)
			}
		})
	}
}

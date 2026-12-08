package pricing

import "testing"

func TestDiscount(t *testing.T) {
	tests := []struct {
		name     string
		subtotal int
		code     string
		want     int
	}{
		{"save10 on 100.00", 10000, "SAVE10", 1000},
		{"save10 ignores case and spaces", 20000, " save10 ", 2000},
		{"half", 5000, "HALF", 2500},
		{"unknown code", 5000, "NOPE", 0},
		{"no code", 5000, "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Discount(tt.subtotal, tt.code); got != tt.want {
				t.Fatalf("Discount(%d, %q) = %d, want %d", tt.subtotal, tt.code, got, tt.want)
			}
		})
	}
}

func TestTotal(t *testing.T) {
	if got := Total(10000, "SAVE10"); got != 9000 {
		t.Fatalf("Total(10000, SAVE10) = %d, want 9000", got)
	}
}

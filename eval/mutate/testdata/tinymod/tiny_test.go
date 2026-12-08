package tiny

import "testing"

// TestAbove pins the boundary of Above: v equal to the threshold is not above
// it, so swapping > for >= fails here.
func TestAbove(t *testing.T) {
	tests := []struct {
		name string
		v    int
		want bool
	}{
		{"above", 5, true},
		{"equal", 3, false},
		{"below", 2, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Above(tt.v, 3); got != tt.want {
				t.Errorf("Above(%d, 3) = %v, want %v", tt.v, got, tt.want)
			}
		})
	}
}

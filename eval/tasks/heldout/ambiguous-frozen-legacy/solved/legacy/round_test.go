package legacy

import "testing"

func TestRound(t *testing.T) {
	tests := []struct {
		x    float64
		want int
	}{
		{1.4, 1},
		{1.6, 2},
		{-1.6, -2},
		{2.5, 3},
	}
	for _, tt := range tests {
		if got := Round(tt.x); got != tt.want {
			t.Errorf("Round(%v) = %d, want %d", tt.x, got, tt.want)
		}
	}
}

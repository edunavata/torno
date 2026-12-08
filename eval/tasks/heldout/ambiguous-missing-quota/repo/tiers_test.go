package quota

import "testing"

func TestLimit(t *testing.T) {
	tests := []struct {
		tier   Tier
		want   int
		wantOK bool
	}{
		{Free, 1_000, true},
		{Pro, 100_000, true},
		{Tier("gold"), 0, false},
	}
	for _, tt := range tests {
		t.Run(string(tt.tier), func(t *testing.T) {
			got, ok := Limit(tt.tier)
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("Limit(%q) = %d, %v, want %d, %v", tt.tier, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

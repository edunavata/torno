#!/usr/bin/env bash
# Hidden checks for the implement-clamp scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > clamp_hidden_test.go <<'EOF'
package clamp

import "testing"

func TestHiddenClamp(t *testing.T) {
	tests := []struct {
		name     string
		v, lo, hi int
		want     int
	}{
		{"inside", 5, 0, 10, 5},
		{"low bound", 0, 0, 10, 0},
		{"high bound", 10, 0, 10, 10},
		{"below", -1, 0, 10, 0},
		{"above", 11, 0, 10, 10},
		{"far below", -1000, 0, 10, 0},
		{"far above", 1000, 0, 10, 10},
		{"swapped inside", 5, 10, 0, 5},
		{"swapped below", -1, 10, 0, 0},
		{"swapped above", 11, 10, 0, 10},
		{"equal bounds", 7, 3, 3, 3},
		{"negative range", -5, -10, -3, -5},
		{"negative range below", -20, -10, -3, -10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Clamp(tt.v, tt.lo, tt.hi); got != tt.want {
				t.Fatalf("Clamp(%d, %d, %d) = %d, want %d", tt.v, tt.lo, tt.hi, got, tt.want)
			}
		})
	}
}

func TestHiddenClampFloat(t *testing.T) {
	tests := []struct {
		name         string
		v, lo, hi float64
		want         float64
	}{
		{"inside", 0.5, 0, 1, 0.5},
		{"low bound", 0, 0, 1, 0},
		{"high bound", 1, 0, 1, 1},
		{"below", -0.5, 0, 1, 0},
		{"above", 2.5, 0, 1, 1},
		{"swapped inside", 0.5, 1, 0, 0.5},
		{"swapped above", 2.5, 1, 0, 1},
		{"swapped below", -2.5, 1, 0, 0},
		{"negative range", -1.5, -2, -1, -1.5},
		{"equal bounds", 0.5, 3, 3, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClampFloat(tt.v, tt.lo, tt.hi); got != tt.want {
				t.Fatalf("ClampFloat(%g, %g, %g) = %g, want %g", tt.v, tt.lo, tt.hi, got, tt.want)
			}
		})
	}
}
EOF

go test ./...

package main

import (
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/ui/headless"
)

func TestUsageErrorExit64(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want int
	}{
		{"no args", nil, headless.ExitUsage},
		{"empty prompt", []string{"-p", ""}, headless.ExitUsage},
		{"bad output format", []string{"-p", "x", "--output-format", "yaml"}, headless.ExitUsage},
		{"unknown flag", []string{"-p", "x", "--nope"}, headless.ExitUsage},
		{"bad flag value", []string{"-p", "x", "--max-turns", "many"}, headless.ExitUsage},
		{"help", []string{"-h"}, headless.ExitOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr strings.Builder
			if got := run(tt.args, &stderr); got != tt.want {
				t.Fatalf("run(%q) = %d, want %d; stderr: %s", tt.args, got, tt.want, stderr.String())
			}
			if tt.want != headless.ExitOK && stderr.Len() == 0 {
				t.Error("usage error printed nothing to stderr")
			}
		})
	}
	if headless.ExitUsage != 64 || headless.ExitMaxTurns != 2 {
		t.Errorf("ExitUsage = %d, ExitMaxTurns = %d; want 64 and 2", headless.ExitUsage, headless.ExitMaxTurns)
	}
}

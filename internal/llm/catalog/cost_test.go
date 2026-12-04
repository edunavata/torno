package catalog

import (
	"math"
	"testing"

	"github.com/edunavata/torno/internal/llm"
)

func TestCost(t *testing.T) {
	tests := []struct {
		name string
		m    Model
		u    llm.Usage
		want float64
	}{
		{"plain", Model{PromptPrice: 1, CompletionPrice: 2}, llm.Usage{InputTokens: 10, OutputTokens: 5}, 20},
		{"cache read price", Model{PromptPrice: 1, CompletionPrice: 2, CacheReadPrice: 0.1}, llm.Usage{InputTokens: 10, CachedTokens: 4, OutputTokens: 1}, 6 + 0.4 + 2},
		{"no cache price falls back to prompt", Model{PromptPrice: 1}, llm.Usage{InputTokens: 10, CachedTokens: 4}, 10},
		{"cached above input", Model{PromptPrice: 1, CacheReadPrice: 1}, llm.Usage{InputTokens: 2, CachedTokens: 3}, 3},
		{"free", Model{}, llm.Usage{InputTokens: 100, OutputTokens: 100}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.m.Cost(tt.u); math.Abs(got-tt.want) > 1e-9 {
				t.Fatalf("Cost = %v, want %v", got, tt.want)
			}
		})
	}
}

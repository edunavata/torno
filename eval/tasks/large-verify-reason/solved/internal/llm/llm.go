// Package llm defines the provider-agnostic types and interfaces the core uses
// to talk to a language model. This copy holds only what internal/eval reads.
package llm

// Usage is token accounting for one response.
type Usage struct {
	InputTokens      int     `json:"input_tokens"`
	OutputTokens     int     `json:"output_tokens"`
	CachedTokens     int     `json:"cached_tokens"`
	CacheWriteTokens int     `json:"cache_write_tokens"`
	ReasoningTokens  int     `json:"reasoning_tokens"`
	CostUSD          float64 `json:"cost_usd"`
}

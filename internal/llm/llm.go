// Package llm defines the provider-agnostic types and interfaces the core uses
// to talk to a language model.
package llm

import "context"

// Provider streams a model response for a request.
type Provider interface {
	Stream(ctx context.Context, req Request) (Stream, error)
}

// Stream yields chunks of one response. Cancel the ctx given to Provider.Stream to abort.
type Stream interface {
	// Next returns the next chunk, or io.EOF when the response is finished.
	Next() (Chunk, error)
	Close() error
}

// Request is one model call.
type Request struct {
	Model     string     `json:"model"`
	System    string     `json:"system,omitempty"`
	Messages  []Message  `json:"messages"`
	Tools     []ToolSpec `json:"tools,omitempty"`
	SessionID string     `json:"session_id,omitempty"` // for OpenRouter caching
	MaxTokens int        `json:"max_tokens,omitempty"`
}

// Chunk is one increment of a streamed response. Tool calls arrive complete.
type Chunk struct {
	Text         string    `json:"text,omitempty"`
	Reasoning    string    `json:"reasoning,omitempty"`
	ToolCall     *ToolCall `json:"tool_call,omitempty"`
	Usage        *Usage    `json:"usage,omitempty"`
	FinishReason string    `json:"finish_reason,omitempty"`
}

// Usage is token accounting for one response.
type Usage struct {
	InputTokens      int     `json:"input_tokens"`
	OutputTokens     int     `json:"output_tokens"`
	CachedTokens     int     `json:"cached_tokens"`
	CacheWriteTokens int     `json:"cache_write_tokens"`
	ReasoningTokens  int     `json:"reasoning_tokens"`
	CostUSD          float64 `json:"cost_usd"` // usage.cost from OpenRouter; if missing, computed from catalog
}

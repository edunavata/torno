// Package llm defines the provider-agnostic types and interfaces the core uses
// to talk to a language model.
package llm

import (
	"context"
	"encoding/json"
	"time"
)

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
	// OnRetry, if set, is called before the provider waits to retry a failed
	// attempt that produced no output. attempt counts retries from 1.
	OnRetry func(attempt int, wait time.Duration, err error) `json:"-"`
}

// Chunk is one increment of a streamed response. Tool calls arrive complete.
type Chunk struct {
	Text         string    `json:"text,omitempty"`
	Reasoning    string    `json:"reasoning,omitempty"`
	ToolCall     *ToolCall `json:"tool_call,omitempty"`
	Usage        *Usage    `json:"usage,omitempty"`
	FinishReason string    `json:"finish_reason,omitempty"` // one of the Finish* constants
	// ProviderData is opaque provider state (e.g. reasoning_details) the caller
	// accumulates into Message.ProviderData.
	ProviderData json.RawMessage `json:"provider_data,omitempty"`
}

// Normalized Chunk.FinishReason values. Providers translate their own to these.
const (
	FinishStop      = "stop"
	FinishToolCalls = "tool_calls"
	FinishLength    = "length"
	FinishError     = "error"
)

// StreamError is a failure while reading a response stream. The partial response
// must be discarded; if Retryable, the caller may repeat the whole request.
type StreamError struct {
	Retryable bool
	Err       error
}

func (e *StreamError) Error() string { return "stream: " + e.Err.Error() }
func (e *StreamError) Unwrap() error { return e.Err }

// Usage is token accounting for one response.
type Usage struct {
	InputTokens      int     `json:"input_tokens"`
	OutputTokens     int     `json:"output_tokens"`
	CachedTokens     int     `json:"cached_tokens"`
	CacheWriteTokens int     `json:"cache_write_tokens"`
	ReasoningTokens  int     `json:"reasoning_tokens"`
	CostUSD          float64 `json:"cost_usd"` // usage.cost from OpenRouter; if missing, computed from catalog
}

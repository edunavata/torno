package openai

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/edunavata/torno/internal/llm"
)

type chatRequest struct {
	Model         string            `json:"model"`
	Messages      []wireMessage     `json:"messages"`
	Tools         []wireTool        `json:"tools,omitempty"`
	Stream        bool              `json:"stream"`
	StreamOptions streamOptions     `json:"stream_options"`
	Usage         usageOptions      `json:"usage"` // OpenRouter: report usage.cost
	MaxTokens     int               `json:"max_tokens,omitempty"`
	SessionID     string            `json:"session_id,omitempty"`
	Reasoning     *reasoningOptions `json:"reasoning,omitempty"`
}

type reasoningOptions struct {
	Effort string `json:"effort"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type usageOptions struct {
	Include bool `json:"include"`
}

type wireMessage struct {
	Role             string          `json:"role"`
	Content          any             `json:"content"` // string, or []contentPart for an Anthropic cache breakpoint; null on assistant messages with only tool calls
	Reasoning        string          `json:"reasoning,omitempty"`
	ReasoningDetails json.RawMessage `json:"reasoning_details,omitempty"`
	ToolCalls        []wireToolCall  `json:"tool_calls,omitempty"`
	ToolCallID       string          `json:"tool_call_id,omitempty"`
}

// contentPart is one entry of the content array Anthropic needs to carry a
// cache_control breakpoint. Everything else keeps a plain string content.
type contentPart struct {
	Type         string        `json:"type"`
	Text         string        `json:"text"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

type cacheControl struct {
	Type string `json:"type"`
}

const (
	// maxCacheBreakpoints is OpenRouter's cap on cache_control breakpoints per request.
	maxCacheBreakpoints = 4
	// conversationCacheBreakpoints is how many of them mark the last messages.
	conversationCacheBreakpoints = 2
)

type wireToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}

type wireFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type wireTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

// buildRequest encodes req as a streaming Chat Completions body. Reasoning and
// ProviderData (reasoning_details) are sent back unchanged.
//
// Anthropic models only cache when the request marks breakpoints with
// cache_control: the system message and the last conversationCacheBreakpoints
// messages with content carry it, still under maxCacheBreakpoints in total.
func buildRequest(req llm.Request) ([]byte, error) {
	anthropic := strings.HasPrefix(req.Model, "anthropic/")
	cr := chatRequest{
		Model:         req.Model,
		Stream:        true,
		StreamOptions: streamOptions{IncludeUsage: true},
		Usage:         usageOptions{Include: true},
		MaxTokens:     req.MaxTokens,
		SessionID:     req.SessionID,
	}
	if req.Reasoning != "" {
		cr.Reasoning = &reasoningOptions{Effort: req.Reasoning}
	}
	if req.System != "" {
		wm := wireMessage{Role: string(llm.RoleSystem)}
		if anthropic {
			wm.Content = cacheParts(req.System)
		} else {
			wm.Content = &req.System
		}
		cr.Messages = append(cr.Messages, wm)
	}
	breaks := lastCacheBreakpoints(req.Messages, anthropic)
	for i, m := range req.Messages {
		wm := wireMessage{
			Role:             string(m.Role),
			Reasoning:        m.Reasoning,
			ReasoningDetails: m.ProviderData,
			ToolCallID:       m.ToolCallID,
		}
		if m.Content != "" || len(m.ToolCalls) == 0 {
			if breaks[i] {
				wm.Content = cacheParts(m.Content)
			} else {
				content := m.Content
				wm.Content = &content
			}
		}
		for _, tc := range m.ToolCalls {
			args := string(tc.Input)
			if tc.Malformed { // resend the model's original text
				_ = json.Unmarshal(tc.Input, &args)
			}
			if args == "" {
				args = "{}"
			}
			wm.ToolCalls = append(wm.ToolCalls, wireToolCall{ID: tc.ID, Type: "function",
				Function: wireFunction{Name: tc.Name, Arguments: args}})
		}
		cr.Messages = append(cr.Messages, wm)
	}
	for _, t := range req.Tools {
		var wt wireTool
		wt.Type = "function"
		wt.Function.Name = t.Name
		wt.Function.Description = t.Description
		wt.Function.Parameters = t.Schema
		if len(wt.Function.Parameters) == 0 {
			wt.Function.Parameters = json.RawMessage(`{"type":"object"}`)
		}
		cr.Tools = append(cr.Tools, wt)
	}
	b, err := json.Marshal(cr)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	return b, nil
}

// cacheParts wraps text as a single text part carrying an ephemeral
// cache_control breakpoint.
func cacheParts(text string) []contentPart {
	return []contentPart{{Type: "text", Text: text, CacheControl: &cacheControl{Type: "ephemeral"}}}
}

// lastCacheBreakpoints returns the indices of the last
// conversationCacheBreakpoints messages that carry content, or nil for
// non-Anthropic models. Messages with tool calls and no text have no content to
// mark and are skipped.
func lastCacheBreakpoints(msgs []llm.Message, anthropic bool) map[int]bool {
	if !anthropic {
		return nil
	}
	breaks := make(map[int]bool, conversationCacheBreakpoints)
	for i := len(msgs) - 1; i >= 0 && len(breaks) < conversationCacheBreakpoints; i-- {
		if m := msgs[i]; len(m.ToolCalls) > 0 && m.Content == "" {
			continue
		}
		breaks[i] = true
	}
	return breaks
}

// streamChunk is one SSE data payload.
type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content          string          `json:"content"`
			Reasoning        string          `json:"reasoning"`
			ReasoningDetails json.RawMessage `json:"reasoning_details"`
			ToolCalls        []struct {
				Index    int          `json:"index"`
				ID       string       `json:"id"`
				Function wireFunction `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int     `json:"prompt_tokens"`
		CompletionTokens    int     `json:"completion_tokens"`
		Cost                float64 `json:"cost"`
		PromptTokensDetails struct {
			CachedTokens     int `json:"cached_tokens"`
			CacheWriteTokens int `json:"cache_write_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionTokensDetails struct {
			ReasoningTokens int `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	} `json:"usage"`
	Error *errorBody `json:"error"`
}

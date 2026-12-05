package openai

import (
	"encoding/json"
	"fmt"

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
	Content          *string         `json:"content"` // null on assistant messages with only tool calls
	Reasoning        string          `json:"reasoning,omitempty"`
	ReasoningDetails json.RawMessage `json:"reasoning_details,omitempty"`
	ToolCalls        []wireToolCall  `json:"tool_calls,omitempty"`
	ToolCallID       string          `json:"tool_call_id,omitempty"`
}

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
func buildRequest(req llm.Request) ([]byte, error) {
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
		cr.Messages = append(cr.Messages, wireMessage{Role: string(llm.RoleSystem), Content: &req.System})
	}
	for _, m := range req.Messages {
		wm := wireMessage{
			Role:             string(m.Role),
			Reasoning:        m.Reasoning,
			ReasoningDetails: m.ProviderData,
			ToolCallID:       m.ToolCallID,
		}
		if m.Content != "" || len(m.ToolCalls) == 0 {
			content := m.Content
			wm.Content = &content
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

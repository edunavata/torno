package llm

import "encoding/json"

// Role is the author of a Message.
type Role string

// Message roles.
const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message is one conversation entry. It is persisted as-is in the session JSONL,
// so its JSON tags are stable.
type Message struct {
	Role       Role       `json:"role"`
	Content    string     `json:"content,omitempty"`
	Reasoning  string     `json:"reasoning,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`   // assistant messages
	ToolCallID string     `json:"tool_call_id,omitempty"` // tool messages
	// IsError marks a tool message that reports a failure. It is not sent to the provider.
	IsError bool `json:"is_error,omitempty"`
	// Denied marks a tool message whose call the permission engine refused. It
	// implies IsError and, like it, is not sent to the provider.
	Denied bool `json:"denied,omitempty"`
	// ProviderData is opaque provider-specific state (e.g. OpenRouter reasoning_details),
	// resent unchanged on later requests.
	ProviderData json.RawMessage `json:"provider_data,omitempty"`
	// Model is the model that produced an assistant message. Reasoning and
	// ProviderData are only valid for that model.
	Model string `json:"model,omitempty"`
}

// ToolCall is a complete model request to run a tool.
type ToolCall struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
	// Malformed is set when the model's arguments were not valid JSON; Input then
	// holds them as a JSON string.
	Malformed bool `json:"malformed,omitempty"`
}

// ToolSpec describes a tool to the model.
type ToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"schema"` // JSON Schema of the input
}

// InterruptedText is the content of the synthetic assistant message that closes
// a turn cut short by an error or a cancellation, so two user messages are
// never adjacent.
const InterruptedText = "[interrupted]"

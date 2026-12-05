package agent

import (
	"time"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

// Event is something the agent reports to its consumer (TUI, headless, eval).
type Event interface{ isEvent() }

// TurnEnd.Reason values, besides the model's own finish reason ("stop", "length").
const (
	ReasonMaxTurns  = "max_turns"
	ReasonCancelled = "cancelled"
	ReasonError     = "error"
)

type (
	// TurnStart opens a Run.
	TurnStart struct{}
	// TextDelta is a piece of assistant text.
	TextDelta struct{ Text string }
	// ReasoningDelta is a piece of model reasoning.
	ReasoningDelta struct{ Text string }
	// ToolCallStart is emitted before a tool runs.
	ToolCallStart struct{ Call llm.ToolCall }
	// PermissionRequest asks the consumer to allow or deny Call. Answer exactly
	// once on Reply (buffered, never blocks). If the run is cancelled first the
	// call is denied. Without an answer the Run does not progress.
	PermissionRequest struct {
		Call  llm.ToolCall
		Reply chan<- Decision
	}
	// ToolResult is the result the model will see for Call.
	ToolResult struct {
		Call   llm.ToolCall
		Result tool.Result
	}
	// Retry means the current model call failed and will be repeated after Wait.
	// If Discarded (mid-stream failure), drop every delta received since the
	// last TurnStart or Retry. Otherwise the attempt produced no output.
	Retry struct {
		Attempt   int
		Wait      time.Duration
		Err       error
		Discarded bool
	}
	// ModelFallback means the current model failed for Reason and the Agent
	// switched to To for the rest of the session. If Discarded, drop every
	// delta received since the last TurnStart, Retry or ModelFallback.
	ModelFallback struct {
		From, To  string
		Reason    error
		Discarded bool
	}
	// UsageUpdate is the usage of one finished model call.
	UsageUpdate struct{ Usage llm.Usage }
	// TurnEnd closes a Run; it is always the last event. Usage is the sum over the Run.
	TurnEnd struct {
		Usage  llm.Usage
		Reason string
	}
	// Error is a real failure. It is always followed by TurnEnd{Reason: "error"}.
	Error struct{ Err error }
)

func (TurnStart) isEvent()         {}
func (TextDelta) isEvent()         {}
func (ReasoningDelta) isEvent()    {}
func (ToolCallStart) isEvent()     {}
func (PermissionRequest) isEvent() {}
func (ToolResult) isEvent()        {}
func (Retry) isEvent()             {}
func (ModelFallback) isEvent()     {}
func (UsageUpdate) isEvent()       {}
func (TurnEnd) isEvent()           {}
func (Error) isEvent()             {}

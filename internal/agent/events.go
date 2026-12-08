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
	ReasonMaxTurns     = "max_turns"
	ReasonMaxCost      = "max_cost"
	ReasonLoopDetected = "loop_detected"
	// ReasonDeniedStreak is set when the permission engine refused MaxDeniedStreak
	// tool calls in a row, with no allowed call between them.
	ReasonDeniedStreak = "denied_streak"
	ReasonCancelled    = "cancelled"
	ReasonError        = "error"
)

type (
	// TurnStart opens a Run and is always its first event.
	TurnStart struct{}
	// TextDelta is a piece of assistant text.
	TextDelta struct{ Text string }
	// ReasoningDelta is a piece of model reasoning.
	ReasoningDelta struct{ Text string }
	// ToolCallStart is emitted before a tool runs.
	ToolCallStart struct{ Call llm.ToolCall }
	// PermissionRequest asks the consumer to allow or deny Call. Reason is why
	// the call needs an answer (the ask reason of the Before hook), for the
	// consumer to show or forward. Answer exactly once on Reply (buffered,
	// never blocks). If the run is cancelled first the call is denied. Without
	// an answer the Run does not progress.
	PermissionRequest struct {
		Call   llm.ToolCall
		Reason string
		Reply  chan<- Decision
	}
	// ToolResult is the result the model will see for Call. Denied is true when
	// the permission engine, or the consumer answering a PermissionRequest,
	// refused the call: the result then only says why.
	ToolResult struct {
		Call   llm.ToolCall
		Result tool.Result
		Denied bool
	}
	// Retry means the current model call failed and will be repeated after Wait.
	// If Discarded (mid-stream failure), drop every delta received since the
	// last TurnStart, ToolResult, Retry or ModelFallback. Otherwise the attempt produced no output.
	Retry struct {
		Attempt   int
		Wait      time.Duration
		Err       error
		Discarded bool
	}
	// ModelFallback means the current model failed for Reason and the Agent
	// switched to To for the rest of the session. If Discarded, drop every
	// delta received since the last TurnStart, ToolResult, Retry or ModelFallback.
	// FromPrice and ToPrice are the catalog completion prices of From and To, in
	// USD per 1M output tokens.
	ModelFallback struct {
		From, To  string
		FromPrice float64
		ToPrice   float64
		Reason    error
		Discarded bool
	}
	// UsageUpdate is the usage of one finished model call.
	UsageUpdate struct{ Usage llm.Usage }
	// Compacted means the older part of the history was replaced by a summary.
	// Before and After are the token estimates of the history before and after
	// the replacement. It is emitted only when the summary was produced; the
	// model call that follows it is not a turn of its own.
	Compacted struct {
		Before int
		After  int
	}
	// Truncated means the turn hit the output token limit. Dropped counts the
	// tool calls whose arguments did not finish, which were never run; the
	// partial assistant text stays in the history and the loop asks the model to
	// send the work again in smaller pieces. It is emitted only when the loop
	// continues: the truncation that reaches the cap ends the Run with
	// TurnEnd{Reason: llm.FinishLength} instead.
	Truncated struct{ Dropped int }
	// TurnEnd closes a Run; it is always the last event. Usage is the sum over the
	// Run. Metrics is what the Run counted about itself; the zero value is a Run
	// that waited, called and retried nothing.
	TurnEnd struct {
		Usage   llm.Usage
		Reason  string
		Metrics Metrics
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
func (Compacted) isEvent()         {}
func (Truncated) isEvent()         {}
func (TurnEnd) isEvent()           {}
func (Error) isEvent()             {}

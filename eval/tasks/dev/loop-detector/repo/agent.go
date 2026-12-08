// Package agent runs a model that calls tools until it has nothing left to ask.
package agent

import (
	"context"
	"fmt"
)

// Why a Run ended.
const (
	ReasonStop         = "stop"          // the model answered without calling a tool
	ReasonLoopDetected = "loop_detected" // the model kept repeating one failing tool call
)

// Call is one tool call asked by the model.
type Call struct {
	ID    string
	Name  string
	Input string
}

// Message is one entry of the conversation. An assistant message carries the
// calls of a turn; every call is answered by one "tool" message with its ID.
type Message struct {
	Role    string // "user", "assistant" or "tool"
	Content string
	Calls   []Call
	CallID  string // for "tool" messages: the call this one answers
	IsError bool
}

// Model returns the tool calls of its next turn. No calls ends the Run.
type Model interface {
	Turn(ctx context.Context, history []Message) ([]Call, error)
}

// Tool runs one call. A returned error is shown to the model as a failed result.
type Tool func(ctx context.Context, input string) (string, error)

// Agent drives a Model with a set of Tools.
type Agent struct {
	Model Model
	Tools map[string]Tool
}

// Outcome is the result of a Run.
type Outcome struct {
	Reason  string
	Turns   int
	History []Message
}

// Run feeds input to the model and executes its tool calls until it stops.
func (a *Agent) Run(ctx context.Context, input string) (Outcome, error) {
	hist := []Message{{Role: "user", Content: input}}
	for turn := 1; ; turn++ {
		if err := ctx.Err(); err != nil {
			return Outcome{Turns: turn - 1, History: hist}, fmt.Errorf("run: %w", err)
		}
		calls, err := a.Model.Turn(ctx, hist)
		if err != nil {
			return Outcome{Turns: turn - 1, History: hist}, fmt.Errorf("model turn %d: %w", turn, err)
		}
		hist = append(hist, Message{Role: "assistant", Calls: calls})
		if len(calls) == 0 {
			return Outcome{Reason: ReasonStop, Turns: turn, History: hist}, nil
		}
		for _, c := range calls {
			content, isErr := a.call(ctx, c)
			hist = append(hist, Message{Role: "tool", CallID: c.ID, Content: content, IsError: isErr})
		}
	}
}

// call runs one tool call and returns its content and whether it failed.
func (a *Agent) call(ctx context.Context, c Call) (string, bool) {
	t, ok := a.Tools[c.Name]
	if !ok {
		return "unknown tool " + c.Name, true
	}
	out, err := t(ctx, c.Input)
	if err != nil {
		return err.Error(), true
	}
	return out, false
}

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

// maxLoopStreak is how many identical consecutive tool failures end the Run:
// the same tool, with the same input, returning the same error.
const maxLoopStreak = 3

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

// loopTracker counts how many times the same failure has repeated in a row. It
// lives for one Run.
type loopTracker struct {
	sig    string // name, input and error of the last failure; "" after a success
	streak int
}

// observe records one result and reports whether it is the maxLoopStreak
// identical failure in a row. A success clears the streak; a different failure
// starts a new one.
func (l *loopTracker) observe(c Call, content string, isErr bool) bool {
	if !isErr {
		l.sig, l.streak = "", 0
		return false
	}
	sig := c.Name + "\x00" + c.Input + "\x00" + content
	if sig != l.sig {
		l.sig, l.streak = sig, 1
		return false
	}
	l.streak++
	return l.streak >= maxLoopStreak
}

// Run feeds input to the model and executes its tool calls until it stops.
func (a *Agent) Run(ctx context.Context, input string) (Outcome, error) {
	hist := []Message{{Role: "user", Content: input}}
	var loop loopTracker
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
		for i, c := range calls {
			content, isErr := a.call(ctx, c)
			hist = append(hist, Message{Role: "tool", CallID: c.ID, Content: content, IsError: isErr})
			if loop.observe(c, content, isErr) {
				for _, rest := range calls[i+1:] {
					hist = append(hist, Message{Role: "tool", CallID: rest.ID, Content: "skipped: repeated failing tool call", IsError: true})
				}
				return Outcome{Reason: ReasonLoopDetected, Turns: turn, History: hist}, nil
			}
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

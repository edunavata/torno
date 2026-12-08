package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/llm"
)

// badCall is a tool call the model never finished writing: the provider marked
// its arguments as not JSON, the way a response cut off mid-argument arrives.
func badCall(id, name, in string) step {
	return step{chunk: &llm.Chunk{ToolCall: &llm.ToolCall{ID: id, Name: name, Input: json.RawMessage(in), Malformed: true}}}
}

// cut appends the finish reason of a turn cut off at the output token limit.
func cut(steps ...step) []step { return append(steps, fin(llm.FinishLength)) }

// noteCount is how many times the model was told about the truncation.
func noteCount(h []llm.Message) (n int) {
	for _, m := range h {
		if m.Role == llm.RoleUser && m.Content == truncatedNote {
			n++
		}
	}
	return
}

// partialIn reports whether some assistant message carries text.
func partialIn(h []llm.Message, text string) bool {
	for _, m := range h {
		if m.Role == llm.RoleAssistant && strings.Contains(m.Content, text) {
			return true
		}
	}
	return false
}

// TestTruncatedTurn: a turn cut off at the output token limit is recoverable.
// The partial text stays, a call whose arguments did not finish is dropped and
// never run, a complete call is run like any other, the model gets a note and
// the loop continues; 2 consecutive truncations end the run as truncated.
func TestTruncatedTurn(t *testing.T) {
	tests := []struct {
		name        string
		scripts     [][]step
		wantReason  string // TurnEnd reason
		wantStreams int    // model calls the Run made
		wantCut     int    // Truncated events
		wantDropped int    // calls dropped, summed over those events
		wantRan     int    // tool executions
		wantNotes   int    // truncation notes in the history
		wantText    string // partial assistant text kept in the history
	}{
		{
			name: "unfinished call is dropped and the run recovers",
			scripts: [][]step{
				cut(text("writing the file"), badCall("c1", "write", `{"path":"a.go","content":"partial`)),
				{text("done"), fin(llm.FinishStop)},
			},
			wantReason: llm.FinishStop, wantStreams: 2, wantCut: 1, wantDropped: 1,
			wantNotes: 1, wantText: "writing the file",
		},
		{
			name: "two truncations in a row end the run",
			scripts: [][]step{
				cut(text("first"), badCall("c1", "write", `{"path":`)),
				cut(text("second"), badCall("c2", "write", `{"path":`)),
				{text("done"), fin(llm.FinishStop)}, // never reached
			},
			wantReason: llm.FinishLength, wantStreams: 2, wantCut: 1, wantDropped: 1,
			wantNotes: 1, wantText: "second",
		},
		{
			name: "a complete call in a truncated turn runs",
			scripts: [][]step{
				cut(call("c1", "echo", `{}`), text("more")),
				{text("done"), fin(llm.FinishStop)},
			},
			wantReason: llm.FinishStop, wantStreams: 2, wantCut: 1, wantDropped: 0,
			wantRan: 1, wantNotes: 1, wantText: "more",
		},
		{
			name: "a turn that is not truncated resets the count",
			scripts: [][]step{
				cut(text("first"), badCall("c1", "write", `{"path":`)),
				{call("c2", "echo", `{}`), fin(llm.FinishToolCalls)},
				cut(text("third"), badCall("c3", "write", `{"path":`)),
				{text("done"), fin(llm.FinishStop)},
			},
			wantReason: llm.FinishStop, wantStreams: 4, wantCut: 2, wantDropped: 2,
			wantRan: 1, wantNotes: 2, wantText: "third",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			echo := okTool("echo")
			p := &fakeProvider{scripts: tt.scripts}
			a := newAgent(t, p, Config{}, echo)
			evs := drain(t, a, context.Background(), "go")

			if got := endOf(t, evs).Reason; got != tt.wantReason {
				t.Errorf("reason = %q, want %q", got, tt.wantReason)
			}
			if p.n != tt.wantStreams {
				t.Errorf("model calls = %d, want %d", p.n, tt.wantStreams)
			}
			if got := count[Truncated](evs); got != tt.wantCut {
				t.Errorf("Truncated events = %d, want %d", got, tt.wantCut)
			}
			dropped := 0
			for _, e := range evs {
				if e, ok := e.(Truncated); ok {
					dropped += e.Dropped
				}
			}
			if dropped != tt.wantDropped {
				t.Errorf("dropped calls = %d, want %d", dropped, tt.wantDropped)
			}
			if echo.ran != tt.wantRan {
				t.Errorf("tool ran %d times, want %d", echo.ran, tt.wantRan)
			}
			if got := noteCount(a.history); got != tt.wantNotes {
				t.Errorf("truncation notes = %d, want %d; history: %+v", got, tt.wantNotes, a.history)
			}
			if !partialIn(a.history, tt.wantText) {
				t.Errorf("partial assistant text %q is not in the history: %+v", tt.wantText, a.history)
			}
			// A dropped call never reaches the executor: its result would be a
			// malformed-call error, and the model is told about the cut instead.
			for _, e := range evs {
				if r, ok := e.(ToolResult); ok && r.Call.Malformed {
					t.Errorf("dropped call %s reached the executor", r.Call.ID)
				}
			}
			validHistory(t, a.history)
		})
	}
}

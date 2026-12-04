package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/edunavata/torno/internal/agent"
	"github.com/edunavata/torno/internal/llm"
)

func events(es ...agent.Event) RunFunc {
	return func(context.Context, string) (<-chan agent.Event, error) {
		ch := make(chan agent.Event, len(es))
		for _, e := range es {
			ch <- e
		}
		close(ch)
		return ch, nil
	}
}

func TestRun(t *testing.T) {
	usage := llm.Usage{InputTokens: 3, CostUSD: 0.5}
	tests := []struct {
		name     string
		format   string
		run      RunFunc
		wantExit int
		wantOut  string // text mode: exact stdout
		wantSub  string // json mode
		wantRes  string
		wantErr  bool
	}{
		{
			name: "text success drops tool preamble", format: FormatText, wantExit: ExitOK, wantOut: "final\n",
			run: events(agent.TurnStart{}, agent.TextDelta{Text: "let me look"}, agent.ToolCallStart{},
				agent.UsageUpdate{}, agent.TextDelta{Text: "final"}, agent.UsageUpdate{},
				agent.TurnEnd{Usage: usage, Reason: "stop"}),
		},
		{
			name: "text error prints nothing", format: FormatText, wantExit: ExitError, wantOut: "",
			run: events(agent.TextDelta{Text: "partial"}, agent.Error{Err: errors.New("boom")},
				agent.TurnEnd{Reason: agent.ReasonError}),
		},
		{
			name: "text cancelled", format: FormatText, wantExit: ExitCancelled,
			run: events(agent.TurnEnd{Reason: agent.ReasonCancelled}),
		},
		{
			name: "json success", format: FormatJSON, wantExit: ExitOK, wantSub: "success", wantRes: "ok",
			run: events(agent.TextDelta{Text: "ok"}, agent.UsageUpdate{}, agent.TurnEnd{Usage: usage, Reason: "stop"}),
		},
		{
			name: "json truncated is an error", format: FormatJSON, wantExit: ExitError, wantSub: "error_during_execution", wantRes: "cut",
			run: events(agent.TextDelta{Text: "cut"}, agent.TurnEnd{Reason: "length"}),
		},
		{
			name: "text truncated prints nothing", format: FormatText, wantExit: ExitError, wantOut: "",
			run: events(agent.TextDelta{Text: "cut"}, agent.TurnEnd{Reason: "length"}),
		},
		{
			name: "json max turns", format: FormatJSON, wantExit: ExitError, wantSub: "error_max_turns",
			run: events(agent.TurnEnd{Reason: agent.ReasonMaxTurns}),
		},
		{
			name: "json error", format: FormatJSON, wantExit: ExitError, wantSub: "error_during_execution",
			run: events(agent.Error{Err: errors.New("x")}, agent.TurnEnd{Reason: agent.ReasonError}),
		},
		{
			name: "json cancelled", format: FormatJSON, wantExit: ExitCancelled, wantSub: "cancelled",
			run: events(agent.TurnEnd{Reason: agent.ReasonCancelled}),
		},
		{
			name: "json discarded retry resets text", format: FormatJSON, wantExit: ExitOK, wantSub: "success", wantRes: "b",
			run: events(agent.TextDelta{Text: "a"}, agent.Retry{Discarded: true}, agent.TextDelta{Text: "b"},
				agent.TurnEnd{Reason: "stop"}),
		},
		{
			name: "channel closes without TurnEnd", format: FormatJSON, wantExit: ExitError, wantSub: "error_during_execution",
			run: events(),
		},
		{
			name: "run fails to start", format: FormatJSON, wantExit: ExitError,
			run: func(context.Context, string) (<-chan agent.Event, error) { return nil, agent.ErrBusy },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			got := Run(context.Background(), &buf, tt.format, tt.run, "p", "m", "sid")
			if got != tt.wantExit {
				t.Fatalf("exit = %d, want %d", got, tt.wantExit)
			}
			if tt.format == FormatText {
				if buf.String() != tt.wantOut {
					t.Fatalf("out = %q, want %q", buf.String(), tt.wantOut)
				}
				return
			}
			if tt.wantSub == "" {
				if buf.Len() != 0 {
					t.Fatalf("out = %q, want empty", buf.String())
				}
				return
			}
			var r result
			if err := json.Unmarshal(buf.Bytes(), &r); err != nil {
				t.Fatalf("invalid json %q: %v", buf.String(), err)
			}
			if r.Type != "result" || r.Subtype != tt.wantSub || r.IsError != (tt.wantExit != 0) ||
				r.Result != tt.wantRes || r.Model != "m" || r.SessionID != "sid" {
				t.Fatalf("result = %+v", r)
			}
		})
	}
}

func TestRunJSONUsageAndTurns(t *testing.T) {
	var buf bytes.Buffer
	Run(context.Background(), &buf, FormatJSON, events(agent.UsageUpdate{}, agent.UsageUpdate{},
		agent.TurnEnd{Usage: llm.Usage{InputTokens: 7, CostUSD: 0.25}, Reason: "stop"}), "p", "m", "s")
	var r result
	if err := json.Unmarshal(buf.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.NumTurns != 2 || r.Usage.InputTokens != 7 || r.CostUSD != 0.25 {
		t.Fatalf("result = %+v", r)
	}
}

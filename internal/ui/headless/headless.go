// Package headless runs one prompt without a UI and prints the outcome.
package headless

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/edunavata/torno/internal/agent"
	"github.com/edunavata/torno/internal/llm"
)

// Output formats.
const (
	FormatText = "text"
	FormatJSON = "json"
)

// Exit codes.
const (
	ExitOK        = 0
	ExitError     = 1
	ExitCancelled = 130 // SIGINT convention
)

// Result subtypes, as in `claude -p --output-format json`.
const (
	subSuccess   = "success"
	subMaxTurns  = "error_max_turns"
	subExecution = "error_during_execution"
	subCancelled = "cancelled"
)

// RunFunc starts one agent run; *agent.Agent.Run fits.
type RunFunc func(ctx context.Context, input string) (<-chan agent.Event, error)

type result struct {
	Type       string    `json:"type"`
	Subtype    string    `json:"subtype"`
	IsError    bool      `json:"is_error"`
	Result     string    `json:"result"`
	NumTurns   int       `json:"num_turns"`
	DurationMS int64     `json:"duration_ms"`
	CostUSD    float64   `json:"total_cost_usd"`
	Usage      llm.Usage `json:"usage"`
	Model      string    `json:"model"`
	SessionID  string    `json:"session_id"`
}

// Run sends prompt through run and writes only the answer (text) or the result
// object (json) to w. Warnings and errors go to slog. It returns the process
// exit code.
func Run(ctx context.Context, w io.Writer, format string, run RunFunc, prompt, model, sessionID string) int {
	start := time.Now()
	ch, err := run(ctx, prompt)
	if err != nil {
		slog.Error("start run", "err", err)
		return ExitError
	}
	var (
		text  strings.Builder
		turns int
		end   agent.TurnEnd
	)
	for e := range ch {
		switch e := e.(type) {
		case agent.TextDelta:
			text.WriteString(e.Text)
		case agent.ToolCallStart:
			text.Reset() // text before a tool call is preamble, not the answer
		case agent.UsageUpdate:
			turns++
		case agent.Retry:
			if e.Discarded {
				text.Reset()
			}
			slog.Warn("retrying model call", "attempt", e.Attempt, "wait", e.Wait, "err", e.Err)
		case agent.Error:
			slog.Error("agent error", "err", e.Err)
		case agent.TurnEnd:
			end = e
		}
	}
	res := result{
		Type: "result", Subtype: subSuccess, Result: text.String(), NumTurns: turns,
		DurationMS: time.Since(start).Milliseconds(), CostUSD: end.Usage.CostUSD,
		Usage: end.Usage, Model: model, SessionID: sessionID,
	}
	exit := ExitOK
	switch end.Reason {
	case agent.ReasonMaxTurns:
		res.Subtype, exit = subMaxTurns, ExitError
		slog.Error("max turns reached", "turns", turns)
	case agent.ReasonCancelled:
		res.Subtype, exit = subCancelled, ExitCancelled
		slog.Warn("cancelled")
	case llm.FinishLength: // truncated is not success
		res.Subtype, exit = subExecution, ExitError
		slog.Error("respuesta truncada por max tokens")
	case agent.ReasonError, "": // "" means the channel closed without TurnEnd
		res.Subtype, exit = subExecution, ExitError
	}
	res.IsError = exit != ExitOK
	if format == FormatJSON {
		err = json.NewEncoder(w).Encode(res)
	} else if !res.IsError {
		_, err = fmt.Fprintln(w, res.Result)
	}
	if err != nil {
		slog.Error("write output", "err", err)
		return ExitError
	}
	return exit
}

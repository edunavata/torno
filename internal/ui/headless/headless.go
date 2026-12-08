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
	FormatText       = "text"
	FormatJSON       = "json"
	FormatStreamJSON = "stream-json"
)

// Exit codes. They follow the run's end reason only: a denied permission is
// counted, never signalled, until the denials themselves become the reason the
// run stops. ExitMaxCost is returned when the run stopped at its dollar budget.
// ExitLoopDetected is returned when the same tool call failed with the same
// output agent.MaxLoopStreak times in a row (ReasonLoopDetected);
// ExitDeniedStreak when the permission engine denied agent.MaxDeniedStreak tool
// calls in a row (ReasonDeniedStreak).
// ExitCancelled follows the SIGINT convention; ExitUsage is EX_USAGE, returned by
// cmd/torno for a bad command line (never by Run, which starts after one).
const (
	ExitOK           = 0
	ExitError        = 1
	ExitMaxTurns     = 2
	ExitMaxCost      = 3
	ExitLoopDetected = 4
	ExitDeniedStreak = 5
	ExitUsage        = 64
	ExitCancelled    = 130
)

// Result subtypes, as in `claude -p --output-format json`.
const (
	subSuccess      = "success"
	subMaxTurns     = "error_max_turns"
	subMaxCost      = "error_max_cost"
	subLoopDetected = "error_loop_detected"
	subDeniedStreak = "error_denied_streak"
	subExecution    = "error_during_execution"
	subCancelled    = "cancelled"
)

// denialHint is appended to the reason of every denial in -p mode. Without it
// the model reads the bare refusal and retries the same intent with another
// command, so the hint names the tools that work without approval. It names
// only the tools of the profile the call was denied in: plan is read-only, and
// in ask the edit and write tools are denied too, so neither hint offers them
// (D-032). A reason that says the path is protected takes no tool hint at all:
// the path is refused whatever the model calls.
func denialHint(profile, reason string) string {
	const first = " Nobody can approve this call (-p mode): do not retry it or an equivalent bash command; "
	switch {
	case profile == profilePlan:
		return first + "the plan profile is read-only: use the read, glob and grep tools to look at files and bash to run read-only commands."
	case strings.HasPrefix(reason, protectedPrefix):
		return first + "use the read, glob and grep tools to look at files; this path cannot be changed in this run, say so in your final answer."
	case profile == profileEdit:
		return first + "use the read, glob and grep tools to look at files and the edit and write tools to change files inside the working directory."
	default: // ask and any unknown value: a -p run cannot approve an edit or a write either
		return first + "use the read, glob and grep tools to look at files, and put the change you wanted in your final answer."
	}
}

// profilePlan is the read-only profile of Init.PermissionMode (D-030) and
// profileEdit the one that allows edits without approval; any other value
// behaves like ask, where an edit or a write is denied in -p mode.
const (
	profilePlan = "plan"
	profileEdit = "edit"
)

// protectedPrefix opens the reasons of internal/permission for a change to a
// protected path (permission.go, adddir.go): those rules do not depend on the
// tool, so such a call is not answered with a hint to use another one.
const protectedPrefix = "protected path"

// RunFunc starts one agent run; *agent.Agent.Run fits.
type RunFunc func(ctx context.Context, input string) (<-chan agent.Event, error)

// Init is what the system event opening a stream-json run says about it: the
// session the run writes, the model it starts with, the permission mode and
// directory it runs in, and the build that runs it.
type Init struct {
	SessionID      string
	SessionPath    string
	Model          string
	PermissionMode string
	Cwd            string
	TornoVersion   string
}

type result struct {
	Type           string `json:"type"`
	Subtype        string `json:"subtype"`
	IsError        bool   `json:"is_error"`
	Result         string `json:"result"`
	Error          string `json:"error,omitempty"` // only when IsError
	NumTurns       int    `json:"num_turns"`
	NumDenials     int    `json:"num_denials"`
	NumCompactions int    `json:"num_compactions"`
	DurationMS     int64  `json:"duration_ms"`
	// Run metrics only the agent knows: what the Run waited for and what it did.
	ModelMS       int64                     `json:"model_ms"`
	ToolMS        int64                     `json:"tool_ms"`
	NumToolCalls  int                       `json:"num_tool_calls"`
	NumToolErrors int                       `json:"num_tool_errors"`
	ToolCalls     map[string]agent.ToolStat `json:"tool_calls"`
	NumRetries    int                       `json:"num_retries"`
	ModelFallback string                    `json:"model_fallback"`
	BudgetNote    bool                      `json:"budget_note"`
	CostUSD       float64                   `json:"total_cost_usd"`
	Usage         llm.Usage                 `json:"usage"`
	Model         string                    `json:"model"` // the model that answered, after any fallback
	SessionID     string                    `json:"session_id"`
	SessionPath   string                    `json:"session_path"`
}

// Run sends prompt through run and writes only the answer (text), the result
// object (json) or, in stream-json, one envelope line per event plus the result
// object, opened by the system event built from init. Warnings and errors go to
// slog. In text mode a final usage line goes to summary, unless it is nil.
// verbose, when not nil, gets one line per event and never touches w, so the
// machine-readable formats stay clean. It returns the process exit code.
func Run(ctx context.Context, w, summary io.Writer, format string, verbose *Verbose, run RunFunc, prompt string, init Init) int {
	start := time.Now()
	var streamErr error
	if format == FormatStreamJSON {
		if err := writeSystem(w, init); err != nil {
			streamErr = fmt.Errorf("write system event: %w", err)
			slog.Error(streamErr.Error())
		}
	}
	ch, err := run(ctx, prompt)
	if err != nil {
		return Fail(w, format, fmt.Errorf("start run: %w", err), init.Model, init.SessionID, init.SessionPath)
	}
	model := init.Model
	var (
		text        strings.Builder
		turns       int
		denials     int
		compactions int
		failTool    string // tool of the last failing result; names the loop when one is detected
		deniedTool  string // tool of the last denied result; names the call the denied streak stopped on
		runErr      error
		end         agent.TurnEnd
	)
	for e := range ch {
		verbose.event(e)
		if format == FormatStreamJSON && streamErr == nil {
			if err := writeEvent(w, e); err != nil {
				streamErr = fmt.Errorf("write event: %w", err)
				slog.Error(streamErr.Error())
			}
		}
		switch e := e.(type) {
		case agent.TextDelta:
			text.WriteString(e.Text)
		case agent.ToolCallStart:
			text.Reset() // text before a tool call is preamble, not the answer
		case agent.ToolResult:
			// The loop detector fires right after a failure, so the last failing
			// result names the tool it stopped on. The denied streak fires right
			// after a denial, and its own result is the last denied one: the
			// skipped calls that follow are not marked as denied. Every denied
			// result is a denial, from a deny rule or from the ask of -p mode.
			if e.Result.IsError {
				failTool = e.Call.Name
			}
			if e.Denied {
				denials++
				deniedTool = e.Call.Name
			}
		case agent.UsageUpdate:
			turns++
		case agent.Compacted:
			compactions++
			slog.Info("compacted history", "before_tokens", e.Before, "after_tokens", e.After)
		case agent.PermissionRequest:
			// Nobody can approve in -p mode: refuse, and tell the model why. The
			// denial itself is counted when its ToolResult arrives.
			reason := e.Reason
			if reason == "" {
				reason = "requires approval, which is not available in -p mode"
			}
			slog.Info("permission denied in -p mode", "tool", e.Call.Name, "reason", reason)
			e.Reply <- agent.Decision{Deny: true, Reason: reason + denialHint(init.PermissionMode, reason)}
		case agent.Retry:
			if e.Discarded {
				text.Reset()
			}
			slog.Warn("retrying model call", "attempt", e.Attempt, "wait", e.Wait, "err", e.Err)
		case agent.ModelFallback:
			if e.Discarded {
				text.Reset()
			}
			model = e.To
			slog.Warn("model fallback", "from", e.From, "to", e.To,
				"from_price_per_1m", e.FromPrice, "to_price_per_1m", e.ToPrice, "reason", e.Reason)
		case agent.Error:
			runErr = e.Err
		case agent.TurnEnd:
			end = e
		}
	}
	verbose.flush() // a channel that closed without TurnEnd may leave a text block
	res := result{
		Type: "result", Subtype: subSuccess, Result: text.String(), NumTurns: turns,
		NumDenials: denials, NumCompactions: compactions,
		DurationMS: time.Since(start).Milliseconds(), CostUSD: end.Usage.CostUSD,
		ModelMS: end.Metrics.ModelMS, ToolMS: end.Metrics.ToolMS,
		NumToolCalls: end.Metrics.ToolCalls, NumToolErrors: end.Metrics.ToolErrors,
		ToolCalls: end.Metrics.ByTool, NumRetries: end.Metrics.Retries,
		ModelFallback: end.Metrics.Fallback, BudgetNote: end.Metrics.BudgetNote,
		Usage: end.Usage, Model: model, SessionID: init.SessionID, SessionPath: init.SessionPath,
	}
	exit := ExitOK
	switch end.Reason {
	case llm.FinishStop:
		// The only success: the model finished its answer.
	case agent.ReasonMaxTurns:
		res.Subtype, exit = subMaxTurns, ExitMaxTurns
		res.Error = fmt.Sprintf("max turns reached (%d)", turns)
	case agent.ReasonMaxCost:
		res.Subtype, exit = subMaxCost, ExitMaxCost
		res.Error = fmt.Sprintf("cost budget reached ($%.4f spent)", end.Usage.CostUSD)
	case agent.ReasonLoopDetected:
		res.Subtype, exit = subLoopDetected, ExitLoopDetected
		res.Error = loopError(failTool)
	case agent.ReasonDeniedStreak:
		res.Subtype, exit = subDeniedStreak, ExitDeniedStreak
		res.Error = deniedStreakError(deniedTool)
	case agent.ReasonCancelled:
		res.Subtype, exit = subCancelled, ExitCancelled
		res.Error = "cancelled"
	case llm.FinishLength: // truncated is not success
		res.Subtype, exit = subExecution, ExitError
		res.Error = "response truncated by max tokens"
	case agent.ReasonError, "": // "" means the channel closed without TurnEnd
		res.Subtype, exit = subExecution, ExitError
		res.Error = "agent stopped without a result"
		if runErr != nil {
			res.Error = runErr.Error()
		}
	default: // any other finish reason of the provider, e.g. error or content_filter
		res.Subtype, exit = subExecution, ExitError
		res.Error = fmt.Sprintf("unknown finish reason %q", end.Reason)
	}
	res.IsError = exit != ExitOK
	if res.IsError {
		if exit == ExitCancelled {
			slog.Warn(res.Error)
		} else {
			slog.Error(res.Error)
		}
	}
	code := write(w, format, res, exit)
	if streamErr != nil {
		return ExitError
	}
	if format == FormatText && summary != nil {
		u := res.Usage
		fmt.Fprintf(summary, "model=%s tokens in=%d out=%d cached=%d cost=$%.4f\n", res.Model, u.InputTokens, u.OutputTokens, u.CachedTokens, u.CostUSD)
	}
	return code
}

// loopError is the message of a run the loop detector stopped. tool names the
// repeated tool; it is empty when the consumer saw no failing tool result.
func loopError(tool string) string {
	if tool == "" {
		return fmt.Sprintf("loop detected: the same tool call failed %d times in a row with the same output", agent.MaxLoopStreak)
	}
	return fmt.Sprintf("loop detected: tool %q failed %d times in a row with the same output", tool, agent.MaxLoopStreak)
}

// deniedStreakError is the message of a run the denied-streak detector stopped.
// tool names the last call the permission engine refused; it is empty when the
// consumer saw no denied tool result.
func deniedStreakError(tool string) string {
	if tool == "" {
		return fmt.Sprintf("denied streak: %d tool calls in a row were denied", agent.MaxDeniedStreak)
	}
	return fmt.Sprintf("denied streak: %d tool calls in a row were denied, the last one %q", agent.MaxDeniedStreak, tool)
}

// Fail reports a failure that happened before or outside a run, in the same
// output schema as Run, and returns the exit code.
func Fail(w io.Writer, format string, err error, model, sessionID, sessionPath string) int {
	slog.Error(err.Error())
	return write(w, format, result{
		Type: "result", Subtype: subExecution, IsError: true, Error: err.Error(),
		Model: model, SessionID: sessionID, SessionPath: sessionPath,
	}, ExitError)
}

func write(w io.Writer, format string, res result, exit int) int {
	// tool_calls is always an object, also for a run that called no tool and for
	// a failure before a run: a reader can index it without a nil check.
	if res.ToolCalls == nil {
		res.ToolCalls = map[string]agent.ToolStat{}
	}
	var err error
	if format == FormatJSON || format == FormatStreamJSON {
		err = json.NewEncoder(w).Encode(res)
	} else if res.Result != "" { // on error, any partial text still goes to stdout; the error went to stderr via slog
		_, err = fmt.Fprintln(w, res.Result)
	}
	if err != nil {
		slog.Error("write output", "err", err)
		return ExitError
	}
	return exit
}

package headless

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/edunavata/torno/internal/agent"
	"github.com/edunavata/torno/internal/llm"
)

// maxVerbose is the longest free-form text a verbose line carries: a command,
// a compact JSON input, an error, or a block of assistant text.
const maxVerbose = 200

// ANSI SGR sequences of the verbose lines. They are used only on a TTY, so a
// pipe or a file gets plain text.
const (
	colorCyan    = "\x1b[36m"
	colorGreen   = "\x1b[32m"
	colorRed     = "\x1b[31m"
	colorYellow  = "\x1b[33m"
	colorMagenta = "\x1b[35m"
	colorDim     = "\x1b[2m"
	colorReset   = "\x1b[0m"
)

// Verbose writes one compact line per agent event to w, for a human watching a
// -p run. Consecutive text and reasoning deltas are collected and printed as one
// line when the next event of another kind arrives. A nil Verbose writes nothing.
type Verbose struct {
	w     io.Writer
	color bool // wrap the lines in ANSI colors; only for a TTY
	turns int  // model calls finished so far, counted by UsageUpdate
	kind  string
	buf   strings.Builder
	names map[string]string // tool call id to name, filled by ToolCallStart
}

// NewVerbose returns a verbose event log writing to w. color must be set only
// for a terminal: it adds ANSI escapes a pipe or a file would keep.
func NewVerbose(w io.Writer, color bool) *Verbose {
	return &Verbose{w: w, color: color}
}

// Start writes the run's first line, naming the model and the session file so
// the reader knows where the run went. It is a no-op on a nil Verbose.
func (v *Verbose) Start(model, sessionPath string) {
	if v == nil {
		return
	}
	v.line("", "model=%s session=%s", model, sessionPath)
}

// event prints ev. Events internal to the loop have no line of their own; a
// UsageUpdate prints the usage of that one model call.
func (v *Verbose) event(ev agent.Event) {
	if v == nil {
		return
	}
	switch e := ev.(type) {
	case agent.TextDelta:
		v.delta("assistant", e.Text)
	case agent.ReasoningDelta:
		v.delta("reasoning", e.Text)
	case agent.UsageUpdate:
		v.flush()
		v.turns++
		u := e.Usage
		v.line("", "turn %d in=%d out=%d cached=%d (%d%%) cost=$%.4f",
			v.turns, u.InputTokens, u.OutputTokens, u.CachedTokens, cachedPercent(u), u.CostUSD)
	case agent.ToolCallStart:
		v.flush()
		if e.Call.ID != "" && e.Call.Name != "" {
			if v.names == nil {
				v.names = make(map[string]string)
			}
			v.names[e.Call.ID] = e.Call.Name
		}
		v.line(colorCyan, "▸ tool %s %s", e.Call.Name, callText(e.Call))
	case agent.ToolResult:
		v.flush()
		if e.Denied {
			// The denial already has its own line at PermissionRequest; a second
			// error line for the same call would only add noise.
			return
		}
		name := v.toolName(e.Call)
		if e.Result.IsError {
			if name == "" {
				v.line(colorRed, "✗ tool %s", clip(e.Result.Content))
				return
			}
			v.line(colorRed, "✗ tool %s: %s", name, clip(e.Result.Content))
			return
		}
		if name == "" {
			v.line(colorGreen, "✓ tool")
			return
		}
		v.line(colorGreen, "✓ tool %s", name)
	case agent.PermissionRequest:
		// Nobody can approve in -p mode, so the request is always answered with a
		// denial; this line is that denial as it happens.
		v.flush()
		reason := e.Reason
		if reason == "" {
			reason = "requires approval (-p mode)"
		}
		v.line(colorRed, "✗ denied %s %s: %s", e.Call.Name, callText(e.Call), clip(reason))
	case agent.Retry:
		if e.Discarded {
			v.discard()
		} else {
			v.flush()
		}
		v.line(colorYellow, "retry %d in %s: %s", e.Attempt, e.Wait, clip(errText(e.Err)))
	case agent.ModelFallback:
		if e.Discarded {
			v.discard()
		} else {
			v.flush()
		}
		v.line(colorYellow, "fallback %s -> %s ($%.2f -> $%.2f per 1M): %s",
			e.From, e.To, e.FromPrice, e.ToPrice, clip(errText(e.Reason)))
	case agent.Compacted:
		v.flush()
		v.line(colorMagenta, "compacted %d -> %d tokens", e.Before, e.After)
	case agent.Truncated:
		v.flush()
		v.line(colorYellow, "truncated, retrying: %d incomplete tool calls dropped", e.Dropped)
	case agent.TurnEnd:
		v.flush()
		color := colorRed
		if e.Reason == "stop" {
			color = colorGreen
		}
		v.line(color, "end %s, %d turns, $%.4f", e.Reason, v.turns, e.Usage.CostUSD)
	case agent.Error:
		v.flush()
		v.line(colorRed, "error: %s", clip(errText(e.Err)))
	default:
		// TurnStart carries nothing for a human; anything else is internal too,
		// but the text collected so far still belongs to a line of its own.
		v.flush()
	}
}

// cachedPercent is how much of the input the provider served from its cache,
// as a whole percentage. A response without input tokens is 0%.
func cachedPercent(u llm.Usage) int {
	if u.InputTokens <= 0 {
		return 0
	}
	return u.CachedTokens * 100 / u.InputTokens
}

// toolName is the name of the tool a result belongs to: the name carried by the
// result's own call, or the one recorded for its id at the start line.
func (v *Verbose) toolName(c llm.ToolCall) string {
	if c.Name != "" {
		return c.Name
	}
	return v.names[c.ID]
}

// flush prints the collected text or reasoning block, if any. A block that is
// empty or only whitespace is dropped without a line: a model that answers with
// reasoning and tool calls alone must not print an empty "assistant:".
func (v *Verbose) flush() {
	if v == nil {
		return
	}
	if strings.TrimSpace(v.buf.String()) == "" {
		v.discard()
		return
	}
	msg := v.kind + ": " + clip(v.buf.String())
	v.discard()
	v.line("", "%s", msg)
}

// discard drops the collected text or reasoning block.
func (v *Verbose) discard() {
	v.buf.Reset()
	v.kind = ""
}

// delta collects one piece of streamed text of the given kind.
func (v *Verbose) delta(kind, text string) {
	if v.buf.Len() > 0 && v.kind != kind {
		v.flush()
	}
	v.kind = kind
	v.buf.WriteString(text)
}

// line writes one timestamped line, in color when it is set for a TTY.
func (v *Verbose) line(color, format string, args ...any) {
	if v == nil {
		return
	}
	msg := fmt.Sprintf(format, args...)
	ts := time.Now().Format("15:04:05")
	if v.color {
		ts = colorDim + ts + colorReset
		if color != "" {
			msg = color + msg + colorReset
		}
	}
	fmt.Fprintf(v.w, "%s %s\n", ts, msg)
}

// callText renders a tool call's arguments: the command of a bash call, or the
// input as compact JSON. A malformed input is shown as it came.
func callText(c llm.ToolCall) string {
	if !c.Malformed && len(c.Input) > 0 {
		var in struct {
			Command string `json:"command"`
		}
		if err := json.Unmarshal(c.Input, &in); err == nil && in.Command != "" {
			return clip(in.Command)
		}
		var buf bytes.Buffer
		if err := json.Compact(&buf, c.Input); err == nil && buf.Len() > 0 {
			return clip(buf.String())
		}
	}
	return clip(string(c.Input))
}

// clip renders s on one line, at most maxVerbose runes, with an ellipsis when it
// was cut.
func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= maxVerbose {
		return s
	}
	return string([]rune(s)[:maxVerbose-1]) + "…"
}

// errText is the message of err, or "" for a nil error.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

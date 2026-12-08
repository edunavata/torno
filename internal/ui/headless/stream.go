package headless

import (
	"encoding/json"
	"io"

	"github.com/edunavata/torno/internal/agent"
)

// writeSystem writes the system/init line that opens a stream-json run: the
// session it writes, the model it starts with, the permission mode and
// directory it runs in, and the build that runs it.
func writeSystem(w io.Writer, init Init) error {
	return json.NewEncoder(w).Encode(map[string]any{
		"type": "system", "subtype": "init",
		"session_id": init.SessionID, "session_path": init.SessionPath,
		"model": init.Model, "permission_mode": init.PermissionMode,
		"cwd": init.Cwd, "torno_version": init.TornoVersion,
	})
}

// writeEvent encodes one minimal envelope line {"type": ..., ...event fields...}.
// Events that are internal to the loop or carry no information for a harness are
// skipped.
func writeEvent(w io.Writer, ev agent.Event) error {
	var m map[string]any
	switch e := ev.(type) {
	case agent.TextDelta:
		m = map[string]any{"type": "text_delta", "text": e.Text}
	case agent.ReasoningDelta:
		m = map[string]any{"type": "reasoning_delta", "text": e.Text}
	case agent.ToolCallStart:
		m = map[string]any{"type": "tool_call_start", "call": e.Call}
	case agent.ToolResult:
		m = map[string]any{
			"type":   "tool_result",
			"call":   e.Call,
			"result": map[string]any{"content": e.Result.Content, "is_error": e.Result.IsError},
			"denied": e.Denied,
		}
	case agent.UsageUpdate:
		m = map[string]any{"type": "usage_update", "usage": e.Usage}
	case agent.Compacted:
		m = map[string]any{"type": "compacted", "before": e.Before, "after": e.After}
	case agent.Truncated:
		m = map[string]any{"type": "truncated", "dropped": e.Dropped}
	case agent.Retry:
		m = map[string]any{
			"type": "retry", "attempt": e.Attempt, "wait_ms": e.Wait.Milliseconds(),
			"discarded": e.Discarded,
		}
		if e.Err != nil {
			m["error"] = e.Err.Error()
		}
	case agent.ModelFallback:
		m = map[string]any{
			"type": "model_fallback", "from": e.From, "to": e.To,
			"from_price": e.FromPrice, "to_price": e.ToPrice, "discarded": e.Discarded,
		}
		if e.Reason != nil {
			m["error"] = e.Reason.Error()
		}
	case agent.PermissionRequest:
		// The reply channel is not part of the envelope: nobody can answer a
		// harness's stream, so the request is denied by Run.
		m = map[string]any{"type": "permission_request", "call": e.Call, "reason": e.Reason}
	case agent.Error:
		m = map[string]any{"type": "error"}
		if e.Err != nil {
			m["error"] = e.Err.Error()
		}
	default:
		return nil
	}
	return json.NewEncoder(w).Encode(m)
}

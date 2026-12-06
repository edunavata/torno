package agent

import (
	"context"
	"fmt"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

// Decision is the answer of a Before hook or of a PermissionRequest reply.
// The zero value allows the call. Ask (hook only) defers to the consumer through
// a PermissionRequest event; it is ignored if Deny is set.
type Decision struct {
	Deny   bool
	Ask    bool
	Reason string // shown to the model when denied
}

// executor is the single place where tool calls run. Permissions and other
// hooks plug in here; a nil hook allows everything.
type executor struct {
	tools  *tool.Registry
	before func(ctx context.Context, call llm.ToolCall) (Decision, error)
	after  func(ctx context.Context, call llm.ToolCall, res tool.Result)
}

func errResult(format string, args ...any) tool.Result {
	return tool.Result{Content: fmt.Sprintf(format, args...), IsError: true}
}

// run never fails: every problem becomes an error Result for the model. The
// bool is true when the arguments are malformed: not JSON, or not matching the
// tool's schema. Such a call is never run, so no permission is asked for it.
func (e *executor) run(ctx context.Context, call llm.ToolCall, emit func(Event)) (tool.Result, bool) {
	if call.Malformed {
		return errResult("tool %q not run: arguments are not valid JSON (got %s). Send a valid JSON object.", call.Name, call.Input), true
	}
	t, ok := e.tools.Get(call.Name)
	if !ok {
		return errResult("unknown tool %q", call.Name), false
	}
	if err := checkInput(t.Spec().Schema, call.Input); err != nil {
		return errResult("tool %q not run: %v", call.Name, err), true
	}
	return e.exec(ctx, t, call, emit), false
}

func (e *executor) exec(ctx context.Context, t tool.Tool, call llm.ToolCall, emit func(Event)) tool.Result {
	if e.before != nil {
		d, err := e.before(ctx, call)
		if err != nil {
			return errResult("tool %q not run: %v", call.Name, err)
		}
		if d.Ask && !d.Deny {
			d = e.ask(ctx, call, d.Reason, emit)
		}
		if d.Deny {
			return errResult("tool %q denied: %s", call.Name, d.Reason)
		}
	}
	res, err := t.Run(ctx, call.Input)
	if err != nil {
		res = errResult("tool %q failed: %v", call.Name, err)
	}
	if e.after != nil {
		e.after(ctx, call, res)
	}
	return res
}

// ask emits a PermissionRequest, carrying reason so the consumer can show it or
// report it back to the model, and waits for the reply. If ctx ends first the
// call is denied; the loop then reports it as cancelled by user.
func (e *executor) ask(ctx context.Context, call llm.ToolCall, reason string, emit func(Event)) Decision {
	reply := make(chan Decision, 1)
	emit(PermissionRequest{Call: call, Reason: reason, Reply: reply})
	select {
	case d := <-reply:
		if d.Ask { // a reply must be a final answer
			return Decision{Deny: true, Reason: "invalid permission reply"}
		}
		return d
	case <-ctx.Done():
		return Decision{Deny: true, Reason: "cancelled by user"}
	}
}

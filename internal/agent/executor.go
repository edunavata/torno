package agent

import (
	"context"
	"fmt"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

// Decision is the answer of a Before hook or of a PermissionRequest reply.
// The zero value allows the call: it is the explicit "allowed" answer of a hook
// or of a consumer reply; a missing hook is refused by New, never read as a
// zero Decision. Ask (hook only) defers to the consumer through
// a PermissionRequest event; it is ignored if Deny is set.
type Decision struct {
	Deny   bool
	Ask    bool
	Reason string // shown to the model when denied
}

// executor is the single place where tool calls run. Permissions and other
// hooks plug in here; a nil before hook (only with Config.AllowAllTools) allows
// everything.
type executor struct {
	tools  *tool.Registry
	before func(ctx context.Context, call llm.ToolCall) (Decision, error)
	after  func(ctx context.Context, call llm.ToolCall, res tool.Result)
}

func errResult(format string, args ...any) tool.Result {
	return tool.Result{Content: fmt.Sprintf(format, args...), IsError: true}
}

// outcome is what one tool call produced: the result the model will see, and
// why the call did not run when it did not.
type outcome struct {
	res       tool.Result
	malformed bool // arguments were not JSON or did not match the schema; never run
	denied    bool // the permission hook, or the consumer, refused the call
}

// run never fails: every problem becomes an error Result for the model.
// malformed is true when the arguments are not JSON, or do not match the tool's
// schema. Such a call is never run, so no permission is asked for it. denied is
// true when the permission engine refused the call.
func (e *executor) run(ctx context.Context, call llm.ToolCall, emit func(Event)) outcome {
	if call.Malformed {
		return outcome{res: errResult("tool %q not run: arguments are not valid JSON (got %s). Send a valid JSON object.", call.Name, call.Input), malformed: true}
	}
	t, ok := e.tools.Get(call.Name)
	if !ok {
		return outcome{res: errResult("unknown tool %q", call.Name)}
	}
	if err := checkInput(t.Spec().Schema, call.Input); err != nil {
		return outcome{res: errResult("tool %q not run: %v", call.Name, err), malformed: true}
	}
	return e.exec(ctx, t, call, emit)
}

func (e *executor) exec(ctx context.Context, t tool.Tool, call llm.ToolCall, emit func(Event)) outcome {
	if e.before != nil {
		d, err := e.before(ctx, call)
		if err != nil {
			return outcome{res: errResult("tool %q not run: %v", call.Name, err)}
		}
		if d.Ask && !d.Deny {
			d = e.ask(ctx, call, d.Reason, emit)
		}
		if d.Deny {
			return outcome{res: errResult("tool %q denied: %s", call.Name, d.Reason), denied: true}
		}
	}
	res, err := t.Run(ctx, call.Input)
	if err != nil {
		res = errResult("tool %q failed: %v", call.Name, err)
	}
	if e.after != nil {
		e.after(ctx, call, res)
	}
	return outcome{res: res}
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

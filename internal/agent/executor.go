package agent

import (
	"context"
	"fmt"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

// Decision is the answer of a Before hook. The zero value allows the call.
type Decision struct {
	Deny   bool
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

// run never fails: every problem becomes an error Result for the model.
func (e *executor) run(ctx context.Context, call llm.ToolCall) tool.Result {
	if call.Malformed {
		return errResult("tool %q not run: arguments are not valid JSON (got %s). Send a valid JSON object.", call.Name, call.Input)
	}
	t, ok := e.tools.Get(call.Name)
	if !ok {
		return errResult("unknown tool %q", call.Name)
	}
	if e.before != nil {
		d, err := e.before(ctx, call)
		if err != nil {
			return errResult("tool %q not run: %v", call.Name, err)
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

package permission

import (
	"context"

	"github.com/edunavata/torno/internal/agent"
	"github.com/edunavata/torno/internal/llm"
)

// Before adapts c to the agent's Before hook, the single place permissions plug
// in: Ask becomes a PermissionRequest event answered by the consumer.
func Before(c *Checker) func(context.Context, llm.ToolCall) (agent.Decision, error) {
	return func(_ context.Context, call llm.ToolCall) (agent.Decision, error) {
		d := c.Check(call)
		switch d.Kind {
		case Deny:
			return agent.Decision{Deny: true, Reason: d.Message()}, nil
		case Ask:
			return agent.Decision{Ask: true, Reason: d.Message()}, nil
		}
		return agent.Decision{}, nil
	}
}

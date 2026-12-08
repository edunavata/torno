# Stop a model stuck on one failing tool call

`agent.go` runs a model in a loop: the model asks for tool calls, the agent
runs them and feeds the results back, until a turn has no calls. A weak model
sometimes gets stuck: it calls the same tool with the same arguments, gets the
same error, and does it again until the turn limit or the budget runs out.

Make `Run` notice and stop. When the same call fails three times in a row, end
the Run with `ReasonLoopDetected` (already declared): return it as the
`Outcome.Reason`, with a nil error. "The same call" means the same tool name,
the same input and the same error text. Then:

- No model turn happens after the third failure.
- A success resets the count. So does a different failure: other arguments or
  other error text start a new count at one.
- A failure of an unknown tool counts like any other failure.
- If the turn that hits the limit has more calls after the third failure, do
  not run them, but still answer each one with a tool message (marked as an
  error, with content starting with `skipped`), so the history stays valid:
  every call of an assistant message has a "tool" message with its ID.
- `Outcome.Turns` and `Outcome.History` describe what really happened.

Keep the exported API as it is, add no dependencies, and keep
`go build ./...` working.

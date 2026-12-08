paths: internal/agent/** internal/ui/headless/** docs/cli-contract.md docs/architecture.md
T246 fix(agent): a response cut by max tokens is recoverable, not the end of the run.
Today a turn whose finish reason is llm.FinishLength ends the run: internal/ui/headless reports "response truncated by max tokens" and exit 1. In the calibration pilot two runs died this way at turns 4-5 while writing a whole file in one write call (docs/ideas/pilot-failures.md, cause f). Make it recoverable in the agent loop (internal/agent), the same way a tool failure returns to the model:
- When a turn ends with FinishLength, discard any tool call that is incomplete (its arguments did not finish; never execute a partial call), keep the partial assistant text in history as usual, and add a message to the model: "Your last response was cut off at the output token limit, so it was not executed. Write large files in smaller pieces: write the first part, then add the rest with edit; keep each response short." Then continue the loop.
- Cap it: after 2 consecutive truncated turns, end the run as today (truncated is not success), so a model that always overflows cannot burn the budget. A turn that is not truncated resets the count.
- Complete tool calls in a truncated turn: if the provider marks the call complete (valid JSON arguments), treat it like any other call; only invalid or unfinished arguments are dropped.
- The usual turn, cost and budget limits still apply.
- Emit the existing events so -v shows "truncated, retrying" (reuse an existing event type or add a TurnEnd reason; if it changes stream-json output, update docs/cli-contract.md).
Tests (table, no network, fake provider as the existing agent tests do): truncated turn with an unfinished write call then a normal turn (call not executed, note sent, run succeeds); two consecutive truncations then a third (run ends truncated); truncated turn with a complete call (call executed).
Done when tested and `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one line `commit: fix(agent): ... (T246)`.

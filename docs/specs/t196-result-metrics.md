paths: internal/agent/*.go cmd/torno/*.go docs/cli-contract.md
T196 result metrics: add the run metrics only torno knows to the `result` JSON (output-format json, and the final `result` event of stream-json). Additive fields only (docs/cli-contract.md: readers ignore unknown fields); document each in docs/cli-contract.md in the same change (Edu approved, 2026-12-08: usage becomes eval data).
New fields, all always present (0 when none):
- "model_ms": total wall time spent waiting on the model (request start to end of stream, all turns, retries included)
- "tool_ms": total wall time spent running tools
- "num_tool_calls": tool calls executed
- "num_tool_errors": tool results with is_error true
- "tool_calls": object, per tool name: {"calls": n, "errors": n}
- "num_retries": provider retries (the `retry` events)
- "model_fallback": the model fallen back to, or "" when none
- "budget_note": true when the T194 budget note was sent
Find where duration_ms, num_turns, num_denials and num_compactions are counted and follow that path (agent counts, cmd/torno writes). No new events, no session format change.
Done when: tests assert each field for a fake-provider run with two tools (one erroring), a retry and the budget note; the contract example in docs/cli-contract.md includes them with one line of meaning each; `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `feat(cli): ... (T196)` line.

## Fix rounds

Continue T196 in this worktree: the previous run stopped half way and the build is broken (internal/agent/agent.go:359 unknown field Metrics in TurnEnd; :407 too many arguments to a.call). Read the spec below, look at the current diff (git diff, and internal/agent/metrics.go), finish the change and make `make check` pass. No scratch files, no cd.

paths: internal/agent/*.go cmd/torno/*.go docs/cli-contract.md
T196 result metrics: add the run metrics only torno knows to the `result` JSON (output-format json, and the final `result` event of stream-json). Additive fields only (docs/cli-contract.md: readers ignore unknown fields); document each in docs/cli-contract.md in the same change (Edu approved, 2026-12-08: usage becomes eval data).
New fields, all always present (0 when none):
- "model_ms": total wall time spent waiting on the model (request start to end of stream, all turns, retries included)
- "tool_ms": total wall time spent running tools
- "num_tool_calls": tool calls executed
- "num_tool_errors": tool results with is_error true
- "tool_calls": object, per tool name: {"calls": n, "errors": n}
- "num_retries": provider retries (the `retry` events)
- "model_fallback": the model fallen back to, or "" when none
- "budget_note": true when the T194 budget note was sent
Find where duration_ms, num_turns, num_denials and num_compactions are counted and follow that path (agent counts, cmd/torno writes). No new events, no session format change.
Done when: tests assert each field for a fake-provider run with two tools (one erroring), a retry and the budget note; the contract example in docs/cli-contract.md includes them with one line of meaning each; `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `feat(cli): ... (T196)` line.

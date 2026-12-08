paths: internal/eval/** cmd/torno-eval/** docs/cli-contract.md docs/workflow.md
T210 torno-eval: labelled rows and repetitions (R1, R2 in docs/ideas/eval-strategy.md; read sections 4 and 5).
1. R1, each JSONL result row gains (additive, documented where the row format is documented):
   - "arm": free text from a new flag `--arm NAME` ("" when not given);
   - "rep": repetition index, 1-based;
   - "seed": the order seed of the batch (item 2);
   - the run metrics torno reports in its result JSON (docs/cli-contract.md, T196): model_ms, tool_ms, num_tool_calls, num_tool_errors, num_retries, model_fallback, budget_note (copy them when present, zero values otherwise);
   - "fail_reason": "" on pass, else one of: "verify_failed", "max_turns", "max_cost", "timeout", "torno_error", "setup_failed" (derive from what the harness already knows; document the mapping).
2. R2, `--reps K` (default 1): run every (scenario, model) K times. The run order of all (scenario, model, rep) triples is shuffled with a seed: `--seed N`, default derived from the time and printed on stderr and stored in each row, so a batch can be reproduced. Concurrency flags keep working.
Keep existing rows readable: only add fields. Update --help.
Done when: tests cover the new fields, fail_reason mapping for each case the harness can produce, K reps, deterministic order for a fixed seed, and different order for different seeds; `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `feat(eval): ... (T210)` line.

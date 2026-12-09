paths: docs/ideas/eval-failures.md
read_paths: /tmp/claude-1000/s/230605531832/scratchpad/evals ~/.local/state/torno/sessions

# Study: why the coder runs failed in the last three evals

Inputs: /tmp/claude-1000/s/230605531832/scratchpad/evals/{base,h1,h2}.jsonl (one JSON object per run: scenario, arm, pass, turns, turns_after_green, fail_reason, session_path, cost_usd). base is the unchanged agent; h1 adds a prompt rule "turn every stated example and edge case into a test"; h2 adds "the task statement is the only oracle, stop when tests pass". Each failed run (pass false) has its session log at session_path (JSONL of model messages and tool calls).

Task: read every failed run's session (skim; the last 30 records and the tool errors are usually enough) and classify the failure into one root cause, such as: ran out of turns, missed a stated edge case, misread the spec, broke an existing test, tool misuse or tool error loop, gave up early, provider or truncation error, scenario defect. Write docs/ideas/eval-failures.md with:
- a table: scenario, arm, root cause, one-line evidence (quote the decisive tool call or message, at most 15 words);
- counts per root cause and per arm;
- scenarios that fail in every arm (candidate scenario defects or hard cases);
- 3 to 5 improvement ideas ranked by how many failures each would fix, each tied to rows of the table, and for each whether a prompt change, a harness/tool change or nothing is warranted. Say plainly if the evidence says to leave the agent as is.
Keep it under 150 lines. No secrets or API keys in the file.

Done when: every failed run of the three files appears in the table, and the counts add up.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `type(scope): ... (Tn)` line.

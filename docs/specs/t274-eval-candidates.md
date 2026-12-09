paths: scripts/run-task.sh, scripts/eval-candidates.sh, scripts/*_test.sh, eval/candidates.md, docs/workflow.md

# Eval candidate capture at task close (T274)

Goal: a cheap habit. When a run-task run shows a failure signal, append one candidate line to eval/candidates.md so real failures can later become eval scenarios. No new tool, no analysis.

Task:
1. Add scripts/eval-candidates.sh: given the task number, slug, and the values run-task already has (exit status of torno, turns used vs --max-turns, make check result, gate result, whether an escalation or a fix round happened, cost), it appends one Markdown table row to eval/candidates.md when any signal fires: ran out of turns; torno exit not 0; make check failed; gate failed (tests touched, outside paths:, smoke broken); escalated or needed a fix round; cost above 3x the median of the last 20 rows of the run-task cost data it already keeps (skip this signal if there is no such data). Row: date, Tn slug, signals (comma list), cost, parent commit, status `new`. It never fails the caller: any error prints a warning and exits 0.
2. Call it from scripts/run-task.sh at the end of every run (pass and fail).
3. Create eval/candidates.md with a header explaining: what the signals are; promotion rule (reproducible from the parent commit, checkable by a test, the failure is the model's or torno's and not a bad spec; a bad spec is fixed in the spec instead); weekly review of 15 minutes, promote at most 2 or 3, calibrate in a batch of about 5; promoted scenarios go to eval/tasks/dev; the private heldout is unchanged. Then the empty table.
4. One paragraph in docs/workflow.md pointing to it. Also add a manual way: `scripts/eval-candidates.sh --manual N slug "reason"` for a later task that had to fix what this one broke.

Done when: a shell test (scripts/ style already used, or a small bash test file) shows a row appended for an out-of-turns run, none for a clean run, and exit 0 when eval/candidates.md is missing or unwritable; `make check` passes.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `type(scope): ... (Tn)` line.

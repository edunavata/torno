paths: scripts/run-task.sh scripts/close-task.sh scripts/*_test.sh docs/workflow.md
T197 scripts: metrics of each torno task run as git trailers on the task commit (Edu, 2026-12-08: usage becomes eval data).
scripts/run-task.sh already knows, per run, the model, turns, cost, time and exit (see the "runN: turns=... time=... cost=..." line and json_field). Make it record, after the last run of a task, a trailer block in the worktree's private git dir (`git -C "$wt" rev-parse --git-dir`/torno-trailers; never a tracked file) with:
  Torno-Model: <model as passed or resolved>
  Torno-Runs: <number of runs>
  Torno-Turns: <sum of turns over runs>
  Torno-Cost: <sum of total_cost_usd, 4 decimals>
  Torno-Duration: <sum of run seconds>s
  Torno-Session: <session_id of the last run, if the JSON has it>
  Torno-Gate: pass|fail
Then wherever run-task.sh creates the task commit, append the block with `git interpret-trailers` (or `git commit --trailer`). Also give close-task.sh a small step: if the branch's worktree has that file and HEAD's message lacks a Torno-Model trailer, it amends nothing but prints one line telling the orchestrator to add them (no history rewrite in close-task). Add a tiny helper `scripts/task-trailers.sh <worktree>` that prints the block, so an orchestrator committing by hand can do `git commit -F msg --trailer ...` or append it to the message file.
docs/workflow.md: a short "Task metrics" section: the trailers, what each means, and `git log --format='%h %(trailers:key=Torno-Cost,valueonly,separator=%x2C)'` as a query example.
Done when: `bash -n` passes on the scripts; a test script (if scripts/ has tests, follow them; otherwise a small self-check in task-trailers.sh behind `--self-test`) shows the block for a fake run JSON; `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `feat(scripts): ... (T197)` line.

Addendum (lead): Torno-Model must hold the resolved model id from the run JSON's "model" field (e.g. deepseek/...), not only the alias; if the alias differs, add `Torno-Alias: <alias>` as well.
--- fix rounds appended by lead
## Fix rounds
Fix round 1 for T197 in this worktree. Change only scripts/task-trailers.sh, scripts/task-trailers_test.sh and docs/workflow.md. No scratch files, no cd.
Torno-Model must be the resolved model id from the last run JSON's "model" field (e.g. "deepseek/deepseek-v4.1-flash"), not the alias passed with --model. When the --model value given to task-trailers.sh differs from that id, add `Torno-Alias: <alias>` right after Torno-Model. If the JSON has no "model" field, fall back to the alias as today and add no Torno-Alias. Update the test (a fake JSON with "model":"deepseek/x" and --model coder gives both lines) and the trailer list in docs/workflow.md.
Keep `bash scripts/task-trailers_test.sh` and `make check` green. Summarize in two bullets and stop. End with: commit: feat(scripts): task metrics as git trailers on the task commit (T197)

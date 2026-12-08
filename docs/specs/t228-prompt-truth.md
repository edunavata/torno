paths: internal/agent/prompt.go internal/agent/*_test.go internal/ui/headless/headless.go internal/ui/headless/*_test.go internal/tool/builtin/filestate.go internal/tool/builtin/bash.go internal/tool/builtin/*_test.go internal/permission/permission.go internal/permission/*_test.go internal/instructions/instructions.go internal/instructions/*_test.go cmd/torno/main.go cmd/torno/*_test.go scripts/run-task.sh docs/ideas/prompt-audit.md
read_paths: /tmp/claude-1000/s/230605531832/scratchpad
T228 fix every FALSE and CONTRADICTION finding of the model-facing text audit (T227, Edu decision 2026-12-08: one commit so before and after can be compared).
First copy /tmp/claude-1000/s/230605531832/scratchpad/prompt-audit.md to docs/ideas/prompt-audit.md unchanged, then read it: findings F1-F5 and C1-C8 each have file:line, evidence and a proposed replacement. Apply them, verifying each against the code. IMPROVEMENT items (I1...) are NOT in scope.
Specifics:
- F1, F2: bash wording true in every case: in edit with the sandbox, bash runs without asking and may write inside the working directory and /tmp, but use edit and write to change code and bash for commands; with the sandbox off or sandbox_network = true, and in plan and ask, -p denies non-read-only bash. prompt.go must say the right one for the profile (it already knows autoBash).
- F3: drop the `go run`/`go generate`/`go tool` ban from the run-task.sh preamble.
- C1: one threshold, 200 lines, in both places.
- C6 and C7 concern AGENTS.md, a protected path: do NOT edit AGENTS.md; the lead fixes it. In the run-task.sh preamble keep the `commit:` line format (scripts parse it).
- C8: the AGENTS.md header in the system prompt must not contain absolute paths: use the path relative to the working directory (or "user" for the user-level file), so the prefix is byte-stable across worktrees.
Also, in the run-task.sh preamble, add (Edu approved): "If the task is ambiguous or you cannot complete it, end with one line `blocked: <what is missing>` instead of the commit line." and make run-task.sh detect that line like the `commit:` line: print "run-task: blocked: <text>" and treat the run as not done (same path as a run without a commit line).
Each changed message has a test asserting the new text (or updated tests). Mark every applied finding in docs/ideas/prompt-audit.md with "fixed (T228)" in its row.
Done when every F and C item except C6 and the AGENTS.md half of C7 is applied and tested, and `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `fix(agent): ... (T228)` line.

## Fix rounds

Fix round 1 for T228 in this worktree. Change only scripts/run-task.sh (and scripts/scripts_test.go if it asserts the preamble text). No scratch files, no cd.
In the preamble string of scripts/run-task.sh:
1. Finding F3 was not applied: delete the sentence "Do not use `go run`, `go generate` or `go tool`: verify with `go test`." and replace it with "Verify with `go test` and `make check`."
2. "You cannot use git that writes, the network or files outside this directory; do not try." is false when the user config allows hosts (network_allow): replace with "You cannot use git that writes or files outside this directory, and the network only reaches the hosts the user config allows; do not try."
Mark F3 as "fixed (T228)" in docs/ideas/prompt-audit.md if it is not already (you may edit that file too).
Keep `make check` green. Summarize in two bullets and stop. End with: commit: fix(agent): model-facing text tells the truth (T228)

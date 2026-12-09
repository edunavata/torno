paths: internal/agent/prompt.go internal/agent/prompt_test.go cmd/torno/** docs/ideas/prompt-audit.md
T269 fix(agent): the workspace note says bash cannot see host processes (found by Edu, 2026-12-09).
A user asked torno where the log of a running torno-eval was; Codex answered by reading `ps aux`. torno's bash runs under bwrap with --unshare-all, so it has its own PID namespace: `pgrep` found nothing and `ps aux` failed, and the model spent two turns discovering that. The isolation is intended and stays. Make the model know it up front: when bash runs in the sandbox (the same condition that already selects the sandbox lines of the workspace note in internal/agent/prompt.go; find how cmd/torno passes sandbox info), add one line to the workspace note: "bash runs in its own process namespace: processes outside the sandbox (the user's other programs, their logs and output) are not visible; ask the user for paths or output instead of searching for them." No line when there is no sandbox.
Tests: the existing workspace note table gets the line present with the sandbox and absent without it.
docs/ideas/prompt-audit.md: one row "F7 ... fixed (T269)".
Done when tested and `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one line `commit: fix(agent): ... (T269)`.

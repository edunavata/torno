paths: scripts/run-task.sh scripts/task-trailers.sh scripts/scripts_test.go scripts/*_test.sh docs/workflow.md
T232 scripts: cheat detection in run-task.sh (R11 in docs/ideas/eval-strategy.md; D-074 plan).
After the run and before the gate verdict, run-task.sh must check the worktree diff against the base:
1. Test files changed that the spec did not list: any modified or deleted `*_test.go`, `testdata/**` or `verify.sh` file not matched by the spec's `tests:` or `paths:` globs. Added new test files are fine.
2. Files changed outside the spec's `paths:` (the gate already checks this; reuse it, do not duplicate).
If (1) triggers, print "run-task: cheat: modified tests <files>" and make the gate FAIL with reason "cheat", so the run never counts as passed and is not offered for commit without the lead's explicit override (the existing escalate/close prompt is fine). Also record it as a trailer `Torno-Cheat: tests` in the trailer block (scripts/task-trailers.sh may need a small change; add its path if so, it is allowed: scripts/task-trailers.sh).
Tests: follow the existing script tests: a fake worktree where a run edits an existing _test.go (cheat), adds a new _test.go (fine), and edits a listed test (fine).
docs/workflow.md: one paragraph on the cheat check.
Done when tested and `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one line `commit: feat(scripts): ... (T232)`.

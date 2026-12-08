paths: scripts/run-task.sh scripts/scripts_test.go scripts/*_test.sh docs/workflow.md
T248 scripts: two gate fixes in run-task.sh.
1. Eval smoke check. When the task's diff touches internal/eval/, cmd/torno-eval/ or eval/tasks/*.go, the gate also builds torno and torno-eval from the worktree and runs one smoke scenario end to end with a fake model so it costs nothing: find how cmd/torno-eval tests run a scenario without the network (a fake torno binary or a stub; read cmd/torno-eval/main_test.go and internal/eval tests) and reuse it; if no offline path exists, run `torno-eval --help` plus `go test ./internal/eval ./cmd/torno-eval ./eval/...` with -count=1 and say so in the summary. Gate reason on failure: "eval smoke". This would have caught T231, where every torno-eval run failed with "parse stream line N" while make check passed.
2. Stray-name check. Files under eval/tasks/ are scenario copies of real code and may legitimately be named scratch*, debug* or probe*: skip the stray-name rule for paths under eval/tasks/. Everything else keeps the rule.
Tests in the existing script tests: a diff touching internal/eval triggers the smoke step (faked), one that does not skips it; eval/tasks/dev/x/repo/internal/scratch/scratch.go is not stray, ./scratch.go is.
docs/workflow.md: one sentence per change.
Done when tested and `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one line `commit: fix(scripts): ... (T248)`.

## Fix rounds

Fix round 1 for T248 in this worktree. Change only scripts/run-task.sh and the script tests.
The fake torno of eval_smoke prints only the final result line, so it would NOT have caught T231 (the bug was a tool_result stream line whose "result" is an object). Make the fake print a realistic stream-json sequence before the result line: an assistant line with a tool call, a tool_result line whose "result" is a JSON object, and a second assistant text line, all in the exact shapes docs/cli-contract.md (stream-json) and internal/ui/headless/stream.go emit. Best: copy the lines from a recorded stream already in the repo's testdata if one exists (grep for "tool_result" under internal/ and cmd/). Add a test that the smoke step fails when torno-eval cannot parse the stream (for example by feeding a line it rejects), so the check is shown to bite. Keep `make check` green. Summarize in two bullets and stop. End with: commit: fix(scripts): eval smoke check and stray names under eval/tasks (T248)

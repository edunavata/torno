paths: scripts/close-task.sh docs/workflow.md
T201 scripts: close-task.sh rebuilds torno-watch next to torno-eval.
scripts/close-task.sh already rebuilds torno-eval from main after a merge (see eval_bin around line 287-320). Do the same for torno-watch (`go build -o <same dir>/torno-watch ./cmd/torno-watch`), with the same conditions, messages and error handling, in the smallest change. Mention it in docs/workflow.md where the torno-eval rebuild is described, if it is.
Done when: `bash -n scripts/close-task.sh` and `make check` pass.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes, write the summary and stop. Finish with one `chore(scripts): ... (T201)` line.

paths: scripts/eval-candidates.sh, scripts/eval-candidates_test.sh, scripts/*_test.go, eval/candidates.md, .gitignore, docs/workflow.md

# Eval candidate rows must not dirty the main checkout (T282)

scripts/eval-candidates.sh (T274) appends rows to eval/candidates.md in the main checkout. That leaves main with a local change, and scripts/close-task.sh then refuses to run ("main has local changes"), so every closing stalls until a person moves the row.

Fix: rows go to a git-ignored file next to it, eval/candidates.local.md (create it with the table header when missing), and eval/candidates.md keeps only the rules and points to the local file and says promoted candidates are recorded there by hand during the weekly review. Add eval/candidates.local.md to .gitignore. Update the test(s) and the docs/workflow.md paragraph.

Done when: a test shows a row lands in eval/candidates.local.md and `git status --porcelain` of the repo stays empty; the existing candidate tests pass; `make check` passes.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `type(scope): ... (Tn)` line.

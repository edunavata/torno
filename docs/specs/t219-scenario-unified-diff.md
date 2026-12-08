paths: eval/tasks/unified-diff/** eval/tasks/scenarios.go
T219 eval: new discriminating scenario `unified-diff` (R4 in docs/ideas/eval-strategy.md; read section 4 and eval/tasks/retry-backoff and eval/tasks/semver-range as references of the target difficulty).

Create eval/tasks/unified-diff/ with the layout of the other scenarios: repo/ (a small Go module, stdlib only, that builds, with a realistic starting point spread over at least two files), prompt.md (precise rules with examples, every requirement stated, ending with "Keep the module building with `go build ./...` and add no dependencies."), verify.sh (hidden tests written into the module then `go test`), solved/ (reference solution). Add "unified-diff" to Names in eval/tasks/scenarios.go in alphabetical order.

The scenario: repo/ has a package diff that reports only whether two texts differ. Task: line-based Myers diff producing unified diff output with N lines of context (default 3), correct hunk headers @@ -a,b +c,d @@ including zero-length ranges, the '\\ No newline at end of file' marker, merged overlapping hunks, and identical inputs giving empty output; plus Apply(original, patch) that applies such a patch and rejects a hunk whose context does not match with an error naming the hunk.

Difficulty target: a strong model needs 20 to 40 tool calls; cheap models should fail some of the stated edge cases. Hidden tests check only stated rules, many edge cases, table-driven.
Done when: `go test ./eval/tasks/...` (solved passes, repo fails) and `make check` pass.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `test(eval): ... (T219)` line.

paths: eval/tasks/glob-match/** eval/tasks/scenarios.go
T213 eval: new discriminating scenario `glob-match` (R4 in docs/ideas/eval-strategy.md: grow the pool of scenarios that separate cheap models; read section 4 and eval/tasks/retry-backoff as the reference of the target difficulty).

Create eval/tasks/glob-match/ with the layout of the other scenarios: repo/ (a small Go module, stdlib only, that builds, with a realistic starting point spread over at least two files), prompt.md (precise rules with examples, every requirement stated, ending with "Keep the module building with `go build ./...` and add no dependencies."), verify.sh (hidden tests written into the module then `go test`), solved/ (reference solution). Add "glob-match" to Names in eval/tasks/scenarios.go in alphabetical order.

The scenario: repo/ has a package glob with Match(pattern, name string) bool that supports only '*'. Task: implement path globbing: '*' within one segment, '?' one non-separator character, '[abc]', '[a-z]', '[!x]' classes, '\\' escapes, and '**' matching zero or more whole segments only when it is a whole segment; separator is '/'; a leading dot in a segment is only matched by a pattern segment that starts with a literal dot; return an error for a malformed pattern (unclosed class) from a new Compile function, with Match using it.

Difficulty target: a strong model needs 20 to 40 tool calls; cheap models should fail some of the stated edge cases. Hidden tests check only stated rules, many edge cases, table-driven.
Done when: `go test ./eval/tasks/...` (solved passes, repo fails) and `make check` pass.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `test(eval): ... (T213)` line.

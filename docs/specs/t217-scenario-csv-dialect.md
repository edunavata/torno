paths: eval/tasks/csv-dialect/** eval/tasks/scenarios.go
T217 eval: new discriminating scenario `csv-dialect` (R4 in docs/ideas/eval-strategy.md; read section 4 and eval/tasks/retry-backoff and eval/tasks/semver-range as references of the target difficulty).

Create eval/tasks/csv-dialect/ with the layout of the other scenarios: repo/ (a small Go module, stdlib only, that builds, with a realistic starting point spread over at least two files), prompt.md (precise rules with examples, every requirement stated, ending with "Keep the module building with `go build ./...` and add no dependencies."), verify.sh (hidden tests written into the module then `go test`), solved/ (reference solution). Add "csv-dialect" to Names in eval/tasks/scenarios.go in alphabetical order.

The scenario: repo/ has a package table that splits lines on commas. Task: an RFC 4180 reader and writer with a Dialect (delimiter, quote char, trim leading space, comment char, lazy quotes off by default): quoted fields with embedded delimiters, doubled quotes and newlines, CRLF and LF, a final line without newline, errors with line and column for a bare quote or unterminated quote, a writer that quotes only when needed and round-trips everything the reader accepts. Do not use encoding/csv (state it in the prompt; verify.sh checks the import list).

Difficulty target: a strong model needs 20 to 40 tool calls; cheap models should fail some of the stated edge cases. Hidden tests check only stated rules, many edge cases, table-driven.
Done when: `go test ./eval/tasks/...` (solved passes, repo fails) and `make check` pass.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `test(eval): ... (T217)` line.

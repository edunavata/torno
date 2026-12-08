paths: eval/tasks/cron-next/** eval/tasks/scenarios.go
T220 eval: new discriminating scenario `cron-next` (R4 in docs/ideas/eval-strategy.md; read section 4 and eval/tasks/retry-backoff and eval/tasks/semver-range as references of the target difficulty).

Create eval/tasks/cron-next/ with the layout of the other scenarios: repo/ (a small Go module, stdlib only, that builds, with a realistic starting point spread over at least two files), prompt.md (precise rules with examples, every requirement stated, ending with "Keep the module building with `go build ./...` and add no dependencies."), verify.sh (hidden tests written into the module then `go test`), solved/ (reference solution). Add "cron-next" to Names in eval/tasks/scenarios.go in alphabetical order.

The scenario: repo/ has a package cron that parses only '* * * * *'. Task: parse 5-field cron expressions (lists, ranges, steps like */15 and 1-30/5, month and weekday names, 7 as Sunday) with errors naming the field, and Next(t time.Time) returning the next matching minute strictly after t in t's location, with the Vixie rule that when both day-of-month and day-of-week are restricted, either matching is enough; handle DST gaps (skip non-existent local times) and impossible expressions like '0 0 30 2 *' (Next returns zero time and false within a 5-year search).

Difficulty target: a strong model needs 20 to 40 tool calls; cheap models should fail some of the stated edge cases. Hidden tests check only stated rules, many edge cases, table-driven.
Done when: `go test ./eval/tasks/...` (solved passes, repo fails) and `make check` pass.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `test(eval): ... (T220)` line.

paths: eval/tasks/text-wrap/**
T225 eval: new discriminating scenario `text-wrap` (R4 in docs/ideas/eval-strategy.md; read section 4 and eval/tasks/retry-backoff and eval/tasks/semver-range as references of the target difficulty).

Create eval/tasks/text-wrap/ with the layout of the other scenarios: repo/ (a small Go module, stdlib only, that builds, with a realistic starting point spread over at least two files), prompt.md (precise rules with examples, every requirement stated, ending with "Keep the module building with `go build ./...` and add no dependencies."), verify.sh (hidden tests written into the module then `go test`), solved/ (reference solution). Do NOT edit eval/tasks/scenarios.go (the lead registers the name; until then the scenario tests skip it, so check it yourself: run verify.sh against a copy of solved/ (must pass) and of repo/ (must fail), the way eval/tasks/tasks_test.go does).

The scenario: repo/ has a package wrap that splits on spaces at a fixed width. Task: Wrap(s string, width int, opts) with: width counted in runes of display width (East Asian wide runes count 2 per a provided table in repo/, combining marks 0), words longer than width broken only when opts.BreakLong, existing newlines kept, paragraphs (blank lines) kept, indent and hanging indent options counted in the width, trailing spaces trimmed, tabs expanded to a tab stop option, and a Justify option that spreads extra spaces from the left except on the last line of a paragraph.

Difficulty target: a strong model needs 20 to 40 tool calls; cheap models should fail some of the stated edge cases. Hidden tests check only stated rules, many edge cases, table-driven.
Done when: verify.sh passes on solved/ and fails on repo/, and `make check` passes.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `test(eval): ... (T225)` line.

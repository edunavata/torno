paths: eval/tasks/toml-subset/**
T222 eval: new discriminating scenario `toml-subset` (R4 in docs/ideas/eval-strategy.md; read section 4 and eval/tasks/retry-backoff and eval/tasks/semver-range as references of the target difficulty).

Create eval/tasks/toml-subset/ with the layout of the other scenarios: repo/ (a small Go module, stdlib only, that builds, with a realistic starting point spread over at least two files), prompt.md (precise rules with examples, every requirement stated, ending with "Keep the module building with `go build ./...` and add no dependencies."), verify.sh (hidden tests written into the module then `go test`), solved/ (reference solution). Do NOT edit eval/tasks/scenarios.go (the lead registers the name; until then the scenario tests skip it, so check it yourself: run verify.sh against a copy of solved/ (must pass) and of repo/ (must fail), the way eval/tasks/tasks_test.go does).

The scenario: repo/ has a package conf that reads key = value lines. Task: a TOML subset decoder into map[string]any: bare and quoted keys, dotted keys, [tables] and [[arrays of tables]], strings (basic with escapes incl. \\uXXXX, literal, multi-line both kinds with line-ending backslash), integers (underscores, hex/oct/bin, sign), floats, booleans, inline tables, arrays; errors with line number for a redefined key or table and for mixing a table with a dotted key definition.

Difficulty target: a strong model needs 20 to 40 tool calls; cheap models should fail some of the stated edge cases. Hidden tests check only stated rules, many edge cases, table-driven.
Done when: verify.sh passes on solved/ and fails on repo/, and `make check` passes.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `test(eval): ... (T222)` line.

paths: eval/tasks/lsm-merge-iter/**
T223 eval: new discriminating scenario `lsm-merge-iter` (R4 in docs/ideas/eval-strategy.md; read section 4 and eval/tasks/retry-backoff and eval/tasks/semver-range as references of the target difficulty).

Create eval/tasks/lsm-merge-iter/ with the layout of the other scenarios: repo/ (a small Go module, stdlib only, that builds, with a realistic starting point spread over at least two files), prompt.md (precise rules with examples, every requirement stated, ending with "Keep the module building with `go build ./...` and add no dependencies."), verify.sh (hidden tests written into the module then `go test`), solved/ (reference solution). Do NOT edit eval/tasks/scenarios.go (the lead registers the name; until then the scenario tests skip it, so check it yourself: run verify.sh against a copy of solved/ (must pass) and of repo/ (must fail), the way eval/tasks/tasks_test.go does).

The scenario: repo/ has a package kv with a single sorted in-memory map. Task: a k-way merging iterator over N sorted sources (each a slice of (key, seq, value, tombstone) entries sorted by key then seq desc): yields each key once with the newest seq, hides tombstoned keys, supports Seek(key) and a [start, end) range, and a snapshot seq that hides newer entries; plus a Compact(sources) that returns one source dropping shadowed versions and, only when told it is the bottom level, tombstones.

Difficulty target: a strong model needs 20 to 40 tool calls; cheap models should fail some of the stated edge cases. Hidden tests check only stated rules, many edge cases, table-driven.
Done when: verify.sh passes on solved/ and fails on repo/, and `make check` passes.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `test(eval): ... (T223)` line.

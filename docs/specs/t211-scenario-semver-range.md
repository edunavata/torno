paths: eval/tasks/semver-range/** eval/tasks/scenarios.go
T211 eval: new discriminating scenario `semver-range` (R4 in docs/ideas/eval-strategy.md: grow the pool of scenarios that separate cheap models; read section 4 and eval/tasks/retry-backoff as the reference of the target difficulty).

Create eval/tasks/semver-range/ with the layout of the other scenarios: repo/ (a small Go module, stdlib only, that builds, with a realistic starting point spread over at least two files), prompt.md (precise rules with examples, every requirement stated, ending with "Keep the module building with `go build ./...` and add no dependencies."), verify.sh (hidden tests written into the module then `go test`), solved/ (reference solution). Add "semver-range" to Names in eval/tasks/scenarios.go in alphabetical order.

The scenario: repo/ has a package semver with Parse for MAJOR.MINOR.PATCH only. Task: full SemVer 2.0 parsing (pre-release identifiers, build metadata ignored for precedence, numeric vs alphanumeric identifier ordering, leading zeros rejected), Compare, and a Range type parsed from constraints like '>=1.2.3 <2.0.0', '^1.2.3', '~1.2', '1.x', '*', and '||' alternatives, with the npm rule that pre-releases only match a comparator with the same major.minor.patch tuple that itself has a pre-release.

Difficulty target: a strong model needs 20 to 40 tool calls; cheap models should fail some of the stated edge cases. Hidden tests check only stated rules, many edge cases, table-driven.
Done when: `go test ./eval/tasks/...` (solved passes, repo fails) and `make check` pass.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `test(eval): ... (T211)` line.

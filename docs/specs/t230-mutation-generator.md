paths: eval/mutate/** docs/ideas/scenario-sources.md
T230 eval: deterministic mutation scenario generator (T229 recommendation (b); read docs/ideas/scenario-sources.md first).
Write a small Go program `eval/mutate` (package main under eval/mutate/, stdlib only: go/parser, go/ast, go/printer; it is a dev tool run with `go run ./eval/mutate`, not a shipped binary) that:
1. Takes `-pkg DIR` (e.g. internal/permission), `-out DIR` (where to write scenarios), `-max N`, `-seed N`.
2. Finds mutation sites in the package's non-test .go files: relational operator swaps (< <=, > >=, == !=), boolean negation of an if condition, `&&` to `||`, removal of a `return` that ends a block early (only when the function still compiles), integer constant +1/-1. Deterministic order (file, position), then a seeded sample of up to N.
3. For each candidate: copies the whole module into a temp dir, applies the mutation, runs `go build ./...` and `go test ./<pkg>` (no network: set GOFLAGS=-mod=mod is NOT allowed; use the module cache as is and GOFLAGS=-mod=readonly if needed). Keeps it only if it builds and at least one existing test fails (killed); counts equivalent (tests pass) and non-compiling ones.
4. For each kept mutant writes a scenario dir `<out>/mut-<pkg>-<n>/` with the layout of eval/tasks/*: repo/ = the mutated module subset needed (the whole module is fine if under 2 MB; otherwise the package and its in-module imports), prompt.md = a bug report written from the failing test names and messages only (never the mutation itself), e.g. "TestX fails: <first failure lines>. Find and fix the bug; do not change tests.", verify.sh = runs `go test ./<pkg>` and fails if any _test.go differs from the original (checksum list embedded), solved/ = the original module.
5. Prints a summary: sites, sampled, killed, equivalent, non-compiling, written.
Do not register anything in eval/tasks/scenarios.go and do not write into eval/tasks: output goes to -out only.
Tests: unit tests for the site finder and each mutation operator on small source strings; one test that runs the whole pipeline on a tiny module in testdata (two functions, one test) and writes one scenario.
Add a short "Generator" note at the end of docs/ideas/scenario-sources.md with the command.
Done when tested and `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `feat(eval): ... (T230)` line.

paths: eval/tasks/scenarios.go eval/tasks/*_test.go cmd/torno-eval/** internal/eval/** docs/eval.md docs/cli-contract.md
T250 eval: target subsets for the hypotheses of milestone "measured improvement" (Edu OK 2026-12-08). Minimal, nothing more.
From docs/ideas/pilot-failures.md:
- turns subset (coder out of turns with its own tests green; for H2 and the finish tool): toml-subset, unified-diff, cron-next.
- edges subset (glm-flash missed an edge case the prompt states; for H1): interval-set, json-merge-patch, lsm-merge-iter, path-router, rate-limiter, retry-backoff, semver-range, text-wrap, toml-subset.
1. eval/tasks/scenarios.go: `var Subsets = map[string][]string{"turns": {...}, "edges": {...}}` with a short comment citing the analysis; the scenario tests check every name exists in Names.
2. `torno-eval compare` gets `--subset NAME`: it reports the comparison restricted to that subset's scenarios (same output format, a header line saying which subset). Unknown name: usage error listing the valid names. Without the flag nothing changes.
3. docs/eval.md and docs/cli-contract.md: document the flag in one or two lines.
Tests: compare with --subset on recorded JSONL keeps only those scenarios; unknown subset is a usage error.
Done when tested and `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one line `commit: feat(eval): ... (T250)`.

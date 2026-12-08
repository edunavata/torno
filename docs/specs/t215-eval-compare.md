paths: internal/eval/** cmd/torno-eval/** docs/cli-contract.md
T215 torno-eval compare (R3 in docs/ideas/eval-strategy.md; read sections 4 and 5 first; row fields from T210: arm, rep, seed, fail_reason).
Add a subcommand `torno-eval compare A.jsonl B.jsonl [--metric pass|cost] [--boot N] [--seed N] [--json]` (Go, stdlib, logic in internal/eval, flags in cmd/torno-eval). A and B are result files of two arms run on the same scenarios.
Report, per arm: number of scenarios, reps, runs; pass rate; pass^k (fraction of scenarios where all k reps passed, k = the reps of that scenario); cost per passed run (total cost / passed runs, "-" when none); median turns.
Paired analysis over scenarios present in both files (list scenarios present in only one and exclude them):
- per scenario: pass rate in A, in B, difference B-A;
- effect = mean of per-scenario differences;
- 95% CI by a clustered bootstrap: resample scenarios with replacement, then reps within each chosen scenario with replacement, N iterations (default 2000), percentile interval, seeded (--seed, default 1, printed) so the output is reproducible;
- cost per passed run per arm with the same bootstrap (ratio of sums inside each resample); report the CI of the ratio B/A;
- sign test on scenarios (count of scenarios B better, A better, tie; exact two-sided binomial p over non-ties);
- verdict line exactly: "difference detected" when the effect CI excludes 0, else "no difference detected (CI includes 0)"; plus a line "flaky scenarios: N" (scenarios whose reps disagree within an arm).
Output: a plain table for humans; --json prints one object with all numbers.
Tests (table-driven, no network): known-answer cases computed by hand: identical arms (effect 0, CI includes 0, sign p = 1); B always passes and A always fails on 10 scenarios (effect 1, CI [1,1], difference detected, sign p = 2/1024); a small mixed case with exact per-scenario differences and mean; scenarios only in one file are excluded and listed; bootstrap reproducible for a fixed seed; pass^k with unequal reps; cost "-" when no passes. Document the subcommand in docs/cli-contract.md (torno-eval section) and --help.
Done when every item is tested and `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `feat(eval): ... (T215)` line.

## Review (Sonnet, statistical)

Two bugs fixed by the reviewer: the cost-ratio estimate now sums over paired scenarios only, like its CI; the cost metric no longer drops scenarios where A costs 0 per pass. Open: verdict wording when there are no paired scenarios (T221).

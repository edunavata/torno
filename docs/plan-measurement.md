Closed 2026-12-08 (v0.4.0). Next: docs/plan-improvement.md.

# Plan: measurement (milestone M)

Written 2026-12-08 after v0.3.0 (main at f0814fe). Pillars 2 (cost per verified task) and 3 (measurable), plus the pillar 4 audit that closes the milestone. Each task below is one spec, one branch and one commit. Decisions are in docs/decisions.md.

Goal: know what a verified task costs, per model, on scenarios hard enough to tell models apart; record the run and task metrics that make the number possible from real use; fix the task models with data; and check that the repo stayed small.

## 1. Tasks

Status: done or pending. Executor: torno unless noted.

| id | status | title |
| --- | --- | --- |
| T194 | done | agent: budget note at 80% of `max_turns` or `max_cost` (D-069) |
| T195 | done | eval: harder scenarios, since the first three passed 12/12 on two models |
| T196 | done | cli: run metrics in the result JSON (D-070) |
| T197 | done | scripts: task metrics as git trailers on the task commit (D-070) |
| T199 | done | docs: run metrics and budget note in docs/architecture.md |
| T200 | done | watch: `torno-watch`, read-only viewer for sessions and stream-json (D-071) |
| T201 | done | scripts: close-task rebuilds `torno-watch` |
| T202 | done | watch: UX review of `torno-watch` |
| T203 | done | release: CHANGELOG [Unreleased] for T194-T201 |
| T204 | done | eval: four models on the hard scenarios, and a recheck of the budget note (D-072, D-073) |
| T205 | done | netproxy: flaky `TestReceiveInFlightCap` waits for the last callback |
| T207 | done | study: state of the art in LLM and agent evaluation, reviewed against ours (Opus, launched by Edu); output docs/ideas/eval-strategy.md |
| T209 | done | audit: size and dead code across the repo (pillar 4); report in docs/ideas/, no code changes |
| T210 | done | eval: labelled rows and `--reps` (R1-R2) |
| T211-T214, T217-T220 | done | eval: discriminating scenarios (R4) |
| T215 | done | eval: compare with paired bootstrap CI (R3) |
| T216 | done | docs: outside review fixes (D-074) |
| T221 | done | eval: smoke tier and inconclusive verdicts (R5) |
| T222-T225 | done | eval: four more discriminating scenarios |
| T227 | done | study: audit of all model-facing text (system prompt, workspace note, tool descriptions, errors and denial notes, budget note, compaction prompt, run-task preamble, AGENTS.md) against the code and the decisions; findings classed FALSE, CONTRADICTION or IMPROVEMENT; output docs/ideas/prompt-audit.md (Sonnet) |
| T228 | done | fix: one commit correcting every FALSE and CONTRADICTION from T227 (after T227) |
| T229 | done | study: scenario sources table docs/ideas/scenario-sources.md, replay of task history against deterministic mutations (torno) |
| T230 | done | eval: scenario generator from the chosen source (after T229) |
| T231 | done | eval: 3 or 4 deliberately ambiguous scenarios (prerequisite of D-076) |
| T232 | done | scripts: cheat detection in run-task.sh, diff of test files and of files outside the spec's paths, a pass with a cheat does not count (R11) |
| T233 | done | eval: calibration pilot, about 180 runs, about $4, Edu's explicit OK first |
| T235 | done | fix: the workspace note must be true per profile |
| T236 | done | eval/mutate: better bug reports in generated mutation prompts |
| T237 | done | eval: split the scenarios into dev/ and heldout/ |
| T238 | done | study: held-out privacy and public Go benchmarks, docs/ideas/eval-privacy.md |
| T239 | done | eval: scenario metadata, creation date and canary |
| T240 | done | eval: mutation calibration |
| T241 | done | fix(eval): read the final message only from the result line |
| T242 | done | test(eval): three hard scenarios (interval-set, expr-eval, dep-resolver) |
| T243 | done | refactor: one internal/cli package for the CLI helpers of the three binaries |
| T244 | done | chore: close milestone M with the calibration results |

Not in M: T234 (`-p -`, prompt from stdin) is in the backlog.

T207 is done (docs/ideas/eval-strategy.md): it was research only, its recommendations are prioritized with value and cost each, and Edu picks which ones ship, each as its own task. T209 does not change code either.

## 2. What was measured

- Budget note, A/B at `max_turns` 12 on the three hard scenarios, 18 runs per arm: 10/18 passed with the note against 7/18 without, and a lower cost per passed run. Kept; recheck on a larger sample (D-072).
- Four models on the hard scenarios, three passes each, 36 runs: coder 8/9 at $0.0231 per passed run, glm-flash 8/9 at $0.0175, gemini-3-flash 4/9 at $0.1154, qwen3-coder-next 0/9. `coder` and `glm-flash` stay the task models (D-073).
- Cost per verified task: the definition and the script are in docs/ideas/cost-per-task.md (`docs/ideas/logstats/cost.py`), and the tables of the four-model eval are there too.
- Run and task metrics: the result JSON carries `model_ms`, `tool_ms`, tool calls and errors, retries, fallback and `budget_note`; each task commit made by run-task carries `Torno-*` trailers (D-070). `torno-stats` (T198, backlog) will aggregate them once there are a few weeks of trailers; it is not part of M.
- Calibration pilot (T233, D-080): 15 scenarios x coder and glm-flash x 3 reps, 90 runs, $2.21. coder 40/45 (89%) at $0.032 per passed run, glm-flash 24/45 (53%) at $0.038. 13 of 15 discriminate; csv-dialect and ini-config-merge go to smoke. Plus T242: interval-set discriminates (3/3 against 1/3), and expr-eval and dep-resolver go to smoke ($0.24). Pool after M: 15 discriminating scenarios, the D-074 minimum.
- Mutation scenarios (T240, D-081): 14 single-site mutants of internal/permission and internal/tool/builtin, 84 runs, $0.32; 13 of 14 passed 3/3 by both models. Mutation is not a held-out source.

## 3. Exit criteria

- Pool of at least 15 discriminating scenarios calibrated by the D-074 protocol. Met: 15 (D-080).
- Dev and heldout exist; new scenarios carry date and canary; the heldout privacy rule is documented (D-079). Met (T237-T239).
- Model-facing text without FALSE or CONTRADICTION findings (T227-T228). Met.
- Cheat detection active in run-task (T232). Met.
- T209 done and pillar 4 redefined (D-075). Met.
- Then Edu tags `v0.4.0` (D-041). Pending.

The next milestone needs about 3 batches of about 10 new scenarios at about 50% discriminating to reach about 15 heldout.

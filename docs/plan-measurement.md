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
| T209 | pending | audit: size and dead code across the repo (pillar 4); report in docs/ideas/, no code changes |

T207 is done (docs/ideas/eval-strategy.md): it was research only, its recommendations are prioritized with value and cost each, and Edu picks which ones ship, each as its own task. T209 does not change code either.

## 2. What was measured

- Budget note, A/B at `max_turns` 12 on the three hard scenarios, 18 runs per arm: 10/18 passed with the note against 7/18 without, and a lower cost per passed run. Kept; recheck on a larger sample (D-072).
- Four models on the hard scenarios, three passes each, 36 runs: coder 8/9 at $0.0231 per passed run, glm-flash 8/9 at $0.0175, gemini-3-flash 4/9 at $0.1154, qwen3-coder-next 0/9. `coder` and `glm-flash` stay the task models (D-073).
- Cost per verified task: the definition and the script are in docs/ideas/cost-per-task.md (`docs/ideas/logstats/cost.py`), and the tables of the four-model eval are there too.
- Run and task metrics: the result JSON carries `model_ms`, `tool_ms`, tool calls and errors, retries, fallback and `budget_note`; each task commit made by run-task carries `Torno-*` trailers (D-070). `torno-stats` (T198, backlog) will aggregate them once there are a few weeks of trailers; it is not part of M.

## 3. Exit criteria

- Cost per verified task measured on the hard scenarios and the task models fixed (done: D-073).
- The T207 study done and the recommendations Edu chooses shipped.
- The T209 size and dead-code audit (pillar 4) done.
- Then Edu tags `v0.4.0` (D-041).

# Plan: measured improvement (milestone I)

Written 2026-12-08 after v0.4.0, with the repository public (main at 6bf6af5). Pillars 2 (cost per verified task) and 3 (measurable). Each task below is one spec, one branch and one commit. Decisions are in docs/decisions.md; the protocol is D-074.

Goal: improve torno only with changes the D-074 protocol shows. A change ships only when the measurement says so; "inconclusive" keeps the simpler or cheaper option.

## 1. Tasks

Status: done or pending. Executor: torno unless noted. The dev pool after D-080, T242 and D-081 is 19 scenarios.

| id | status | title |
| --- | --- | --- |
| T246 | done | fix(agent): a response cut by max tokens is recoverable |
| T247 | done | fix(eval): state the replace reason for an expired entry in lru-ttl-cache |
| T248 | done | scripts: eval smoke gate and stray names under eval/tasks |
| T249 | done | config: coder is the default model, glm-flash its fallback (D-082) |
| T250 | done | eval: target subsets (`--subset`) for the hypotheses |
| T252, T253, T256-T260 | done | docs and CI: the repository is public (T252 audit, T253 heldout retired, T256 scrub, T257 MIT, T258 public docs, T259 fork PR CI, T260 lead profile) (D-085) |
| T264 | done | chore: decisions since v0.4.0 (D-082 to D-086) and this milestone |
| T254 | pending | eval: heldout tooling: `TORNO_HELDOUT_DIR` in new-scenario.sh and the tests |
| T255 | pending | eval: first heldout batch, 12 scenarios written by Sonnet in the private repository (calibration about $2) |
| T265 | pending | eval: new baseline on dev with coder (57 runs: 19 scenarios x 3 reps, about $1.9) |
| T266 | done | agent: H1, turn the prompt's stated edge cases and examples into tests before finishing (rejected, D-087) |
| T267 | done | agent: H2, the spec is the only oracle (not adopted, D-088) |
| T268 | done | agent: the `finish` tool (D-076) (not adopted, D-089) |

Order: T265 first; T254 then T255 (the tooling the first heldout batch needs); then T266, T267 and T268, each measured on dev with `compare` and `--subset` and then confirmed once on heldout.

H1 and H2 are hypotheses 2 and 3 of T245 (docs/ideas/pilot-failures.md): a boundary checklist derived from the prompt, and the spec as the only oracle instead of external ones (toml-test, tomllib, `/tmp/dd` harnesses). T268 is the tool deferred by D-076. Each closes only with a verdict (adopted, rejected or inconclusive) and its `compare` output on the record.

## 2. What will be measured

- T265 is the reference point: coder x 19 scenarios x 3 reps on dev (57 runs, about $1.9). The D-082 numbers stay the prior baseline.
- Every change is measured on dev with `torno-eval compare` (paired bootstrap CI, D-074), on the subset its hypothesis targets: `turns` for H2 and finish, `edges` for H1.
- A winner is confirmed once on the heldout (12 scenarios, T255) before adoption. The heldout is consulted only to close a hypothesis and every consultation is logged (D-084).

## 3. Exit criteria

- Each of H1, H2 and finish has a verdict recorded (adopted, rejected or inconclusive) with its `compare` output.
- The heldout has at least 10 calibrated scenarios, or the shortfall is recorded.
- Then Edu tags `v0.5.0` (D-041).

## 4. Volume estimate

About 30-40 Sonnet-written scenarios for 10-15 valid heldout at about 1 in 3.

## Outcome (2026-12-09)

The milestone closed with three verdicts, all on the dev pool (19 discriminating scenarios x 3 reps, coder, seed 300) and all rescored with the fixed verifiers of D-090. The baseline is 91.2% pass at $0.0297 per pass.

- H1, "turn every stated example and edge case into a test": rejected (D-087). Rescored 87.7% against 91.2%, effect -0.04 [-0.16, 0.07], sign 2 against 4, more turns (median 17 against 14).
- H2, "the task statement is the only oracle": no effect, not adopted (D-088). Rescored 93.0% against 91.2%, effect +0.02 [-0.09, 0.12]; cost per pass ratio 0.82 [0.58, 1.27], and the turns subset ratio 0.54 [0.26, 0.98] on 3 scenarios only, a lead, not a result.
- H3, the `finish` tool (T270): not adopted (D-089). Rescored 87.7% against 91.2%, effect -0.04 [-0.16, 0.11], pass^3 63% against 79%. Branch t270 was not merged and D-076 stays deferred.
- The heldout was not consulted for any of the three (D-084).

Most of what looked like agent failure was the instrument (D-090): 21 of 37 failed runs were the ambiguous verifiers rejecting a stop written in prose, and 5 tested a semver-range rule the prompt did not state. The verifiers now accept a prose stop, frozen-legacy rejects the go.mod ignore workaround, and semver-range states the rule in the prompt.

`compare` keeps its two-stage bootstrap (D-091) and now prints the detectable effect (about ±11 pp at this size), the valid iterations and a cost-per-pass population note.

Conclusion (D-092): stop iterating the agent; freeze torno after v0.5.0 and move to the harness. Evals become a regression guard before releases, real failures feed eval/candidates.md (T274), and the pool is large enough for large effects (model choice, regressions) but not for prompt-sized changes; more scenarios, not more reps, are what adds power.

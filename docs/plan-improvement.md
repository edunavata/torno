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
| T266 | pending | agent: H1, turn the prompt's stated edge cases and examples into tests before finishing |
| T267 | pending | agent: H2, the spec is the only oracle |
| T268 | pending | agent: the `finish` tool (D-076) |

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

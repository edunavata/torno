# Eval strategy: state of the art against ours (T207)

Research only, no code change. Written 2026-12-08 against main at 786dc1a. Sources are linked inline. Figures from web search snippets that I did not check in the paper itself are marked (secondary). Numbers about torno come from the repo and were recomputed here.

## 1. What we do today

- `torno-eval` runs `torno -p` per scenario x model in a temp git copy of `eval/tasks/<name>/repo`, then `verify.sh` (hidden `go test`). Pass is binary, no LLM judge (design.md "Headless mode and evaluation").
- 30 scenarios: 10 Exercism ports (public, old), 17 in-house, of which 3 are "hard" (`ini-config-merge`, `retry-backoff`, `cli-subcommands`, T195). Only the 3 hard ones separate models (D-073).
- One JSONL row per run (pass, turns, turns after green, tokens, cost, duration, session path, torno version). `cost.py` turns rows into cost per passed run (cost-per-task.md).
- Repetition is manual: there is no `--reps`, and no arm or repetition label in a row. D-072 (budget note, 10/18 vs 7/18) and D-073 (four models, 36 runs) are 3 passes over 3 scenarios.
- Real use feeds the other half: result JSON metrics (D-070), `Torno-*` trailers on task commits (7 commits so far), one spec per task in `docs/specs/` (43), 885 session dirs, and unreviewed analysis scripts in `docs/ideas/logstats/`.

## 2. Gaps against the state of the art

### 2.1 Methodology and contamination

- **Public tasks are contaminated; ours partly are.** OpenAI stopped reporting SWE-bench Verified because frontier models reproduce gold patches from the task ID ([OpenAI](https://openai.com/index/why-we-no-longer-evaluate-swe-bench-verified/)); fresh-task designs (SWE-bench-Live, SWE-rebench) keep only issues newer than the model cutoff ([summary](https://www.codesota.com/news/swe-bench-contamination-debate)). Evidence here: 10 of 30 scenarios are Exercism exercises, public for years, so likely seen in training (not measured). T195 found the first three scenarios passed 12/12 on two models, i.e. at ceiling. The 17 in-house ones are private, but become public if this repo is.
- **Too few discriminating tasks.** Of 30 scenarios, 3 are not at ceiling. A task that every model passes or fails every time carries no information about a difference. In a 32-scenario study, 15 passed 5/5, 1 failed 5/5 and only 16 were flaky ([variance notes](https://github.com/Cinderella-Man/elixir-swe-bench/blob/main/docs/research/run-to-run-variance-2026-10-26.md), secondary). Anthropic: a score near 0 on a task "is most often a signal of a broken task" ([Demystifying evals](https://www.anthropic.com/research/demystifying-evals-for-ai-agents)). `qwen3-coder-next` 0/9 and `retry-backoff` 0/3 for two models are worth that check before we conclude about the model.
- **Only pass@1-like numbers.** tau-bench argues for pass^k, the chance that all k trials succeed, because an agent with 90% per trial drops to about 57% at k=8 ([Sierra](https://sierra.ai/blog/tau-bench-shaping-development-evaluation-agents), secondary figure). torno is for unattended work (pillar 1 and 2 of the design): consistency is the product, and we never report it. With 3 passes we could report pass^3 today from the rows, if the rows carried a repetition id.
- **No separation of agent and model effect.** The budget note A/B changes the harness, the model comparison changes the model; both use the same 3 scenarios, so results are confounded with scenario choice.

### 2.2 Statistics on small samples

- **Our A/B results are noise.** Computed here with Fisher's exact test, treating all 18 runs as independent (which flatters us): 10/18 vs 7/18 gives p = 0.51; Wilson 95% intervals are 34-75% and 20-61%, almost fully overlapping. coder/glm-flash 8/9 vs gemini 4/9: p = 0.13. glm-flash 5/9 vs 2/9 with the note: p = 0.33. D-072 kept the note on a result that cannot tell it from zero effect (a reasonable default, but not evidence).
- **Runs are not independent.** The 18 runs are 3 scenarios x 3 passes x 2 models. Runs of one scenario are correlated, so the effective n is closer to 3 clusters than to 18. Miller shows that ignoring clustering can overstate precision by over 3x, and that the right test is on per-question paired differences, whose variance is smaller whenever the two arms are positively correlated ([Adding Error Bars to Evals](https://arxiv.org/abs/2411.00640)).
- **Power.** For 55% vs 39% pass rates (the observed gap), an unpaired two-sample test needs about 150 runs per arm for 80% power; for 80% vs 60% about 80 per arm; for 90% vs 70% about 60. Paired designs over many scenarios need fewer runs.
- **Variance is real even on big benchmarks.** Repeated runs on SWE-bench Verified vary 2.2 to 6.0 points per run in one study (secondary), 0.37 points sd in another, and 50-127 task sets vary 2.7 to 5.3 points ([same notes](https://github.com/Cinderella-Man/elixir-swe-bench/blob/main/docs/research/run-to-run-variance-2026-10-26.md), [survey](https://arxiv.org/pdf/2608.13867)). Terminal-Bench 2.0 uses at least 5 runs per pair and reports 95% intervals (secondary). We have 3 scenarios.
- **Cheap A/B for agents is an active topic** ([DeltaSelect](https://arxiv.org/pdf/2609.19607), title only; not read).

### 2.3 Cost-aware evaluation

- We already have the right headline metric, cost per passed run, and the right instinct (D-073). Gaps:
  - **No interval on it.** $0.0175 vs $0.0231 per passed run rests on 8 passes each. The two are not distinguishable.
  - **No Pareto view.** "AI Agents That Matter" argues that every agent result should be a cost vs accuracy curve, and that simple baselines (retry, escalation) often dominate fancy agents at much lower cost ([paper](https://arxiv.org/pdf/2407.01502)). D-073 picks models by a table; a plot of pass rate vs cost per run, and the same at several `max_turns`/`max_cost` caps, shows the frontier and the budget at which each model stops being useful.
  - **Budget caps are fixed per eval** (12 turns for the A/B, 40 for D-073). The same model at 12 and 40 turns is two points on a curve we never draw.
  - **Cached-token cost is in the rows but not in the analysis.** Price is per model, so cost per passed run mixes price and behavior; turns, input tokens and `cached_tokens` per passed run would separate "cheaper model" from "fewer steps".

### 2.4 Trajectory and log analysis

- State of the art mixes code graders with transcript review. Anthropic's step 6: read the transcripts of many trials, since only transcripts show whether the agent erred or the grader rejected a valid answer ([Demystifying evals](https://www.anthropic.com/research/demystifying-evals-for-ai-agents)). We do this by hand and via `torno-watch`; no sampled review is recorded.
- **Failure taxonomies.** MAST labels multi-agent traces with 14 failure modes in 3 groups (specification, inter-agent misalignment, verification and termination), with annotator kappa 0.88, and a few-shot LLM judge at kappa about 0.77 (secondary) ([MAST](https://arxiv.org/pdf/2503.13657)). Our single agent maps onto the third group: premature termination, incorrect verification, step repetition. Our own scripts already measure the same things deterministically (turns after green, loop detector, denied streaks, edit failures; polish-impact.md, turns-after-green.md), but they are unreviewed Python with its own green rule.
- **Outcome-only grading hides lucky passes** ([AgentLens](https://arxiv.org/pdf/2605.12925), abstract only). Our verify is hidden tests only; a pass that deleted code, edited protected files or ignored the spec is a pass. We record `tool_errors`, `denials` in `end` but do not report them next to pass.
- **LLM-as-judge pitfalls apply to trajectories**: position, verbosity and self-preference bias carry over; trajectory-length bias and argument blindness are new; judges flip on a false cue and are fooled by a confident closing message ([BabelJudge](https://arxiv.org/pdf/2606.22329), [Grounded but Not Immune](https://arxiv.org/pdf/2611.05662), [Frozen Judges, Moving Agents](https://arxiv.org/pdf/2609.34198)). The design's rule (no LLM judge for pass/fail) is the state of the art; the gap is only that we have no plan for labeling failures at scale.

### 2.5 Online evals from real use

- Trace2Eval builds executable eval instances from anonymized real traces (query, recovered workspace, environment) and refreshes them as usage changes; it reports SWE-bench is 98.6% programming tasks against 41.8% of real traffic ([paper](https://arxiv.org/pdf/2611.06506)). Practitioner advice is the same shape: replay your last N merged PRs against each candidate agent ([FutureAGI](https://futureagi.com/blog/evaluating-coding-agents-2026/)).
- We hold the raw material and do not use it: each task commit has a spec (the prompt) and a parent commit (the starting repo), and its own tests are the verifier. 43 specs and 7 trailer commits are an eval set of real, post-cutoff, private tasks that nobody else can contaminate.

## 3. Data we log and do not use

| data | where | used today? |
| --- | --- | --- |
| `model_ms`, `tool_ms`, tool calls and errors per tool, retries, fallback, `budget_note` | result JSON (D-070) | not copied into eval rows; only in trailers |
| `usage` per turn (input, output, cached, cost) | session JSONL | only totals; no cost-by-turn curve, no cost after green |
| `end`: `denials`, `tool_errors`, `compactions`, reason | session JSONL | `compactions`, `turns_after_green` in rows; denials and tool errors not |
| `Error` string of a failed run | eval row | free text; no structured failure reason or class |
| `Torno-*` trailers (turns, cost, duration, gate) | 7 task commits | never aggregated (T198 backlog); gate verdict can be a free label for "passed first try" |
| specs and parent commits | `docs/specs/`, git | not used as eval instances |
| scenario, model, rep, arm | eval row | no arm or rep; reps are separate files by hand |
| first-try gate pass vs fix rounds | run-task output | not recorded |

## 4. Recommendations

Value is against pillar 2 (cost per verified task) and 3 (measurable). Cost: S under a day of torno work, M a few tasks, L a wave. Inside = in the torno binary or core; outside = `torno-eval`, `internal/eval`, scripts.

| # | recommendation | value | cost | where |
| --- | --- | --- | --- | --- |
| R1 | **Label and enrich eval rows**: `arm` (free text from a flag), `rep` index, and copy the D-070 metrics (`model_ms`, `tool_ms`, tool errors, retries, fallback, `budget_note`) plus a structured `fail_reason` into each row. Additive. | high: without a rep and arm label no paired analysis is possible | S | outside (`torno-eval`, `internal/eval`) |
| R2 | **`torno-eval --reps K`** with the order interleaved (arm and scenario shuffled, fixed seed recorded) so provider drift and rate limits do not align with an arm. | high | S | outside |
| R3 | **`torno-eval compare A.jsonl B.jsonl`** (Go, stdlib, in `internal/eval`, replacing the unreviewed Python): per-scenario pass rate, paired difference with bootstrap CI over scenarios, pass^k, cost per passed run with CI, McNemar or sign test on scenarios, and a plain verdict "no difference detected". | high: makes "10/18 vs 7/18" impossible to over-read | M | outside |
| R4 | **Discriminating scenario pool**: grow the non-ceiling set from 3 to about 20. Method: pilot every scenario with 2 models x 3 reps, drop those with 3/3 or 0/3 for both, repair 0/3 ones that may be broken, keep the rest as `tier: medium`. torno writes them from specs; they are private, in-house. | high: the real bottleneck (see 5) | L | outside (`eval/tasks`) |
| R5 | **Demote Exercism** to a smoke and regression tier, excluded from model selection and A/B (contaminated, at ceiling). Just a tag in the scenario list and the default `--tasks`. | medium | S | outside |
| R6 | **Replay eval from real tasks**: a script that, for a task commit with a spec, builds `repo/` from the parent, `prompt.md` from `docs/specs/t<N>`, and `verify.sh` from the tests the commit added; reviewed by hand before it enters the pool. Trailers give the baseline cost and turns per model for free. | high: private and fresh by construction; matches real use (Trace2Eval) | L | outside (script + `eval/tasks/real-*`) |
| R7 | **Cost Pareto report**: pass rate vs cost per run per model, at two or more budget caps, from the same rows; add input, cached and output tokens per passed run to separate price from behavior. Extend `compare`. | medium-high: decides the cheap-model default honestly | S after R3 | outside |
| R8 | **Failure classifier on sessions** (deterministic): stop reason, loop, denied streak, tool-error pattern, wasted turns after green, never ran the tests, premature stop. Replaces the unreviewed `logstats` Python with a Go `torno-stats` (T198), rule set taken from polish-impact.md and turns-after-green.md. | high for the 20% of failures that repeat | M | outside |
| R9 | **Sampled transcript review**: after each paid eval, read the 3 to 5 worst runs with `torno-watch` and write the cause in the decisions entry. A rule, not code. | medium | S | process |
| R10 | **LLM judge for failure labels only**, never for pass/fail, calibrated on 30 hand-labeled failures and re-calibrated when the judge model changes. Park it until R8 shows how many failures stay unclassified. | low now | M | outside |
| R11 | **Lucky-pass guard**: record in each row whether the run touched files outside the scenario's expected set or had denials; report it beside pass rate. | medium | S | outside |

Not recommended: SWE-bench Verified or Pro (Python, large infra, contaminated or paid, wrong language for a Go agent); a judge-based success metric; a tracing stack such as OpenTelemetry (D-070 chose JSON).

Suggested order: R1, R2, R3 (one wave, they share files), then R5, R4 and R7, then R8. R6 is the long-run investment. R9 starts now.

## 5. A minimal sound protocol for the next A/B or model comparison

Per-run cost is not the constraint: at about $0.02 per run, 120 runs cost about $2.40. Discriminating scenarios and the way we count are.

1. **Pre-register** in the task spec before running: the arms, the single primary metric (pass rate, or cost per passed run), the scenario set, k, caps (`max_turns`, `max_cost`), and the decision rule. No best-run selection, no new scenarios after seeing results.
2. **Unit is the scenario, not the run.** Use at least 15 discriminating scenarios (R4 pilot; today only 3 exist, so until R4 a comparison can only say "inconclusive" and must say so). Run every scenario in both arms, k = 3 reps each, order interleaved and randomized, same `torno` build (`torno_version` already in the row), same caps, same day.
3. **Compute per scenario** the pass rate in each arm and the difference; the arm effect is the mean of those differences. Get a 95% CI by bootstrapping scenarios, then reps within scenario (clustered, as Miller recommends). Scenarios that are 100% or 0% in both arms stay in the table but do not move the estimate.
4. **Cost metric**: total cost / passed runs per arm, with a bootstrap CI over scenarios (ratio of sums, so a failing arm pays for its failures). Also report median turns and tokens per passed run.
5. **Reliability metric**: pass^3 (passed all 3 reps) per arm next to pass rate.
6. **Report**: n scenarios, k reps, number of runs, torno version, caps; per arm pass rate, pass^3, cost per passed run; the paired difference with CI; the number of flaky scenarios; and one line, `difference detected` or `no difference detected (CI includes 0)`. Never a bare "10/18 vs 7/18".
7. **Decision rule** (proposal): ship a feature or a default if the pass-rate difference CI excludes 0, or if pass rate is non-inferior (CI lower bound above -10 points) and cost per passed run is lower with a CI that excludes 0. Otherwise keep the status quo and log it as inconclusive with the size of effect we could have detected.
8. **Cost to detect**: 20 scenarios x 3 reps x 2 arms = 120 runs, about $2.40 to $3 at today's cheap-model prices. A four-model comparison is 240 runs at that scale and is paired on the same scenarios.
9. **Read before concluding**: 3 to 5 failed transcripts per arm (R9). A 0/k scenario for every arm is a suspect scenario, not a hard one.

Stop rule for the next small test: the budget note (D-072) with the current 3 scenarios can only be called inconclusive. To settle it, wait for R4 and rerun by the protocol; until then keep the default and do not cite the 10/18 vs 7/18 as evidence.

## 6. Open questions for Edu

1. **Scenario pool (R4) or replay of real tasks (R6) first?** R4 is cheaper and gives results sooner; R6 is more representative and free of contamination, but takes more tooling. Recommendation: R4 first, R6 as the next milestone.
2. **Is a result that says "inconclusive" acceptable as a shipped finding?** The protocol will often return it with 15 scenarios. Recommendation: yes, and it means we keep the cheaper or simpler option by default.
3. **Is torno-eval allowed to grow `compare` and `--reps` (R1 to R3)?** They stay outside the core, but add code to a program that already is 25 KB plus 48 KB of tests (pillar 4). Recommendation: yes, they are the minimum to make pillar 3 true.
4. **Budget for a calibration pilot (R4):** 30 scenarios x 2 models x 3 reps is 180 runs, about $4. OK to run it when R1 to R3 land?
5. **LLM judge for failure labels (R10)**: park until R8 shows the need, or never? Recommendation: park.

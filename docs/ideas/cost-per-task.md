# Cost per verified task (T189)

Measurement only, no change to torno. The eval JSONL result files already carry a `cost_usd`
per run; this defines the metric that money belongs to and reads it back with
`docs/ideas/logstats/cost.py`.

## What the metric is

Each line of a torno-eval result file is one run of one scenario with one model
(`{"model", "scenario", "pass", "turns", "cost_usd", ...}`). From those rows:

- **cost per run** — total cost / runs. What an attempt costs on average.
- **cost per passed run** — total cost / passed runs. The key metric: what one *verified*
  task costs, including every failed attempt at the same scenarios, which the model also paid
  for. A model that fails is not cheaper than one that passes; its spend bought nothing, so
  cost per run under-states it.
- **median turns** — the median `turns` of the runs, a rough effort proxy next to the money.

A run without a numeric `cost_usd` is counted in the `missing cost` column and treated as
zero cost; the script never crashes on it.

## How to run

From the repository root, stdlib only, isolated interpreter:

    python3 -I docs/ideas/logstats/cost.py <torno-eval-*.jsonl>...
    python3 -I docs/ideas/logstats/cost.py --by-scenario <torno-eval-*.jsonl>...

The first form prints one table per model over all files given. `--by-scenario` adds the same
table split by scenario.

## Output on the t162 files

`t162-full.jsonl`, `t162-sit.jsonl` and `t162-sit3.jsonl` (75 result rows):

```
result rows: 75 from 3 file(s)

== per model ==
| model | runs | passed | pass rate | total cost ($) | cost per run ($) | cost per passed run ($) | median turns | missing cost |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| coder | 30 | 29 | 96.7% | 0.2511 | 0.0084 | 0.0087 | 7 | 0 |
| explorer | 3 | 0 | 0.0% | 0.0904 | 0.0301 | - | 30 | 0 |
| gemini-3-flash-preview | 3 | 0 | 0.0% | 0.0000 | 0.0000 | - | 0 | 0 |
| glm-flash | 30 | 28 | 93.3% | 0.2257 | 0.0075 | 0.0081 | 7 | 0 |
| google/gemini-3-flash-preview | 3 | 2 | 66.7% | 0.0885 | 0.0295 | 0.0443 | 14 | 0 |
| qwen/qwen3-coder-next | 3 | 0 | 0.0% | 0.0977 | 0.0326 | - | 25 | 0 |
| qwen3-coder-next | 3 | 0 | 0.0% | 0.0000 | 0.0000 | - | 0 | 0 |
```

## Observations

- The two models with the full 30-run set are `coder` (29/30, 96.7%) and `glm-flash` (28/30,
  93.3%). Their cost per passed run, $0.0087 and $0.0081, is within 8% of their cost per run,
  $0.0084 and $0.0075: with one or two failed runs the correction is small but always upward.
- The two models that won no run, `explorer` (0/3, $0.0904) and `qwen/qwen3-coder-next`
  (0/3, $0.0977), have no cost per passed run (shown as `-`). Their cost per run, $0.0301 and
  $0.0326, is 3.5x to 4.0x the passing models' cost per passed run ($0.0081-$0.0087) while
  buying zero verified tasks.
- `google/gemini-3-flash-preview` passes 2 of 3: cost per run $0.0295 against cost per passed
  run $0.0443, 1.5x, because the one failure still spent its share.
- The rows are not comparable across models: `coder` and `glm-flash` ran 30 scenarios each,
  the other five rows only the 3 `stream-idle-timeout` scenarios. Among the non-vacuous rows
  the median turns there (14, 25, 30 against 7) reflect the scenario mix as much as the model.
- The `gemini-3-flash-preview` and `qwen3-coder-next` rows are setup failures (`turns` 0,
  cost 0) copied from the same result files; they add runs at 0% and $0 and do not move cost
  per passed run. No row in the three files is missing `cost_usd`.

## Hard scenarios, four models (T204)

`t204-all.jsonl`: the three hard scenarios (`ini-config-merge`, `retry-backoff`,
`cli-subcommands`) against four models, three passes each (36 runs), `max_turns` 40 and
`max_cost` $0.30.

```
result rows: 36 from 1 file(s)

== per model ==
| model | runs | passed | pass rate | total cost ($) | cost per run ($) | cost per passed run ($) | median turns | missing cost |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| coder | 9 | 8 | 88.9% | 0.1851 | 0.0206 | 0.0231 | 12 | 0 |
| glm-flash | 9 | 8 | 88.9% | 0.1397 | 0.0155 | 0.0175 | 20 | 0 |
| google/gemini-3-flash-preview | 9 | 4 | 44.4% | 0.4617 | 0.0513 | 0.1154 | 22 | 0 |
| qwen/qwen3-coder-next | 9 | 0 | 0.0% | 0.4133 | 0.0459 | - | 40 | 0 |
```

```
result rows: 36 from 1 file(s)

== per model ==
| model | runs | passed | pass rate | total cost ($) | cost per run ($) | cost per passed run ($) | median turns | missing cost |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| coder | 9 | 8 | 88.9% | 0.1851 | 0.0206 | 0.0231 | 12 | 0 |
| glm-flash | 9 | 8 | 88.9% | 0.1397 | 0.0155 | 0.0175 | 20 | 0 |
| google/gemini-3-flash-preview | 9 | 4 | 44.4% | 0.4617 | 0.0513 | 0.1154 | 22 | 0 |
| qwen/qwen3-coder-next | 9 | 0 | 0.0% | 0.4133 | 0.0459 | - | 40 | 0 |

== per scenario ==
| scenario | model | runs | passed | pass rate | total cost ($) | cost per run ($) | cost per passed run ($) | median turns | missing cost |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| cli-subcommands | coder | 3 | 3 | 100.0% | 0.0568 | 0.0189 | 0.0189 | 14 | 0 |
| cli-subcommands | glm-flash | 3 | 3 | 100.0% | 0.0385 | 0.0128 | 0.0128 | 15 | 0 |
| cli-subcommands | google/gemini-3-flash-preview | 3 | 1 | 33.3% | 0.1876 | 0.0625 | 0.1876 | 25 | 0 |
| cli-subcommands | qwen/qwen3-coder-next | 3 | 0 | 0.0% | 0.1276 | 0.0425 | - | 40 | 0 |
| ini-config-merge | coder | 3 | 3 | 100.0% | 0.0586 | 0.0195 | 0.0195 | 11 | 0 |
| ini-config-merge | glm-flash | 3 | 3 | 100.0% | 0.0590 | 0.0197 | 0.0197 | 26 | 0 |
| ini-config-merge | google/gemini-3-flash-preview | 3 | 3 | 100.0% | 0.1887 | 0.0629 | 0.0629 | 22 | 0 |
| ini-config-merge | qwen/qwen3-coder-next | 3 | 0 | 0.0% | 0.1850 | 0.0617 | - | 40 | 0 |
| retry-backoff | coder | 3 | 2 | 66.7% | 0.0698 | 0.0233 | 0.0349 | 20 | 0 |
| retry-backoff | glm-flash | 3 | 2 | 66.7% | 0.0422 | 0.0141 | 0.0211 | 20 | 0 |
| retry-backoff | google/gemini-3-flash-preview | 3 | 0 | 0.0% | 0.0854 | 0.0285 | - | 9 | 0 |
| retry-backoff | qwen/qwen3-coder-next | 3 | 0 | 0.0% | 0.1006 | 0.0335 | - | 13 | 0 |
```

- `coder` and `glm-flash` pass 8 of 9 (88.9%) and fail only in `retry-backoff`, 2 of 3 each.
  `glm-flash` costs $0.0175 per passed run against `coder`'s $0.0231, 24% less, and $0.1397
  against $0.1851 in total; both are the only models that pass `retry-backoff` at all.
- `google/gemini-3-flash-preview` passes 4 of 9 (44.4%) at $0.1154 per passed run, 5.0x
  `coder` and 6.6x `glm-flash`. Its spend, $0.4617, is the highest of the four, and two thirds
  of it bought nothing.
- `qwen/qwen3-coder-next` wins no run (0/9) while spending $0.4133, more than `coder` and
  `glm-flash` together ($0.3248). With no passed run there is no cost per passed run; its
  $0.0459 per run is the highest of the four, so every attempt was both fruitless and the most
  expensive.
- The scenarios separate by difficulty: `ini-config-merge` passes for three of four models
  (3/3 each for `coder`, `glm-flash` and `gemini`, 0/3 for `qwen`), `cli-subcommands` for two
  (3/3 `coder`, 3/3 `glm-flash`, 1/3 `gemini`, 0/3 `qwen`), and `retry-backoff` only for
  `coder` and `glm-flash` (2/3 each).
- The median turns track the outcome: `qwen` sits at 40, the `max_turns` cap, in all three
  scenarios and in the model table, while `coder` medians 12 and `glm-flash` 20. `gemini`'s
  median in `retry-backoff` is 9 with 0/3 passed, so it fails without exhausting the budget.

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

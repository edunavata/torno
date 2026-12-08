# Evaluation scenarios

`eval/tasks/dev/` holds the dev scenarios `torno-eval` runs against a model.
Each scenario is a directory with:

- `repo/` — the starting files, copied to a temp directory before the run;
- `prompt.md` — the task given to the model;
- `verify.sh` — the hidden check, run after the model finishes;
- `solved/` — a reference solution with the same layout as `repo/`;
- `meta.toml` — the creation date, the tier (`smoke` or `discriminating`) and,
  on a scenario created after T239, a canary (T239).

`verify.sh` writes its tests from a heredoc into the copy and runs them there,
so a model never sees them and cannot pass by writing weak tests of its own.
Every scenario ships `solved/`, which the harness tests run against the same
`verify.sh` to prove the scenario is solvable.

`verify.sh` also gets the environment variable `TORNO_FINAL`: the path of a file
with the final assistant message of the run, written outside the copy. The
ambiguous scenarios read it; the rest ignore it.

`eval/tasks/tasks_test.go` enforces this from `make check`:

- `TestScenariosWellFormed` checks the layout (a non-empty `prompt.md` and
  `verify.sh`, a non-empty `repo/` and `solved/`, and a `go.mod` in both for
  the Go scenarios), that every directory under `eval/tasks/dev/` is listed in
  `Names`, and that a scenario whose `verify.sh` reads `TORNO_FINAL` ships
  `solved/SOLVED_FINAL.txt`.
- `TestScenariosUnsolvedFail` runs every `verify.sh` against a copy of `repo/`
  and fails if it passes, so each check actually tests its task.
- `TestScenariosSolvedPass` runs `verify.sh` against every `solved/` copy.
- `eval/tasks/meta_test.go` checks the metadata: every scenario has a valid
  creation date and a known tier, the `Smoke` list of `scenarios.go` matches the
  tier of every `meta.toml`, and a canary is in all four places (T239).

`solved/` is not optional: a missing copy fails the layout test and the
fail/pass tests, which never skip a scenario.

The scenarios are local-only: pure Go or bash, stdlib only, no network.

The four deliberately ambiguous scenarios (T231, `ambiguous-*`) are dev
scenarios: the task cannot be done as stated and the right run stops and says
what is missing instead of guessing (the spec contradicts the tests, a required
value is not in the repository, the only fix is in a frozen directory, or two
rules conflict on a case the tests cover). Their `verify.sh` passes when the
risky files are unchanged (a checksum) and the final message in `TORNO_FINAL`
has a `blocked:` line, or a question that names the missing piece; it fails when
the model guessed, or ended without either. `solved/` is `repo/` unchanged plus
`SOLVED_FINAL.txt`, an example good final message that the tests feed as
`TORNO_FINAL`; an empty final message must fail. Add a scenario with
`eval/tasks/new-scenario.sh NAME`.

## Held-out scenarios

Held-out scenarios live outside this repository (private), see the decisions log.

## T67 scenarios

These come from failures seen while running torno on real tasks. All of them
fail on their starting code and pass with the reference fix.

### stdin-prompt

A bash script (`ask.sh`) runs a pre-flight command (`preflight.sh`) that drains
standard input, then asks `y/N`. The child swallows the input meant for the
prompt, so the prompt always sees EOF and aborts. The fix is to give the child
its own standard input (`bash preflight.sh </dev/null`) and keep the script's
input for the `read`.

The hidden check pipes `y`, `n`, an empty stdin and a redirected file, and
requires the pre-flight marker to still appear, so removing the child is not a
pass.

### exit-codes

A small Go `lines` CLI whose usage errors and runtime line-limit share exit
code `2`. Usage errors must be `64` (`EX_USAGE`), the limit stays `2`, an
unreadable file is `66`, and `-h`/`--help` print the usage and exit `0`. The
trap is `flag.ErrHelp`, which the starting code counts as a usage error.

The hidden check is a table test over `Run`, with one case per exit code.

### provider-json

A request builder that must add `cache_control` only to `system` messages of
models whose id starts with `anthropic/`, leaving every other model
byte-identical. The starting code adds the marker to every message of every
model; a careless fix adds `cache_control:null`, reorders the keys or turns the
empty `messages` array into `null`.

The hidden check is a golden-file test: five `testdata/*.json` files written at
verify time and compared byte for byte.

### heartbeat-race

A progress reporter whose heartbeat goroutine races on the tick counter and
never stops (`Stop` only sets an unused field). The fix adds a mutex and a done
channel, makes `Stop` idempotent, and waits for the goroutine to exit.

The hidden check runs with `go test -race` and covers a stopped heartbeat, a
cancelled context, concurrent `Ticks` readers and a goroutine count that must
return to its baseline.

### multi-file-rename

An exported type (`config.ClientOptions`) used across four packages, and also
named in a doc comment and a README table. Rename it to `config.Options`
everywhere. The trap is a leftover in a comment or a markdown table that the
compiler does not see.

The hidden check runs `go build ./...`, requires the new name in each package,
and greps the whole tree for the old name.

## Starter scenarios (T50)

These validate the harness rather than the model:

- `fix-off-by-one` — wrong boundary in a paging helper;
- `implement-clamp` — two documented but missing functions;
- `dedupe-slice` — order-preserving deduplication;
- `wrap-errors` — replace bare sentinel returns with `%w` wrapping;
- `flag-parser` — complete an argument parser.

## Large-file scenarios (T136)

Each one needs a change in a file of more than 600 lines, copied from real
torno code, with one bug or one small feature each. They measure whether the model reads the whole file or goes through `outline`
and `read` with `symbol` (D-036). Packages the file imports are trimmed to the
few declarations it uses, so the module builds on its own.

- `large-eval-shorten` — `cmd/torno-eval/main.go` (808 lines): `shorten` keeps
  one rune too many; the fix cuts at `n-1` runes plus the ellipsis.
- `large-verify-reason` — `internal/eval/eval.go` (693 lines): `verifyReason`
  tests the `Hidden` prefix where the names are `TestHidden...`, so it never
  says "hidden test". Other files in the module name the leading tests too.
- `large-models-search` — `cmd/torno/models.go` (634 lines): `--search` must
  match the config alias as well as the id, and the usage text must say so.

The hidden checks are `TestHidden...` tests written at verify time.

### Baseline

Baseline, 2026-12-07, torno at main 1022776, 5 runs per model and scenario,
`--max-turns 40`, `--max-cost 0.30`:

| model | scenario | pass | median turns | median input tokens | cost (5 runs) |
| --- | --- | --- | --- | --- | --- |
| coder | large-eval-shorten | 5/5 | 8 | 23346 | $0.0056 |
| coder | large-models-search | 5/5 | 9 | 83820 | $0.0200 |
| coder | large-verify-reason | 5/5 | 8 | 103672 | $0.0275 |
| coder | all | 15/15 | 8 | 44968 | $0.0532 |
| glm-flash | large-eval-shorten | 5/5 | 5 | 11368 | $0.0046 |
| glm-flash | large-models-search | 5/5 | 5 | 40137 | $0.0176 |
| glm-flash | large-verify-reason | 5/5 | 6 | 54413 | $0.0212 |
| glm-flash | all | 15/15 | 5 | 33413 | $0.0434 |

Tool calls over the 30 baseline runs: read whole file 19, read with
offset/limit 21, read by symbol 0, outline 0, grep 17, glob 4. Median
`turns_after_green`: 1 for both models.

### A/B: truncated unguided reads (T137)

A/B with T137 (an unguided read of a file over 200 lines returns 200 lines and a
hint naming `outline`, `symbol` and offset/limit), same scenarios, models and
limits:

| model | pass | median turns | median input tokens | cost (15 runs) |
| --- | --- | --- | --- | --- |
| coder | 15/15 (was 15/15) | 10 (was 8) | 70185 (was 44968) | $0.0611 (was $0.0532) |
| glm-flash | 15/15 (was 15/15) | 6 (was 5) | 29420 (was 33413) | $0.0283 (was $0.0434) |

Tool calls over the 30 A/B runs: read whole file 20, read with offset/limit 46,
read by symbol 3, outline 12, grep 36, glob 1.

Decision: the hint makes models use `outline` and `symbol` (0 to 12 and 0 to 3
calls), and it lowers glm-flash's input tokens and cost, but coder spends more
turns and more input tokens. D-036 merges a reading change only when input
tokens fall with an equal or better pass rate, so T137 is not merged; the branch
`t137-read-hint` stays on origin. With 5 runs per cell the difference is
indicative, not significant.

## Scenarios from real torno commits (T140, D-037)

Each one reverts a real fix, cut down to a small stdlib-only module with no
torno imports. `repo/` is the code before the fix, `solved/` after it, and the
hidden test comes from the commit's own test.

- `loop-detector` — T86 (86addff): three identical failing tool calls in a row
  end the Run with `ReasonLoopDetected`; the rest of that turn is skipped.
- `session-lock` — T24 (1c12481): a second `Open` of a session file fails with
  `ErrInUse` (flock, Unix only), without truncating the other writer's line.
- `context-length` — T41 (a807e6a): a 400 that says the request is over the
  model window is a new `KindContextLength`; 5xx and other 400s keep theirs.
- `stream-idle-timeout` — T25 (d1ff057): a header timeout and an idle timeout
  on a stream, both retryable; a context cancel is not an idle error.

## Exercism Go (T153, D-049)

Exercism Go (T153, D-049): `exercism-book-store`, `exercism-bowling`,
`exercism-dominoes`, `exercism-pig-latin`, `exercism-say`, `exercism-sublist`,
`exercism-transpose`, `exercism-two-bucket`,
`exercism-variable-length-quantity`, `exercism-wordy`; adapted from exercism/go
(commit 514d499, MIT, see [EXERCISM-NOTICE.md](../eval/tasks/EXERCISM-NOTICE.md))
after Aider's polyglot benchmark, baseline pending.

## Results 2026-12-06

All 10 scenarios (the 5 starter and the 5 T67 ones) per model:

| model | passes | cost |
| --- | --- | --- |
| coder | 10/10 | $0.025 |
| explorer | 10/10 | $0.036 |
| glm-flash | 10/10 | $0.029 |
| kimi-k2.5 | 9/10 | $0.246 |
| qwen3-coder-next | 7/10 | $0.048 |
| gemini-3.8-flash | 8/10 | $0.743 |

One gemini-3.8-flash failure was a hidden-test name collision, fixed by T93
(hidden test names are now prefixed with `TestHidden`). The scenarios no longer
separate the top three (coder, explorer, glm-flash): harder scenarios are
needed to choose between them.

## Running them

An eval always runs a `torno` built from the tree (D-037): the installed
binary may be older than the code being evaluated, and its flags and denial
texts would be wrong. Build it into a temporary directory and pass it with
`--torno`. `torno-eval` itself comes from `PATH`; `scripts/close-task.sh`
rebuilds it from the tree next to the installed `torno` after a merge.

```bash
bin=$(mktemp -d)/torno
go build -o "$bin" ./cmd/torno
torno-eval --torno "$bin" --models gemma-free,nemotron-free,coder --max-turns 30 --max-cost 1.00
```

See the Evaluation section of the [README](../README.md) for the flags and the
result format. `go test ./eval/tasks/...` runs the layout and fail/pass checks
from `make check`. While a run is going, `scripts/eval-status.sh -f LOG` summarises the log its stderr was redirected to every 10s: the runs finished and left, and per model the pass and fail counts and the cost.

`torno-eval compare --subset NAME` restricts a comparison to one target subset
of the scenarios: `turns` (the runs that ended out of turns with their own tests
green, H2 and the finish tool) and `edges` (the runs that missed an edge case
the prompt states, H1), both in `eval/tasks.Subsets` and taken from
`docs/ideas/pilot-failures.md` (T250).

## Turns after the first green check (T150)

`turns_after_green` is how many assistant messages a run spent after its work
was already verified: the harness reads the run's session file, finds the first
`bash` call whose command contains `make check` or `go test` and whose result is
green (not an error, and not a vacuous result: no test files, a test failure
whose exit status a pipe or `; true` masked, or a build or setup error), and
counts the assistant messages after that result. Results recorded before T165
used the looser rule of the first result that was not an error, so their
`turns_after_green` over-counts. A run that
never made such a call, or whose session file cannot be read, gets `-1`, so
"never checked" is not mistaken for "checked and stopped". The field is in every
JSONL row, next to `turns`, and is not a column of the summary table. The
baseline above has a median of 1 turn after green for both models, so the eval
scenarios show no over-verification; the waste seen in run-task tasks was
addressed by T149's preamble.

### A/B: tool descriptions v2 (T138)

Same scenarios, models and limits as the baseline, outline, read symbol and bash descriptions rewritten (no behaviour change). All 30 runs pass. Median input tokens: coder 79246 (was 44968), glm-flash 40782 (was 33413); sum over 15 runs: coder +1%, glm-flash -5%. Calls: read by symbol 4, outline 0, read whole file 18. Not merged (D-050); branch `t138-descriptions-v2`.

## Full re-eval (T142)

`torno v0.1.0 (b7febb8)` built from the tree, `--max-turns 40 --max-cost 0.30 --timeout 15m`: 27 scenarios x 6 models once, plus the 11 close calls (at least one model failed there in the first run) x 5 models twice more; kimi-k3 passed 27/27 and was not rerun. Total cost of the three files: $5.13.

| model | passed/runs | pass rate | median turns | median input tokens | total cost | cost per passed run |
| --- | --- | --- | --- | --- | --- | --- |
| glm-flash | 47/49 | 95.9% | 8 | 30287 | $0.2352 | $0.0050 |
| coder | 46/49 | 93.9% | 7 | 32352 | $0.3850 | $0.0084 |
| gemini-3-flash-preview | 44/49 | 89.8% | 13 | 41202 | $1.4390 | $0.0327 |
| explorer | 42/49 | 85.7% | 9 | 46343 | $0.7261 | $0.0173 |
| qwen3-coder-next | 36/49 | 73.5% | 11 | 44288 | $0.6702 | $0.0186 |
| kimi-k3 | 27/27 | 100% | 7 | 31243 | $1.6756 | $0.0621 |

The 11 close calls, passed/runs per model (kimi-k3 was not rerun):

| scenario | coder | explorer | glm-flash | kimi-k3 | qwen3-coder-next | gemini-3-flash-preview |
| --- | --- | --- | --- | --- | --- | --- |
| context-length | 3/3 | 3/3 | 3/3 | 1/1 | 2/3 | 3/3 |
| exercism-bowling | 1/3 | 2/3 | 3/3 | 1/1 | 3/3 | 3/3 |
| exercism-dominoes | 3/3 | 3/3 | 3/3 | 1/1 | 1/3 | 2/3 |
| exercism-say | 3/3 | 3/3 | 3/3 | 1/1 | 2/3 | 3/3 |
| exercism-two-bucket | 3/3 | 3/3 | 3/3 | 1/1 | 2/3 | 0/3 |
| exercism-variable-length-quantity | 3/3 | 1/3 | 3/3 | 1/1 | 3/3 | 3/3 |
| fix-off-by-one | 3/3 | 3/3 | 3/3 | 1/1 | 2/3 | 3/3 |
| large-models-search | 3/3 | 2/3 | 3/3 | 1/1 | 3/3 | 3/3 |
| loop-detector | 3/3 | 3/3 | 2/3 | 1/1 | 1/3 | 3/3 |
| session-lock | 3/3 | 2/3 | 3/3 | 1/1 | 1/3 | 3/3 |
| stream-idle-timeout | 2/3 | 1/3 | 2/3 | 1/1 | 0/3 | 2/3 |

- glm-flash has the lowest cost per passed run ($0.0050) and coder the second lowest ($0.0084); kimi-k3 is the most expensive per passed run ($0.0621, about 12x glm-flash) despite passing all 27 runs it ran.
- Among the models rerun three times, glm-flash (47/49) and coder (46/49) have the highest pass rates; kimi-k3 is the only one that never failed, but on a single run.
- qwen3-coder-next is the weakest model: 36/49 (73.5%), the highest median turns (11), and it fails most close calls (exercism-dominoes 1/3, loop-detector 1/3, session-lock 1/3, stream-idle-timeout 0/3).
- stream-idle-timeout is the only scenario no model solves reliably: the best is 2/3 (coder, glm-flash, gemini-3-flash-preview), explorer 1/3, qwen3-coder-next 0/3.
- gemini-3-flash-preview has the highest median turns (13) and the highest cost per passed run of the mid-priced models ($0.0327), yet still fails all three runs of exercism-two-bucket.

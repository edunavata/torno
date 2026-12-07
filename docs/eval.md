# Evaluation scenarios

`eval/tasks/` holds the scenarios `torno-eval` runs against a model. Each
scenario is a directory with:

- `repo/` — the starting files, copied to a temp directory before the run;
- `prompt.md` — the task given to the model;
- `verify.sh` — the hidden check, run after the model finishes;
- `solved/` — a reference solution with the same layout as `repo/`.

`verify.sh` writes its tests from a heredoc into the copy and runs them there,
so a model never sees them and cannot pass by writing weak tests of its own.
Every scenario ships `solved/`, which the harness tests run against the same
`verify.sh` to prove the scenario is solvable.

`eval/tasks/tasks_test.go` enforces this from `make check`:

- `TestScenariosWellFormed` checks the layout (a non-empty `prompt.md` and
  `verify.sh`, a non-empty `repo/` and `solved/`, and a `go.mod` in both for
  the Go scenarios) and that every directory under `eval/tasks/` is listed in
  `Names`.
- `TestScenariosUnsolvedFail` runs every `verify.sh` against a copy of `repo/`
  and fails if it passes, so each check actually tests its task.
- `TestScenariosSolvedPass` runs `verify.sh` against every `solved/` copy.

`solved/` is not optional: a missing copy fails the layout test and the
fail/pass tests, which never skip a scenario.

The scenarios are local-only: pure Go or bash, stdlib only, no network.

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

Pending: coder and glm-flash × 5 runs each (pass rate, median turns, input
tokens, `outline` and `symbol` calls, whole-file reads). The runs need the live
API and are made by Edu/Sonnet; T137 compares against this table.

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
from `make check`.

## Turns after the first green check (T150)

`turns_after_green` is how many assistant messages a run spent after its work
was already verified: the harness reads the run's session file, finds the first
`bash` call whose command contains `make check` or `go test` and whose result is
not an error, and counts the assistant messages after that result. A run that
never made such a call, or whose session file cannot be read, gets `-1`, so
"never checked" is not mistaken for "checked and stopped". The field is in every
JSONL row, next to `turns`, and is not a column of the summary table. The
baseline is pending: Edu runs the models with the live API and records the
numbers here (D-046).

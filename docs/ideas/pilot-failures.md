# Why the calibration pilot runs failed (T245)

Read-only study of the 28 failed runs of the calibration pilot. Input: the 28 rows of
`pilot-failures.tsv` and one session log per run (the logs total 12 MB and were read with
grep/tail only). Models: 23 runs of `glm-flash` (z-ai/glm-5.3-flash) and 5 runs of `coder`
(deepseek/deepseek-v4.1-flash). The hidden tests live in each `eval/tasks/dev/<scenario>/verify.sh`,
so they are the ground truth for the cause.

Cause codes: (a) misread a stated rule, (b) missed a stated edge case, (c) finished without
running the tests or ignored a red test, (d) out of turns while still progressing, (e) loop or
stuck, (f) torno or harness error, (g) prompt ambiguity (scenario bug). The scenario repos ship
no visible tests, so "running the tests" always means the model's own scratch tests; that makes
(c) rare by construction.

## Causes per run

| run | cause | evidence (failing hidden subtest or log fact) |
| --- | --- | --- |
| path-router glm r2 | a | `TestHiddenParams/one_param` params = `map[]`, want `map[id:42]`: `ServeHTTP` calls `h(w, r, Params{})` with a literal, discarding the captures the lookup filled |
| semver-range glm r1 | b | `TestHiddenParseRangeInvalid/01.2.3` returns no error; prompt lists `01.2.3` as invalid |
| toml-subset glm r2 | b | `TestHiddenErrors/array_of_tables_after_an_array`: `Parse("a = []\n[[a]]\n")` = no error; prompt: an array of tables below a value is an error |
| toml-subset coder r3 | d | `max turns reached (40)`; last turns diff the decoder against toml-test/tomllib, last tool result is a `value.go` diff |
| rate-limiter glm r3 | b | `TestHiddenWait/a_context_that_is_already_done` returns `<nil>`; prompt: a done ctx returns `ctx.Err()` as it is |
| path-router glm r3 | b | `TestHiddenDuplicateRegistration/in_one_call`: `Handle("/a", h, "GET", "GET")` = no error; prompt states it |
| semver-range coder r2 | a | `TestHiddenRangeContains/1.x.5_2.0.0` = true, want false; prompt: `1.x.5` means `>=1.0.0 <2.0.0` |
| toml-subset glm r3 | f | `torno_error: response truncated by max tokens` at turn 4, while writing the decoder |
| path-router glm r1 | b | same `in one call` duplicate-method case; the model only checked duplicates across calls |
| lru-ttl-cache coder r3 | a | verify panicked (nil deref) in `TestHiddenGetAndSet/an absent key`: `Len()` walks the order list, which only `Set` creates, so a fresh cache panics |
| retry-backoff glm r3 | a | `TestHiddenTemporaryErrorExhausted`: `errors.Is(err, ErrAttemptsExhausted)` false; the sentinel was re-worded instead of wrapped with `%w` |
| json-merge-patch glm r1 | b | `TestHiddenDiffTable/equal_objects_inside_arrays` = `{"a":[{"y":2,"x":1}]}`, want `{}`; array elements compared by bytes, not as values |
| cli-subcommands glm r3 | f | `torno_error: response truncated by max tokens` at turn 5 |
| cron-next glm r2 | d | `max turns reached (40)`; last turns write a randomised brute-force cross-check of `Next` |
| glob-match glm r2 | a | `undefined: Compile` at build: `Compile` was written into a subpackage `glob/glob` instead of the root package |
| rate-limiter glm r2 | b | `TestHiddenWait/an_interrupted_wait_gives_the_tokens_back`: `Allow()` a second later = false; the interrupted wait's tokens were never given back |
| toml-subset coder r1 | d | `max turns reached (40)`; the last turn polishes a `gofmt` comment after corpus diffing |
| unified-diff coder r2 | d | `max turns reached (40)`; the last turn builds a `/tmp/dd` differential harness and prints "all spec checks pass" |
| cron-next glm r3 | d | `max turns reached (40)`; last turns add another scratch brute-force cross-check |
| json-merge-patch glm r2 | b | same `equal_objects_inside_arrays` case |
| lru-ttl-cache glm r3 | g | `TestHiddenReplaced/an_expired_entry...`: evictions = `[{a 1 expired}]`, want `[{a 1 replaced}]`; model reported `ReasonExpired` for a `Set` that replaces an expired entry |
| rate-limiter glm r1 | b | `TestHiddenWait/a_context_that_is_already_done` (canceled and deadline) returns `<nil>` |
| cli-subcommands glm r2 | a | `TestHiddenFileDefault`: `add` with no `--file` = exit 1, `open : no such file`; `--file` defaulted to `""` instead of `todo.txt` |
| text-wrap glm r1 | b | `TestHiddenIndent`: `Wrap("ab cd", 2, {Indent:">> "})` = `">>ab cd"`, want `">>ab\n>>cd"`; a non-positive available width must start a line per word |
| lsm-merge-iter glm r2 | b | `TestHiddenSeekAnyTime`: after `Seek("c")` then `Seek("a")` keys = `["c"]`; `Seek` reused an exhausted position instead of starting again |
| retry-backoff glm r1 | b | `TestHiddenAttemptContext/no_deadline_and_no_timeout`: the attempt context was not canceled after the attempt returned |
| interval-set glm r2 | b | `TestHiddenAddCanonical/min_end_touching` = `[{0 4}]`, want `[{MinInt 4}]` (a merge through `MinInt` loses the interval); `Overlaps({2,2})` = true, want false; `Len` overflow |
| interval-set glm r1 | b | `TestHiddenLen/negative_half`: `Len([MinInt,0))` = `MinInt`, want `MaxInt`; the count wraps instead of clamping |

## Counts per model

| model | a | b | c | d | e | f | g | total |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| glm-flash | 4 | 14 | 0 | 2 | 0 | 2 | 1 | 23 |
| coder | 2 | 0 | 0 | 3 | 0 | 0 | 0 | 5 |
| both | 6 | 14 | 0 | 5 | 0 | 2 | 1 | 28 |

No run is a repeated-edit/tool-error loop (e), and no run stopped with a red visible test (c).

## Prompt ambiguity (g)

- lru-ttl-cache, `TestHiddenReplaced/an_expired_entry_that_Set_replaces_is_reported_as_replaced`
  (glm r3). The prompt says expired entries leave lazily "when their own key is touched: by
  `Get(k)`, by `Set(k, ...)` and by `Delete(k)`", and it defines `ReasonExpired` as "when a `Get`
  found the entry expired"; it never says which reason a `Set` reports for the entry it replaces
  when that entry is already expired. Reporting `ReasonExpired` is a defensible reading, and the
  hidden test demands exactly one `ReasonReplaced`. Fix: in the TTL section, state that a `Set`
  reports the expired entry it replaces with `ReasonReplaced` (a replacement is not an expiry),
  and only `Get` reports `ReasonExpired`.
- Borderline but judged determined, not (g): toml-subset's "below a value" rule (its examples only
  use a scalar; `a = []` is still a value) and json-merge-patch's array comparison (lines 100-104
  state set-wise object comparison explicitly).

## What this says about the two models (hypotheses to measure)

1. Hypothesis to measure — glm-flash loses on stated boundaries, coder loses on time. 14 of 23
   glm failures are (b): a stated edge case (done ctx, empty interval, `MinInt`, no-cancel of the
   attempt context, interrupted wait). 3 of 5 coder failures are (d) at the 40-turn cap while its
   own tests were green. A per-model turn budget or a "wrap up" nudge would not help glm; a
   boundary checklist derived from the prompt might.
2. Hypothesis to measure — glm's self-tests cover the happy path. It wrote scratch tests, saw them
   pass, and declared done, but the failing cases are exactly the ones the prompt calls out as
   examples and are absent from those tests (`01.2.3`, `1.x.5`, `Wait` with a done ctx). Asking the
   agent to turn the prompt's invalid/example lists into test cases before finishing could move
   several of the 14 (b) runs.
3. Hypothesis to measure — coder spends its turns on external oracles instead of the spec. Its
   scratch work compares against toml-test/tomllib, builds differential harnesses under `/tmp/dd`,
   and polishes `gofmt` comments at turn 40, after the stated subset is already implemented. The
   extra verification is welcome but expensive; a soft turn budget for self-verification, or a
   prompt line that names the spec as the only oracle, could buy back turns for the stated rules.
4. Hypothesis to measure — API shape errors are cheap to catch. Four glm failures are shape or
   default mistakes that a mechanical check sees: `Compile` in the wrong package, a `Params{}`
   literal instead of the filled map, `--file` defaulting to `""`, and the `Len`-before-`Set`
   panic. A post-run check that the exported symbols exist in the right package (and that a fresh
   zero value survives one call of every method) would catch at least three of them.
5. Hypothesis to measure — long single writes hit the output cap. Both (f) runs died on
   "response truncated by max tokens" at turns 4-5 while writing a whole file, before any test
   ran. A larger output cap, or steering the model to write files in pieces, should recover those
   runs.

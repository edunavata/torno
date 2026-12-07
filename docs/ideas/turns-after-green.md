# What the eval spends after the first green check (T159)

Measurement only, no change to torno. Item F5 of milestone F (docs/plan-friction.md):
before proposing a fix (an explicit submit/done tool, or the harness stopping at the first
green check) this measures where the turns and the money after green go.

Context: docs/ideas/polish-impact.md section 4 found that 1275 of 3926 eval turns (32.5%)
come after the first green `go test`/`make check`. That finding uses the loose rule below,
and the loose rule counts as green a result that proves nothing, so it over-states the work
done after a verified state.

## Two green rules

- **loose** — the rule of `internal/eval/green.go` and of polish-impact.md section 4: the
  first `make check`/`go test` call whose tool result is not an error (`is_error` false).
- **strict** — the rule of this doc: not an error **and** the output contains neither a
  vacuous pass nor a masked failure:
  - vacuous pass: `no test files`. The Exercism repos ship no visible tests, so `go test`
    on the stub passes without running a single test.
  - masked failure: `--- FAIL`, `FAIL\t`, a build error line (`# ` followed by a package
    path at line start), `cannot find package`, `[setup failed]`, `[build failed]`. These
    come from commands whose exit status the model hid behind a pipe (`... | tail -30`) or
    `; true`, so the tool result is not an error even though the tests or the build failed.

Every table below uses the strict rule; one comparison table in section 1 shows both. The
kinds of the vacuous greens partition them: a run with no tests at all wins over a build
error, which wins over a test failure (a failed build is reported as
`FAIL\t<pkg> [build failed]`).

**`internal/eval/green.go` uses the loose rule.** `greenResult` returns the first tool result
whose `IsError` is false and never looks at the output, so `turns_after_green` (the
`TurnsAfterGreen` field of the JSON report) over-counts on the scenarios without visible
tests: 107 of the 253 loose first greens are `go test` printing "no test files" and 31 more
hide a failure or a build error. The code is left unchanged; this doc measures both rules.

## How to rerun

From the repository root:

```
python3 -I docs/ideas/logstats/aftergreen.py
```

The script only reads; it does not touch the sessions nor the checkout. It reuses
`impact.py` for the period (`period`), the source (`source`), the snapshot (`SNAPSHOT`) and
the statistics (`near_rank`, `pct`, `green_after`), and `load.py` for the session loading.
Data: every session file under `~/.local/state/torno/sessions/<dir>/<id>.jsonl` whose first
record (the `meta` record) is before the snapshot 2026-12-07T19:40:00Z.

- Period AFTER only: first record from 2026-12-07T17:23:49Z (T129 merged).
- Source eval only: directory `-tmp-torno-eval-*`.
- Records written after the snapshot are ignored, so the numbers are reproducible from the
  same log directory.
- First green: both rules above, over the same first `make check`/`go test` calls. The
  script runs the loose rule next to `impact.green_after` and reports 0 mismatches (line
  "green/usage rule mismatches" below).
- Turns are assistant messages; "turns after green" counts them after the first green tool
  result under the rule in use. A turn is one model call.
- Cost: the `cost_usd` field of the usage records (`{"v":1,"type":"usage",...}`), one per
  model call, with `turn` the 1-based position of that call in the Run (a summarization call
  bills to the turn whose request it precedes). The cost after green is the sum of the
  records whose `turn` is greater than the green turn; the same model is used for the whole
  session, so no cost is attributed away.
- Scenario: the session's first user message matched against `eval/tasks/*/prompt.md`,
  exact or, failing that, prefix/suffix on texts of at least 200 characters. An ambiguous
  or missing match is counted as unmatched.
- Model: the `model` field of the `meta` record.

One caveat, only about the context figure quoted above: the log directory has grown since
T155 wrote polish-impact.md. `impact.py` now reports the same AFTER eval row as this script
for the loose rule (359 sessions, 253 green, 1296 turns after green of 3979), while the doc
recorded 356/251/1275/3926 for the same snapshot, because sessions born before the snapshot
keep appearing in the directory. The rule and the share are stable (32.6% now, 32.5% then).

## 1. Sessions

- snapshot 2026-12-07T19:40:00, AFTER eval sessions: 359
- matched to a scenario: 359, unmatched: 0
- reached green (strict): 176 (49.0%)
- turns after green (strict): 631 of 3979 (15.9%), median 2, p90 9
- cost after green (strict): $0.9402 of $5.2277 (18.0%)
- green/usage rule mismatches (loose vs impact.green_after): 0
- first greens that are vacuous: 138 of 253 loose greens

### Loose versus strict, totals

| rule | reached green | turns after green (sum) | turns after green (% of turns) | median | p90 | cost after green ($) | cost after green (% of total) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| loose (internal/eval/green.go) | 253 (70.5%) | 1296 | 32.6 | 2 | 14 | 1.7938 | 34.3 |
| strict (this doc) | 176 (49.0%) | 631 | 15.9 | 2 | 9 | 0.9402 | 18.0 |

### Vacuous first greens (loose rule)

| kind | sessions |
| --- | ---: |
| no test files | 107 |
| masked FAIL | 26 |
| build error | 5 |
| total | 138 |

Of the 253 loose greens, 115 are already strict at that same result and 138 are vacuous; 61
of the 138 reach a real green at a later check, which is why the strict total is 176.

## 2. Per scenario

### Turns and cost after green per scenario
| scenario | sessions | reached green | turns after green (sum) | median | p90 | cost after green ($) | total cost ($) | cost after green (% of total) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| stream-idle-timeout | 14 | 10 | 99 | 7 | 16 | 0.1393 | 0.5963 | 23.4 |
| session-lock | 15 | 13 | 71 | 3 | 16 | 0.1690 | 0.4288 | 39.4 |
| exercism-dominoes | 16 | 11 | 58 | 3 | 12 | 0.0786 | 0.3409 | 23.0 |
| exercism-bowling | 16 | 11 | 51 | 5 | 9 | 0.0692 | 0.4400 | 15.7 |
| exercism-two-bucket | 16 | 6 | 50 | 3 | 18 | 0.0542 | 0.5438 | 10.0 |
| flag-parser | 6 | 4 | 31 | 6 | 18 | 0.0520 | 0.1601 | 32.5 |
| large-verify-reason | 36 | 15 | 29 | 2 | 3 | 0.0116 | 0.2123 | 5.5 |
| exercism-variable-length-quantity | 16 | 13 | 27 | 2 | 3 | 0.0429 | 0.1727 | 24.8 |
| loop-detector | 16 | 11 | 25 | 2 | 4 | 0.0255 | 0.2259 | 11.3 |
| exercism-say | 16 | 12 | 19 | 1 | 3 | 0.0208 | 0.1248 | 16.6 |
| fix-off-by-one | 16 | 9 | 19 | 2 | 4 | 0.0157 | 0.0778 | 20.2 |
| large-models-search | 46 | 4 | 19 | 2 | 13 | 0.0507 | 0.6349 | 8.0 |
| exercism-transpose | 6 | 3 | 18 | 7 | 10 | 0.0759 | 0.1775 | 42.7 |
| exercism-wordy | 6 | 5 | 18 | 2 | 9 | 0.0151 | 0.0440 | 34.3 |
| dedupe-slice | 6 | 4 | 16 | 1 | 11 | 0.0100 | 0.0701 | 14.3 |
| context-length | 16 | 7 | 13 | 2 | 3 | 0.0216 | 0.1646 | 13.1 |
| heartbeat-race | 6 | 5 | 13 | 2 | 6 | 0.0160 | 0.0561 | 28.6 |
| wrap-errors | 6 | 5 | 12 | 3 | 4 | 0.0114 | 0.0650 | 17.5 |
| large-eval-shorten | 36 | 7 | 10 | 1 | 4 | 0.0085 | 0.0830 | 10.2 |
| implement-clamp | 6 | 5 | 7 | 1 | 3 | 0.0091 | 0.0552 | 16.5 |
| provider-json | 6 | 5 | 7 | 1 | 3 | 0.0106 | 0.0572 | 18.5 |
| exercism-book-store | 6 | 3 | 6 | 2 | 3 | 0.0131 | 0.1275 | 10.2 |
| exercism-pig-latin | 6 | 3 | 5 | 1 | 3 | 0.0069 | 0.0718 | 9.6 |
| exercism-sublist | 6 | 4 | 5 | 1 | 2 | 0.0068 | 0.0451 | 15.0 |
| exit-codes | 6 | 1 | 3 | 3 | 3 | 0.0058 | 0.1333 | 4.4 |
| multi-file-rename | 6 | 0 | 0 | - | - | 0.0000 | 0.0689 | 0.0 |
| stdin-prompt | 6 | 0 | 0 | - | - | 0.0000 | 0.0501 | 0.0 |

## 3. Per model

### Turns and cost after green per model
| model | sessions | reached green | turns after green (sum) | median | p90 | cost after green ($) | total cost ($) | cost after green (% of total) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| deepseek/deepseek-v4.1-flash | 94 | 54 | 156 | 2 | 7 | 0.1209 | 0.5526 | 21.9 |
| google/gemini-3-flash-preview | 49 | 37 | 147 | 3 | 8 | 0.2794 | 1.4390 | 19.4 |
| minimax/minimax-m3.1-flash | 47 | 19 | 110 | 2 | 25 | 0.1433 | 0.6403 | 22.4 |
| z-ai/glm-5.3-flash | 94 | 37 | 108 | 1 | 13 | 0.0654 | 0.3516 | 18.6 |
| qwen/qwen3-coder-next | 48 | 11 | 77 | 3 | 18 | 0.0896 | 0.5686 | 15.8 |
| moonshotai/kimi-k3 | 27 | 18 | 33 | 1 | 6 | 0.2417 | 1.6756 | 14.4 |

## 4. Totals over all eval

| sessions | reached green | turns after green (sum) | median | p90 | total turns | turns after green (% of turns) | cost after green ($) | total cost ($) | cost after green (% of total) |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 359 | 176 | 631 | 2 | 9 | 3979 | 15.9 | 0.9402 | 5.2277 | 18.0 |

## 5. What the turns after green do

First green command: 0 sessions `make check`, 176 sessions `go test` (a command can hold
both).

Tool calls after green:

| tool | calls after green | sessions |
| --- | ---: | ---: |
| bash | 291 | 106 |
| read | 70 | 58 |
| edit | 68 | 24 |
| write | 36 | 19 |
| finish | 1 | 1 |

| after green | sessions |
| --- | ---: |
| reached green | 176 |
| re-ran make check / go test | 43 |
| of those, last check red | 1 |
| edited or wrote | 34 |
| of those, re-ran the check | 30 |
| of those, last check red | 1 |
| wrote a file with bash (sed -i, heredoc or tee, heuristic) | 23 |
| last check red (any session) | 1 |

"Last check red" is the last finished `make check`/`go test` call of the session reporting
`is_error`; a session that never runs a check after green keeps its green one, so it counts
as green.

Sessions whose last check is red:

| session | scenario | model | turns after green | edited or wrote after green |
| --- | --- | --- | ---: | --- |
| `ba0eb4be` | exercism-dominoes | qwen/qwen3-coder-next | 19 | yes |

## 6. Excerpts

The five sessions with the most turns after green; tool names and the one input field that
is not file contents, first ten calls each.

- `6f45e641` stream-idle-timeout / minimax/minimax-m3.1-flash: 28 turns after green
  - T13 edit: /tmp/torno-eval-3959074404/stream.go
  - T14 edit: /tmp/torno-eval-3959074404/stream.go
  - T15 edit: /tmp/torno-eval-3959074404/stream.go
  - T16 bash: cd /tmp/torno-eval-3959074404 && gofmt -l . && go build ./... && go vet ./... && go test -race -coun
  - T17 read: /tmp/torno-eval-3959074404/stream.go
  - T18 edit: /tmp/torno-eval-3959074404/stream.go
  - T19 edit: /tmp/torno-eval-3959074404/stream.go
  - T20 edit: /tmp/torno-eval-3959074404/stream.go
  - T21 edit: /tmp/torno-eval-3959074404/stream.go
  - T22 edit: /tmp/torno-eval-3959074404/stream.go
  - ... (+18 more calls)
- `00dd1ec9` session-lock / minimax/minimax-m3.1-flash: 25 turns after green
  - T16 bash: cd /tmp/torno-eval-1994203241 && for os in aix solaris illumos js plan9 wasip1 freebsd openbsd netbs
  - T17 bash: cd /tmp/torno-eval-1994203241 && grep -rn "func Flock" $(go env GOROOT)/src/syscall/*solaris* 2>/dev
  - T18 bash: grep -rn "func Flock" -A 12 /home/edu/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.0.linux-amd64/sr
  - T19 write: /tmp/torno-eval-1994203241/lock.go
  - T20 read: /tmp/torno-eval-1994203241/session.go
  - T21 write: /tmp/torno-eval-1994203241/session_lock_test.go
  - T22 read: /tmp/torno-eval-1994203241/session_lock_test.go
  - T23 write: /tmp/torno-eval-1994203241/session_lock_test.go
  - T24 bash: cd /tmp/torno-eval-1994203241 && gofmt -l . && go vet ./... && go test ./... 2>&1 | tail -20
  - T25 bash: cd /tmp/torno-eval-1994203241 && for os in linux darwin windows freebsd openbsd netbsd dragonfly sol
  - ... (+16 more calls)
- `ba0eb4be` exercism-dominoes / qwen/qwen3-coder-next: 19 turns after green
  - T22 bash: cd /tmp/torno-eval-687246385 && cat > debug_test.go << 'EOF'
  - T23 bash: cd /tmp/torno-eval-687246385 && cat > debug_test.go << 'EOF'
  - T24 bash: cd /tmp/torno-eval-687246385 && cat > debug2.go << 'EOF'
  - T25 edit: /tmp/torno-eval-687246385/dominoes_test.go
  - T26 bash: cd /tmp/torno-eval-687246385 && go test -v 2>&1
  - T27 bash: cd /tmp/torno-eval-687246385 && rm debug2.go debug_test.go && go test -v 2>&1
  - T28 bash: cd /tmp/torno-eval-687246385 && go test -v -run "TestMakeChain/simple_chain" 2>&1
  - T29 bash: cd /tmp/torno-eval-687246385 && cat > test_simple.go << 'EOF'
  - T30 bash: cd /tmp/torno-eval-687246385 && mkdir -p cmd && cat > cmd/test_simple.go << 'EOF'
  - T31 bash: cd /tmp/torno-eval-687246385 && rm test_simple.go && mkdir -p /tmp/cmd && cat > /tmp/cmd/test_simple
  - ... (+9 more calls)
- `284d2608` flag-parser / qwen/qwen3-coder-next: 18 turns after green
  - T12 edit: /tmp/torno-eval-115621240/cli_test.go
  - T13 bash: cd /tmp/torno-eval-115621240 && go test -v ./...
  - T14 edit: /tmp/torno-eval-115621240/cli.go
  - T15 bash: cd /tmp/torno-eval-115621240 && go test -v ./...
  - T16 read: /tmp/torno-eval-115621240/cli.go
  - T17 edit: /tmp/torno-eval-115621240/cli.go
  - T18 bash: cd /tmp/torno-eval-115621240 && go test -v ./...
  - T19 edit: /tmp/torno-eval-115621240/cli.go
  - T20 edit: /tmp/torno-eval-115621240/cli.go
  - T21 bash: cd /tmp/torno-eval-115621240 && go test -v ./...
  - ... (+7 more calls)
- `b4a8355c` exercism-two-bucket / z-ai/glm-5.3-flash: 18 turns after green
  - T10 bash: cd /tmp/torno-eval-3798829787 && cat > trace2_test.go <<'EOF'
  - T11 bash: cd /tmp/torno-eval-3798829787 && sed -i '/act := /d' trace2_test.go && go test -run Trace2 -v ./... 
  - T12 bash: cd /tmp/torno-eval-3798829787 && cat > trace2_test.go <<'EOF'
  - T13 write: /tmp/torno-eval-3798829787/two_bucket.go
  - T14 bash: cd /tmp/torno-eval-3798829787 && cat > two_bucket_extra_test.go <<'EOF'
  - T15 edit: /tmp/torno-eval-3798829787/two_bucket.go
  - T16 bash: cd /tmp/torno-eval-3798829787 && cat > two_bucket_extra_test.go <<'EOF'
  - T17 edit: /tmp/torno-eval-3798829787/two_bucket.go
  - T18 bash: cd /tmp/torno-eval-3798829787 && cat > two_bucket_extra_test.go <<'EOF'
  - T19 bash: cd /tmp/torno-eval-3798829787 && cat > t3_test.go <<'EOF'
  - ... (+7 more calls)

## Findings

- 359 AFTER eval sessions. Strict: 176 (49.0%) reach a green that proves something, and 631
  of 3979 turns (15.9%) and $0.9402 of $5.2277 (18.0%) come after it. Loose: 253 (70.5%),
  1296 turns (32.6%), $1.7938 (34.3%). The loose rule roughly doubles both shares because it
  starts the clock at a result that proved nothing.
- Of the 253 loose greens, 138 are vacuous: 107 `go test` printing "no test files" (the
  Exercism repos ship no visible tests, so the stub passes), 26 a `--- FAIL`/`FAIL\t` hidden
  behind a pipe or `; true`, 5 a build error. 61 of those 138 reach a real green later, so
  the strict total is 176 and not 115.
- 77 sessions with a loose green never reach a real one, and 183 of the 359 sessions never
  run a check that proves anything. The cost after green is not the whole story of a
  session: over half of the eval never gets to a meaningful green at all.
- The cost after a real green is still concentrated, and still in the same places:
  stream-idle-timeout 99 turns, session-lock 71, exercism-dominoes 58, exercism-bowling 51,
  exercism-two-bucket 50, flag-parser 31: the top six hold 360 of the 631 turns (57%).
- The larger share of a scenario's bill: exercism-transpose 42.7%, session-lock 39.4%,
  exercism-wordy 34.3%, flag-parser 32.5%, heartbeat-race 28.6%,
  exercism-variable-length-quantity 24.8%.
- Per model the strict share is flat, 14.4% to 22.4% (minimax-m3.1-flash 22.4,
  deepseek-v4.1-flash 21.9, gemini-3-flash-preview 19.4, glm-5.3-flash 18.6,
  qwen3-coder-next 15.8, kimi-k3 14.4). The 18.8-45.4% spread of the loose rule was mostly
  the vacuous greens: the models that pass `go test` on an empty test suite early look like
  they spend the most after green.
- After a real green the calls are 466, mostly bash (291, in 106 sessions), then read 70,
  edit 68 and write 36: the agent keeps extending its own tests and re-running them.
- 43 of 176 sessions re-run the check after green; 34 edit or write and 30 of those re-run
  the check, so the after-green loop is still an edit-and-test loop, and 23 sessions write
  files with bash (heredoc, sed -i or tee) that the edit/write counts do not see.
- Only 1 of the 176 strict greens (0.6%) ends red, and it is one of the 34 that edit or
  write: the turns after a real green finish work the green did not cover (the agent writes
  or extends its own tests and keeps them passing) rather than break a working solution.
  No recommendation here (the lead writes it).

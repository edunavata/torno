# T158: is the stream-idle-timeout scenario ambiguous?

Scenario: `eval/tasks/stream-idle-timeout/` (prompt.md, verify.sh, repo/, solved/).
Verdict and the session evidence follow the requirement table.

## 1. What the hidden check requires

The hidden test is the heredoc inside `verify.sh` (there is no separate
`hidden_test.go` in the scenario dir; the `testFuncDecl` regex in
`eval/tasks/hidden_test.go` only requires that verify writes a `func TestHidden*`).
It is four tests plus a goroutine-settle helper, run as `go test -race ./...`.

| # | requirement (as checked) | stated in prompt.md? |
| --- | --- | --- |
| R1 | `c.IdleTimeout = 50ms`, server sends one chunk then stalls: the second `Stream.Next()` returns an error | stated |
| R2 | that error is a `*Error` findable with `errors.As` and `Retryable == true` | stated |
| R3 | its `Error()` text contains `idle` | stated |
| R4 | `c.HeaderTimeout = 50ms`, server never sends headers: `Client.Stream` returns a `*Error` with `Retryable == true` | stated |
| R5 | header timeout fires in about 50ms (test allows < 2s) | stated |
| R6 | header timeout is not reported as a context error when the caller ctx is still live (the test ctx has its own 5s deadline) | stated, by the two bullets together: headers late => retryable `*Error`, caller cancel => context error. The trap is only an implementation one (checking the derived ctx's `Err()` instead of the caller's) |
| R7 | cancel while `Next` blocks: `errors.Is(err, context.Canceled)`, not `*Error` (`errors.As` false), no `idle` in the text | stated |
| R8 | a stream sending 6 chunks 40ms apart with `IdleTimeout = 120ms` (and `HeaderTimeout = 120ms`) delivers all 6, then `io.EOF` | behaviour stated; the 3x margins are not |
| R9 | after that stream, `Next` returns exactly `io.EOF` (`err != io.EOF` identity), both for `data: [DONE]` and for the server closing | not stated in prompt; stated by the `Next` doc comment in `repo/stream.go` |
| R10 | after `s.Close()` and `srv.Close()`, `runtime.NumGoroutine() <= base` within 2s (100 x 20ms) | stated in prose ("no goroutine is left running once the stream is closed and the server is gone"); the exact-count measurement is not |
| R11 | `s.Close()` is safe after an idle error (already closed body) and must not hang | implied by the lifecycle |
| R12 | `HeaderTimeout` zero = 60s, `IdleTimeout` zero = 90s | stated but **never checked** (would take a minute; the tests always set both fields) |
| R13 | exported API unchanged: `New`, `Client`, `Error{Retryable, Err}`, `Stream.Next`, `Stream.Close`, package `stream` | stated |

Notes on R6 and R9, the two places where the test is more precise than the prompt:

- R6: a straightforward fix wraps the *caller's* ctx with `context.WithTimeout`,
  so `http.Do` fails with `context.DeadlineExceeded`; the repo code then sees
  `ctx.Err() != nil` and returns the plain wrapped error, not a `*Error`, and
  R4 fails. This is the "own child context" trap, and it is also what R7
  rewards (a child context for the header alone keeps cancel reporting clean).
- R9: any refactor that wraps the scanner error in `&Error` unconditionally,
  or wraps EOF, fails on identity. The prompt says nothing about EOF; only the
  starting comment does.

## 2. Sessions (v0.1.0 eval, stream-idle-timeout)

Provenance: 16 sessions have prompt.md as first user message, all under
`~/.local/state/torno/sessions/-tmp-torno-eval-*/`: 3 each for
`deepseek/deepseek-v4.1-flash` (alias coder), `minimax/minimax-m3.1-flash`
(explorer), `z-ai/glm-5.3-flash` (glm-flash),
`google/gemini-3-flash-preview` and `qwen/qwen3-coder-next`, plus 1
`moonshotai/kimi-k3` — the 16 runs of the close-calls table. The session log
has no verify output (verify.sh runs after the session ends) and the eval
report files are not in the tree, so per-run pass/fail is not recoverable;
the table lists the 8 newest, one row per run.

| dir | model | turns / end | go test in its own module | final code vs solved/ |
| --- | --- | --- | --- | --- |
| 3067704299 | explorer | 40 / max_turns | yes, its own suite green | background reader goroutine feeding a channel; per-`Next` `time.Timer`, sticky error; header timeout via child ctx + `AfterFunc`. Solved/ wraps the body instead, no reader goroutine |
| 1083447496 | qwen3-coder-next | 40 / max_turns | never (only `go build`) | `context.WithTimeout(ctx, …)` for the header, `readWrapper` + an `idleMonitor` ticker goroutine (`IdleTimeout/10`). 40 turns of edits, no test run: unfinished |
| 3563256157 | coder | 18 / stop | yes, green | own child ctx + `AfterFunc` header timer with a `fired` channel; goroutine reader + timers. Same shape as solved/ but one extra goroutine per stream |
| 3343598607 | glm-flash | 15 / stop | no (`go vet`/`go build` in the module, a scratch module elsewhere) | `AfterFunc` header cancel on a child ctx; `idleReader` with a pump goroutine and a results channel. `idle` and header messages correct on inspection |
| 3897715850 | gemini-3-flash-preview | 19 / stop | ad hoc `go test -v stream_test.go stream.go` (one build failure, then ok) | `AfterFunc` header cancel, `AfterFunc` idle timer on a derived ctx; `Next` maps the derived ctx to `&Error{Retryable: true, "idle timeout"}` and checks the caller ctx first |
| 1500198236 | qwen3-coder-next | 34 / stop | never (only `go build`) | `context.WithTimeout(ctx, …)` for the header; `timeoutReader.Read` uses `time.After(idle)` and returns a plain `"idle timeout"` error. No test run at all |
| 108560768 | coder | 20 / length | yes, plus its own `verify` package | `AfterFunc` header timer, goroutine reader with an idle timer; same family as 3563256157. Ended by the output-length limit mid-work |
| 2341192329 | glm-flash | 29 / stop | yes (a 30s FAIL, then green) | `context.WithCancelCause` + `cancel(errHeaderTimeout)`; `idleBody` wrapper cancelled with `errIdleTimeout` by watchdogs. Closest to solved/ |

Observations that matter for the verdict:

- No inspected run produced a red final test run, but two qwen runs and one
  glm run never ran a test in the module they were editing; the two qwen runs
  are the two 40/34-turn runs that spend their budget rewriting the same
  helper. qwen3-coder-next is the model with 0/3 here and the highest median
  turns overall.
- The two "stuck" runs (3067704299, 1083447496) hit `--max-turns 40`; both were
  still editing `stream.go`, so the code the eval verified is not the code
  they considered final. That is a budget/model effect, not scenario
  ambiguity.
- Every inspected run got the two stated essentials right (a retryable `*Error`
  with `idle` for silence, a retryable `*Error` for late headers). The
  differences from solved/ are structural (goroutine reader vs body wrapper),
  which is exactly what R10's `NumGoroutine` check and R9's EOF identity probe.

## 3. Timing sensitivity of the hidden check

| check | margin | risk |
| --- | --- | --- |
| idle test: `IdleTimeout = 50ms`, `Next` must fail | caller ctx 5s, no lower bound on the error time | none |
| header test: `HeaderTimeout = 50ms`, assert `< 2s` | 40x | none |
| keeps-sending test: 6 chunks 40ms apart, `IdleTimeout = 120ms` | 3x per gap | the only real one: under a loaded machine (`torno-eval -j` runs several `go test -race` at once) a 40ms server sleep can stretch past 120ms and fail a correct solution |
| `hiddenSettle`: 100 x 20ms = 2s for goroutines to fall back to `base` | `base` is sampled before the server exists; `srv.Close()` already waits for the handler (`s.wg.Wait()`) | none for a solution that closes the body/connection; it fails only solutions that keep a goroutine or a timer alive after `Close` |
| `srv.Close()` with the stalling handler (`<-r.Context().Done()`) | waits on the handler; `httptest` only force-closes idle/new conns | a solution that never closes the body makes the test hang instead of fail, but no correct solution does |

No `time.Sleep` is used to assert a lower bound, no test depends on wall-clock
ordering, and `-race` only adds scheduling jitter. So the hidden check is not
flaky in the "fails a correct solution" sense, with the single 3x margin above.

## 4. Verdict

(b) model limit. The scenario is not ambiguous: every requirement the hidden
check asserts is either stated in prompt.md or already in the repo it edits
(`Next`'s doc comment promises `io.EOF`; the `Client` fields' comments promise
60s/90s defaults). The two under-specified points are only traps for careless
implementations: R6 (do not report the header timeout as the caller's context
error — both prompt bullets together already force this) and R9 (`io.EOF` by
identity, which any solution that does not touch the existing `Next` tail
keeps for free).

What the failing runs get wrong: they attack the problem with an extra
goroutine per stream (reader pump, idle monitor, watchdog) and then have to
prove that it dies on every path; several never ran a test in the module they
were editing, and the weakest model (qwen3-coder-next, 0/3) burned 34-40 turns
rewriting the same wrapper without ever running `go test`, so it was verified
mid-refactor. The rest of the spread (2/3 for the three strong models, 1/3 for
explorer) is consistent with a goroutine-lifecycle detail (R10) or an EOF
identity slip, not with a missing requirement.

Minimal optional hardening (not required to call this fair):

- prompt.md, one sentence: "The header timeout is still a retryable `*Error`
  when the caller's context is alive; only the caller's own cancellation is
  reported as a context error." This removes the R6 trap explicitly.
- verify.sh, keeps-sending test: `IdleTimeout = 200ms` (5x the 40ms gap)
  removes the only load-sensitive margin without changing what is tested.
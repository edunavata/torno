# Plan: friction (milestone F)

Written 2026-12-07 by torno-lead after v0.1.0 (HEAD a2b9480). Input for the specs: each task below becomes one spec, one branch and one commit. Evidence: docs/ideas/polish-impact.md (T155) and the v0.1.0 eval in docs/eval.md (T142). Decisions are in docs/decisions.md.

Goal: remove the tool friction cheap models still hit after core-polish (denied scratch writes, failed edits, read-before-write round trips), close the seccomp gap before network-enabled bash, and decide how to stop turns spent after the first green check.

## 1. Baselines (AFTER period of polish-impact.md, snapshot 2026-12-07T19:40Z)

Eval: 356 sessions, 3926 model calls, 4011 tool calls. Run-task: 13 sessions, 562 tool calls.

| metric | eval | run-task | task |
| --- | ---: | ---: | --- |
| denied tool calls, per 100 tool calls | 24 (0.60) | 0 (0.00) | F1 |
| of which write outside the working directory (`/tmp` scratch) | 21 | 0 | F1 |
| bash errors from a vanished `/tmp` path (`cd: No such file` 12, `cp: cannot stat` 8) | 20 | – | F1 |
| non-denial tool errors, per 100 tool calls | 341 (8.50) | 18 (3.20) | all |
| edit `old_string not found`, per 100 tool calls | 40 (1.00) | 1 (0.18) | F2 |
| read-before-write (write 18, edit 15), per 100 tool calls | 33 (0.82) | 5 (0.89) | F3 |
| sessions reaching a green check | 251 of 356 (70.5%) | – | F5 |
| turns after the first green check: share, median, p90 | 32.5%, 2, 13 | – | F5 |
| stream-idle-timeout, best model | 2/3 | – | F6 |

Correction to polish-impact.md: its normalisation maps the eval working directory (`/tmp/torno-eval-*`) to `<tmp>`. The 40 `old_string not found` and 33 read-before-write errors are on files inside the eval working directory, not on `/tmp` scratch files. F2 and F3 therefore stand on their own and are not side effects of F1. T163 fixes the sentence.

Why `/tmp` fails today: write and edit run in torno's process on the host, outside bwrap; sandboxed bash gets a private tmpfs on `/tmp` for each command. A file the model writes to `/tmp` with write would land on the host and bash would not see it, and a file bash writes to `/tmp` is gone at the next bash call (the 20 vanished-path errors).

## 2. Tasks

Executor: torno = `scripts/run-task.sh --model coder` on torno-stable; Sonnet = torno-implementer. Risk: N0 docs or measurement, N1 behaviour, N2 security.

| id | item | title | risk | executor | after |
| --- | --- | --- | --- | --- | --- |
| T156 | F2 | edit: on `old_string not found`, return the closest lines and say if `new_string` is already present | N1 | torno | – |
| T157 | F3 | read-before-write error carries the file content and marks it read | N1 | torno | – |
| T158 | F6 | study: is stream-idle-timeout ambiguous? verdict in docs/ideas | N0 | torno | – |
| T159 | F5 | measure turns and cost after the first green check, per scenario and model | N0 | torno | – |
| T160 | F1 | scratch `/tmp`, option chosen by Edu | N2 | Sonnet | T156, T157, Edu |
| T120 | F4 | shell: seccomp filter inside bwrap (D-031) | N2 | Sonnet | T160 |
| T161 | F6 | fix the scenario, only if T158 finds it ambiguous | N0 | torno | T158 |
| T162 | – | re-eval of the affected scenarios (paid, Edu's OK first) | N0 | lead | wave 2 |
| T163 | – | polish-impact.md: before and after, plus the `<tmp>` correction | N0 | torno | T162 |
| T164 | – | CHANGELOG for v0.2.0 if the CLI contract stays compatible (D-033); Edu tags (D-041) | N1 | torno | T163 |

F5's fix is not a task yet: T159 brings numbers, the lead brings Edu a proposal (explicit `submit` tool as in SWE-agent, or the harness stops as in Agentless and mini-swe-agent), and Edu decides.

### T156 edit: closest match on failure (F2)
- Paths: `internal/tool/builtin/edit.go`, a new similarity file in the same package, tests.
- On `old_string not found`: return up to the best matching window of lines from the file (ratio as Python's SequenceMatcher, threshold 0.6, about 5 lines of context, line numbers included). If `new_string` already occurs in the file, say so.
- Tolerant match: accept a match that differs only in trailing whitespace or indentation, only if it is unique; the applied text keeps the file's own whitespace for the untouched lines. No other fuzzy match is ever applied.
- Stdlib only. Output bounded (same truncation as other tool results).
- Done when: table tests for found/not found/near miss/already applied/ambiguous tolerant match/no candidate over 0.6.

### T157 read-before-write with content (F3)
- Paths: `internal/tool/builtin/filestate.go` and its callers in write and edit only if needed, tests.
- The error includes the current content, bounded by the read tool's limit (head of the file plus a note saying how to read the rest), and records the file as read with the hash of the bytes shown. Edit and write after that error succeed without a read call. A file larger than the limit is marked read only for what was shown, exactly as a partial read is today.
- Done when: tests for small file, large file, file changed between error and retry (the changed-on-disk check still fires).

### T158 study: stream-idle-timeout (F6)
- Paths: `docs/ideas/stream-idle-timeout.md` only. Read: the scenario dir and the v0.1.0 eval result files of that scenario.
- Compare `prompt.md` with `hidden_test.go`: does the hidden test check anything the prompt does not state (names, timeouts, error text)? Classify each failing run's cause from the verify output.
- Verdict: ambiguous (list the exact fixes for T161) or a model limit.

### T159 measure: turns after the first green check (F5)
- Paths: `docs/ideas/logstats/` (new script or an option of impact.py), `docs/ideas/turns-after-green.md`.
- Per scenario and model over the AFTER eval sessions: sessions, reached green, turns after green (median, p90, sum), cost after green (from usage records) and its share of total cost; what the turns after green do (tool mix, how many re-run the checks, how many edit after green and turn it red).
- Done when: the tables are in the doc and the script reruns from the same snapshot.

### T160 scratch `/tmp` (F1)
- Blocked on Edu's choice of semantics. Spec written after the choice; Sonnet implements; the lead reviews the security part himself.

### T120 seccomp (F4)
- First step, before code: does `make check`, `go test` or git need AF_UNIX inside the sandbox? If yes, stop and the lead decides.
- BPF generated in Go (stdlib, no libseccomp), passed with `bwrap --seccomp <fd>`, `PR_SET_NO_NEW_PRIVS`. Deny `socket(AF_UNIX)` with EPERM, io_uring setup, `unshare`/`clone` with namespace flags, `setns`, `mount`, `pivot_root`; `clone3` returns ENOSYS. x86-64 and arm64; on another architecture, an explicit fallback that is logged and documented.
- Done when: sandbox probe tests for unix socket (EPERM), io_uring and unshare; docs/architecture.md sandbox section updated. Unblocks the network auto-allow (D-030).

## 3. Waves

Tasks that touch the same files never share a wave.

- Wave 1 (parallel): T156, T157, T158, T159. T156 and T157 touch different files of `internal/tool/builtin`.
- Wave 1b: T160 once Edu has chosen F1 and T156/T157 are merged (it may touch the same builtin path handling). T161 if T158 says ambiguous.
- Wave 2: T120 (shares `internal/shell/bwrap_linux.go` with T160, so after it).
- Close: T162 (paid, Edu's OK), T163, T164, architecture.md per wave.

## 4. Success criteria (measured on the T162 re-eval)

- F1: no denied `/tmp` scratch writes and no vanished-`/tmp` bash errors.
- F2: `old_string not found` per 100 tool calls at least halved, and the retry after one succeeds more often than today (measured in T163).
- F3: no edit or write fails twice in a row on read-before-write.
- F4: the probes fail inside the sandbox; `make check`, `go test` and git still work.
- F6: a verdict on record; if the scenario changed, the best model passes 3/3 or it is recorded as a model limit.

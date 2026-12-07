# Plan: core polish (milestone P)

Written 2026-12-07 in the Opus design session (HEAD 97cf7b9). It is the input for the spec layer: each task below becomes one closed spec, one branch and one commit. It is not a spec. Paths, done criteria and risk are fixed here, and the spec adds the exact test names and the out-of-scope list. Decisions referenced as D-NNN are in docs/decisions.md, and the external contract is docs/cli-contract.md.

> **Block (Edu, 2026-12-07): until T119 is on main, nobody launches `run-task.sh`, `torno-eval` or `torno -p` with write permissions.** `go test` and `make`, both allowed in those runs, execute code the model wrote, and today that code can reach the host through `/run` (D-031).

Order of work, from Edu's brief:
1. Polish and fix what exists.
2. Bring the repo and docs up to date. This commit does that.
3. Only then, new features that strengthen a pillar.

## 1. Pillar grades (today)

| pillar | grade | why (evidence) |
| --- | --- | --- |
| 1 Safe unattended | **D** until T119 and T147–T148, then B+ | Sandboxed bash escapes through `/run`. Verified: `systemd-run --user` writes outside the sandbox, and the Docker API answers (root on host) (D-031). The gate runs model-written tests on the host (D-044). `/tmp` is shared with the host. Otherwise strong: `$HOME` hidden, protected paths, no network, fail-closed startup. |
| 2 Minimum cost per verified task | B− | 93–96% of input tokens are cached and budgets work. But 21 denials per 100 turns are spent on probing (logs, after T111–T115), 86% of reads take the whole file, and the eval has run a stale binary. |
| 3 Measurable | C+ | The eval no longer separates models: three score 10/10. The `end` record holds only reason and turns. The binary under test is not recorded. |
| 4 Small and auditable | C | `internal/permission` is ~2.9k of ~12.5k Go lines. `RestoreTo` and the backups are dead. `cmd/` holds 1.4k lines of presentation code. |
| 5 Stable contract | B− | Exit codes are good and documented. Gaps: no JSON result for setup errors, inconsistent field names, unknown finish reasons exit 0, `num_denials` undercounts, and there is no version or release. |

## 2. Evidence

### 2.1 Session logs (418 sessions, split at T111 = 2026-12-07 01:00Z)

The analysis was done with jq/python. The before and after groups have a different mix (eval versus worktree runs), so the eval-only rows are the fair comparison. The after sample is small (87 sessions, 1,012 turns).

| metric | before | after |
| --- | --- | --- |
| sessions / turns | 331 / 7,066 | 87 / 1,012 |
| turns per session, median / p90 | 14 / 50 | 9 / 25 |
| cached share of input | 96.3% | 92.9% |
| denials per 100 turns, all / eval only | 18.8 / 24.2 | 21.1 / 22.4 |
| tool errors per 100 turns (non-denial) | 4.1 | 3.5 |
| edit/write without a prior read, per 100 turns | 1.3 | 0.4 (T91a works) |
| whole-file reads / partial / symbol | 55% / 45% / – | 86% / 11% / 3% (after T117) |
| outline calls | 0 | 5 in 3 of 62 sessions; 2 of those sessions were told to use it |
| run-task tasks: success, median turns | 40/67 (26 max turns), 47 | 8/8, 18.5 (narrow specs, n = 8) |

- **Top bash denials after the fixes:** `go` 38, `rm` 32, `find` 13, `cat` 13, `echo` 12, `bash` 11, `git` 10.
- **Eval runs after the fixes:** 71 runs, of which 12 failed: 8 were cancelled and 4 hit the denied-streak stop. All 4 denied streaks were on bash.
- **Stale binary:** eval sessions after T111 still show the old denial texts (the T111 hint appears in 11 of 214 denials), so `torno-eval` ran a stale `torno` from PATH (D-037). T111 and T113 are therefore unmeasured in eval.
- **Sample session 1f015f02** (stdin-prompt, minimax, 14 denials): `printf y | bash ask.sh` is denied because `printf` has no rule. The model then tries scratch scripts, `sh`, `chmod`, `env bash`, git aliases and `echo hello` probes. Under D-030 `edit`, every one of these runs inside the sandbox.

### 2.2 Code review findings (Opus), by risk

| # | where | finding | goes to |
| --- | --- | --- | --- |
| F1 | `internal/shell/bwrap_linux.go:132` (`bwrapArgs`) | **Sandbox escape:** all of `/run` is reachable. `/run/user/$UID` (D-Bus, gnupg, kwallet, podman) lets `systemd-run --user` run outside the sandbox, and `/run/docker.sock` answers for a user in the `docker` group (root). `/tmp` is shared with the host. With `sandbox_network`, host abstract sockets (X11) are reachable. | T119, T120 |
| F2 | `internal/ui/headless/headless.go:131-139` | `num_denials` counts only asks denied in `-p`, not deny-rule denials. | T121 |
| F3 | `headless.go:166-187` | An unknown finish reason (e.g. `error`, `content_filter` after the openai layer) falls through to exit 0. | T121 |
| F4 | `cmd/torno/main.go:309` `fail()` | Errors before `build` (`--resume`, state dir, logging) print no result object in json modes and return a literal 1. Misused `--resume`/`--continue` exits 1, not 64. A cancel before build exits 1, not 130. | T122 |
| F5 | `cmd/torno/session.go:159` | `meta.torno` is hard-coded to `"dev"`. | T122 |
| F6 | `headless/stream.go:30-50` | `retry.wait` is in nanoseconds; the error field is named `err` / `reason` / `error` in different events; `tool_result` has no `denied` and `permission_request` has no `reason`; there is no init event with the session id; `reasoning_delta` is not emitted. | T121 |
| F7 | `headless.go:57` `denialHint` | Tells a plan-mode run to use edit and write. | T133 |
| F8 | `internal/config` | The project layer may raise `max_turns` to 500. `XDG_CONFIG_HOME` is ignored. The example toml lacks the `sandbox` keys and says `"max_turns"` where the subtype is `error_max_turns`. | T123 |
| F9 | `internal/agent/agent.go:131-136` | The `end` record (T114) has no totals, so a log gate must parse text (D-039). | T124, T125 |
| F10 | `headless.go:213-229` | Loop and denied-streak messages hard-code 3 and 5 instead of using the agent constants. | T133 |
| F11 | `internal/session/snapshot.go:185` | `RestoreTo` has no caller. Backups cover only edit/write (D-038). | T145, T146 |
| F12 | `internal/eval/report.go:236,238` | Prints "1 runs". | T126 |
| F13 | `scripts/run-task.sh:111` | The task id must be numeric (`94b` is rejected). | T127 |
| F14 | `agent/retry.go` + `stream.go` | The cost budget is checked only between turns. Retries and a paid fallback inside one call can overrun it. Accepted and documented in cli-contract.md (exit 3 row); no task. | – |
| F15 | `cmd/torno/main.go:45-61` vs `helpText` | Flag help strings and the hand-written help have drifted (`--add-dir`); `modelsUsage` omits `--config`. | T122 |

There are no races or goroutine leaks in the agent loop:
- `Run` closes its channel in a deferred call.
- Sends give up after `cancelGrace` once ctx is done.
- The signal goroutine in `main` ends with ctx.

Retry and fallback live in one place (`decide`), and tool calls are never retried (correct: the model sees the failure).

## 3. Inventory of every open item

Classes: **fix**, **redesign**, **drop** (with reason), **done** (verified in code), **harness** (separate project; torno only needs to offer it through the CLI contract).

| item | source | class | outcome |
| --- | --- | --- | --- |
| Sandbox escape via host sockets (`/run`), shared /tmp | review F1, external review | fix | T119, T120 (D-031) |
| run-task gate, close-task and pre-push run model code on the host | external review, Edu | fix | T147, T148 (D-044) |
| Bash allowlist growth (`nproc`, `timeout N`, `{` in grep, GOROOT reads) | Edu notes, T91 | redesign | D-030: these run in the sandbox under `plan`/`edit`; no allowlist additions |
| Script tasks cannot test scripts (`bash -c`, /tmp denied) | Edu notes | redesign | D-030 `edit` + private /tmp (D-031) |
| T54 leftovers (`..` folding, `[!x]`, `sh -c`/xargs/find -exec/nice) | TASKS T54 | done | `permission.go:892-937` resolves segment by segment; `[!x]` asks (`bash_test.go:464`); opaque wrappers ask (`bash.go:1077-1115`); freeze documented in design.md |
| RCE classes from T79 reviews (`for`+PATH, IFS, sed operands) | security reviews | redesign | Contained by the sandbox under D-030; the parser no longer auto-allows anything it cannot model exactly |
| Tool retries | Edu notes | done | Tool calls never retried; provider retries in `decide`; correct as is |
| outline / read-by-symbol unused | T66, T116, logs | redesign | D-036: steer through truncation, A/B gated (T136–T139) |
| T66 `refs`, repo map | TASKS | drop | No adoption data for outline yet (D-036) |
| T116 outline multi-path `paths` | TASKS | drop | Adds schema for a tool used once in 62 sessions; revisit after T137 |
| T87 cwd marker, T95 Config field | Edu notes | done | `agent.WorkspaceNote` field, no marker left (`stream.go:99-103`) |
| T86 tool name on loop mid-batch | Edu notes | done | `headless.go:120,211`; constants in T133 |
| Exit code table consistency (T47 "3 = denied" vs T83 "3 = cost") | Edu notes | fix | D-035; contract in docs/cli-contract.md; T121, T122 |
| `RestoreTo` / checkpoints in a headless tool | Edu notes | redesign | D-038 (Edu decides): remove, git is the undo; T145, T146 |
| TypeEnd sufficient for a log gate | Edu notes | fix | D-039; T124, T125 |
| `torno models` free + tools filter | Edu notes | done | It lists only tool-capable models; `--free` exists |
| `torno models` sets the fallback chain | Edu notes | drop | D-042: editing config is the user's job |
| Escalation ladder (tier 2, `--escalate`) | Edu notes | harness | D-042; run-task already relaunches with `--model` |
| T64 free tiers (Groq, OpenCode DeepSeek) | TASKS backlog | harness | D-042: a provider is config, not code |
| Caching and cost logging first-class | Edu notes | done | 93–96% cached; usage lines per call; D-039 adds totals |
| Harder eval scenarios | Edu notes | fix | D-037; T140, T141 |
| torno-eval "1 runs" | Edu notes | fix | T126 |
| torno-eval `-v` live output (T101) | Edu notes | done | `cmd/torno-eval/main.go:179-185`, `eval.go:58-63` (wiring checked, not run) |
| T99 `torno eval` subcommand | TASKS | drop | torno-eval exists; a second entry point is surface without value (D-036) |
| CI one job; govulncheck everywhere; Windows check | Edu notes | fix | D-040, D-034; T143 |
| run-task alphanumeric task ids | Edu notes | fix | T127 (`^[0-9]+[a-z]?$`) |
| T103 fixes (gate paths, summary fallback, close retry) | Edu notes | done | commit 246b70b; `run-task.sh:492`; `close-task.sh:293` |
| Stale root files: torno-lead.md, "docs/PROMPT H2b.md" | Edu notes | drop | Untracked copies in the main checkout only (`.git/info/exclude`); the tracked agent is `.claude/agents/torno-lead.md`. Edu deletes the two untracked files. |
| opencode.json | Edu notes | keep | Contributor tooling for OpenCode in this repo, like `.claude/`; not part of torno |
| docs/specs/* (t66a, t66b, plan-t66, t111–t115) | repo | drop | Done; deleted in this commit (git history keeps them) |
| docs/ideas/t91-session-facts.md (4.4k lines) | repo | drop | Raw audit data; deleted in this commit. Digest and plan stay as the record |
| doc-edit.sh git-clean check | old backlog | drop | Script removed in T85; D-008 marked superseded |
| D-026 nemotron could not `rm` | old backlog | done | T52, and moot under D-030 |
| Dependabot PR (actions/checkout 7) | GitHub | fix | Edu merges after green CI (not a torno task) |
| TASKS.md inconsistencies (double T91, missing T94/T100–T104/T117/T118, T116 used twice, Spanish header, "Wrapper") | repo | fix | Cleaned in this commit |
| design.md §1–§3 cleanup (T63b), stale H-numbering | Edu notes | fix | Done in this commit |
| Releases, semver, CHANGELOG, install | Edu notes | fix | D-041; T144 |
| config.example.toml in sync | Edu notes | fix | T123 (sandbox keys, comment) |
| README, architecture, ADR format | Edu notes | fix | Done in this commit |
| Rehydrate FileState on resume (t91 plan, "not specced") | t91 plan | drop | Resume is rare headless; re-reading costs one call; adds session coupling |
| Relax `afterCd`, allow /tmp writes (t91 plan) | t91 plan | drop | Superseded by D-030 and D-031 |
| macOS Seatbelt | design | drop for now | D-034 |
| `cmd/` presentation code beyond wiring | review | accepted | Recorded as an exception in architecture.md; moving it is churn without user value |

## 4. Tasks

**Risk levels:**
- N0: no LLM review; `make check` is enough.
- N1: cheap diff review.
- N2: strong review of agent, permissions, sandbox or concurrency.

**Executors (Edu, 2026-12-07):**
- `torno` runs through `scripts/run-task.sh` with `--model coder` (deepseek-v4.1-flash), always on `torno-stable`, the installed binary. The orchestrator (Claude Code) writes or reviews the spec, launches run-task, reviews the diff and closes with `close-task.sh`.
- `Sonnet` writes code only in T119, T128, T131, T134, T140 and the `.github/` tasks (T143, T144). Studies without code (T141) also go to Sonnet.
- Every other task goes through run-task, including T129, T147 and T148.
- **Escalation:** if torno fails a task twice, the task goes to Sonnet, and the reason is logged in docs/decisions.md. Exception (D-046): when `make check` passes and only the turn limit failed, the orchestrator reviews the diff and does not escalate.

**Parallelism:** tasks in the same wave can run in parallel unless they share a package. Where tasks share a package, their order is given.

### Wave 0: security (start now, before anything else)

**T119 shell: hide host sockets, private /tmp (D-031)**
- **Goal:** close the `/run` escapes (F1): D-Bus and Docker.
- **Paths:** `internal/shell/bwrap_linux.go`, `internal/shell/shell.go` (sandbox env strip list), `internal/shell/*_test.go`.
- **Changes:**
  - `--tmpfs /run` (covers `/var/run`, `/run/user/<uid>`, D-Bus, docker, podman, containerd, libvirt).
  - When `Network` is set and `/etc/resolv.conf` resolves under `/run`, bind that file back read-only.
  - A private `--tmpfs /tmp`.
  - `GOCACHE` moves to `$XDG_CACHE_HOME/torno/go-build`, created on the host and bound read-write.
  - Strip `DBUS_SESSION_BUS_ADDRESS`, `SSH_AUTH_SOCK`, `GPG_AGENT_INFO`, `XDG_RUNTIME_DIR`, `DISPLAY` and `WAYLAND_DISPLAY` inside the sandbox.
  - Update D-028's "known limits" wording in design.md H4.
- **Done when:**
  - Tests that never skip, also on CI: inside the sandbox `/run/user/<uid>` is empty or absent, `/run/docker.sock` is absent, and `XDG_RUNTIME_DIR` is unset.
  - With `Network` on, DNS resolution still reads `/etc/resolv.conf`.
  - A file created in the host `/tmp` before the call is not visible inside.
  - Two consecutive `go build` calls reuse the cache.
  - The env inside lacks the six variables.
  - `make check` passes.
- **Risk:** N2. **Executor:** Sonnet (run-task is blocked until T119 is on main). **Turns:** 40. **Depends on:** none.

**T147 cmd/torno: `torno sandbox -- CMD` (D-044)**
- **Paths:** `cmd/torno/*`, docs/cli-contract.md, help text.
- **Changes:**
  - A `sandbox` subcommand runs one command (argv, no shell) through the same `shell.Bwrap` that bash gets, from `pickShell` and the user config, with `Network` always false, in the current directory.
  - stdout and stderr pass through untruncated, and the exit code is the command's.
  - With the sandbox off or unusable it prints the reason and exits 1.
  - No flags besides `-h`.
- **Done when:**
  - Tests cover: the exit code is passed through; a write outside the working directory fails; it refuses with `sandbox = "off"`; usage errors exit 64.
  - The contract and help list the subcommand.
- **Risk:** N2. **Executor:** torno. **Turns:** 40. **Depends on:** T119.

**T148 scripts + hook: gate, close and pre-push run sandboxed (D-044)**
- **Paths:** `scripts/run-task.sh`, `scripts/close-task.sh`, `.githooks/pre-push`, `scripts/scripts_test.go`, docs/workflow.md.
- **Changes:**
  - Every `make check` the scripts run on model-written code becomes `torno-stable sandbox -- make check`.
  - The hook does the same when `torno-stable` is on PATH, and otherwise prints a warning and runs plain `make check`.
- **Done when:**
  - Script tests assert the sandboxed command line.
  - docs/workflow.md documents it.
  - The block in TASKS.md is lifted only after T119, T147 and T148 are on main.
- **Risk:** N2. **Executor:** torno. **Turns:** 30. **Depends on:** T147.

### Wave 1: contract and correctness (parallel by package)

**T121 headless: contract v1 events and counts (D-035)**
- **Paths:** `internal/ui/headless/*`, and the call site in `cmd/torno/main.go` (new `Run` parameters only).
- **Changes:**
  - `num_denials` counts every `ToolResult.Denied`.
  - Any finish reason other than `stop` is exit 1 / `error_during_execution`.
  - stream-json opens with a `system/init` event: `session_id`, `session_path`, `model`, `permission_mode`, `cwd`, `torno_version`.
  - `tool_result.denied` and `permission_request.reason`.
  - `retry`: `wait_ms` and `error`. `model_fallback`: `error`.
  - Emit `reasoning_delta`.
- **Done when:**
  - Table tests for each field and for exit codes with a deny-rule denial and with an unknown finish reason.
  - The stream starts with `system`.
  - docs/cli-contract.md: remove the "(T121)" marks.
- **Risk:** N1. **Executor:** torno. **Turns:** 50. **Depends on:** none.

**T122 cmd/torno: setup errors, exit codes, version, help (D-035)**
- **Paths:** `cmd/torno/*`.
- **Changes:**
  - Errors after flag parsing go through `headless.Fail`, so json modes print the result object.
  - `--resume`/`--continue` misuse is exit 64.
  - A signal before `build` finishes gives exit 130.
  - `meta.torno` is the build version (the `versionLine` value).
  - A test asserts every registered flag appears in `helpText`, and `modelsUsage` lists `--config`.
- **Done when:**
  - Tests for each of the changes above.
  - docs/cli-contract.md: remove the "(T122)" marks.
- **Risk:** N1. **Executor:** torno. **Turns:** 40. **Depends on:** T121 (same call site).

**T123 config: project layer only lowers limits; XDG_CONFIG_HOME; example in sync (D-043)**
- **Paths:** `internal/config/*`.
- **Done when:**
  - A project `max_turns` above the user/default value is a load error.
  - `XDG_CONFIG_HOME` is honoured, with `~/.config` as the fallback.
  - `config.example.toml` shows `sandbox` and `sandbox_network` commented, and says `error_max_turns`.
  - A test parses the example file and checks that every key in `config.go` appears in it.
- **Risk:** N1. **Executor:** torno. **Turns:** 30. **Depends on:** none.

**T124 agent: end record with totals (D-039)**
- **Paths:** `internal/agent/agent.go`, `internal/session/session.go` (the `End` mirror).
- **Done when:**
  - `end` carries `model`, `cost_usd`, `input_tokens`, `output_tokens`, `cached_tokens`, `denials`, `tool_errors` and `compactions`.
  - A test runs a fake provider with one denial and one tool error and asserts the record.
  - `agent` exports `MaxLoopStreak` and `MaxDeniedStreak`.
- **Risk:** N1. **Executor:** torno. **Turns:** 40. **Depends on:** none.

**T125 llm+agent: denied tool results are typed (D-039)**
- **Paths:** `internal/llm/types.go` (or wherever `Message.IsError` lives), `internal/agent/agent.go`, and the openai wire test.
- **Done when:**
  - `Message.Denied` is persisted like `IsError` and never sent to the provider (wire test).
  - `addResult` sets it.
  - Resume keeps it.
- **Risk:** N1. **Executor:** torno. **Turns:** 30. **Depends on:** T124 (same package).

**T126 eval: plural fix, binary version recorded (D-037)**
- **Paths:** `internal/eval/*`, `cmd/torno-eval/main.go`.
- **Done when:**
  - The summary says "1 run" and "N runs".
  - The banner prints the output of `<torno> --version`.
  - Every JSONL row has `torno_version`.
  - Tests cover both.
- **Risk:** N0. **Executor:** torno. **Turns:** 30. **Depends on:** none.

**T127 scripts: alphanumeric task ids; evals and runs use the tree's binary (D-037)**
- **Paths:** `scripts/run-task.sh`, `scripts/scripts_test.go`, docs/workflow.md, docs/eval.md ("Running them").
- **Done when:**
  - `94b` is accepted and `9x9` is rejected.
  - The documented eval command builds `torno` from the tree into a temporary bin and passes `--torno`.
  - Tests in `scripts_test.go`.
- **Risk:** N1. **Executor:** torno. **Turns:** 40. **Depends on:** none.

**T149 scripts: run-task preamble stops at green (D-046)**
- **Paths:** `scripts/run-task.sh`, `scripts/scripts_test.go`, docs/workflow.md.
- **Done when:** the preamble says "when `make check` passes and the spec items are covered, write the summary and stop"; the test pins it in every run's prompt.
- **Risk:** N1. **Executor:** torno. **Turns:** 25. **Depends on:** none.

**T150 eval+agent: torno keeps verifying after the work is done (D-046)**
- **Paths:** `internal/eval/*`, `cmd/torno-eval/*`, `internal/agent/*` or the system prompt (decided after the measurement).
- **Changes:** the eval records, per run, the turns after the first green `make check` (or the verify command of the scenario). A first commit measures; a second fixes it in the prompt or the loop, whichever the numbers support.
- **Done when:** the JSONL has `turns_after_green`; a baseline on the existing scenarios is written to docs/eval.md; the fix lowers it without lowering the pass rate.
- **Risk:** N1. **Executor:** torno. **Turns:** 40. **Depends on:** T149.

### Wave 2: permission model v2 (D-030); needs Edu's OK on D-030

**T128 permission: profiles plan/ask/edit; sandbox auto-allow**
- **Paths:** `internal/permission/*`.
- **Changes:**
  - `ParseMode` accepts `plan`, `ask` and `edit`. The old names fail with a message naming the new ones (D-033).
  - `New` takes `sandboxed bool`. In `plan` and `edit` with a sandbox, bash is allowed unless a deny or ask rule matches. Deny/ask rules still match every word suffix.
  - In `ask`, today's `default` behaviour.
  - Without a sandbox, every profile uses `ask`'s bash rules.
  - The edit/write tools: denied in `plan`, ask in `ask`, allowed in the working directory in `edit`. Protected paths and outside-root paths keep today's answers.
- **Done when:**
  - Table tests per profile × sandboxed × {read-only cmd, `rm x`, `go test`, `bash s.sh`, `git push` with deny rule, write to `.git/x` via edit tool, read outside root}.
- **Risk:** N2. **Executor:** Sonnet. **Turns:** 60. **Depends on:** T119, T131 (without it `plan` with a sandbox lets bash write in the root).
- With `sandbox_network = true`, `plan` and `edit` use `ask` bash rules until T120 (D-030).

**T129 config + cmd/torno + scripts + torno-eval: wire profiles in one step**
- **Paths:** `internal/config/*`, `cmd/torno/*`, `cmd/torno-eval/main.go` (`defaultTornoArgs`), `scripts/run-task.sh`, docs/workflow.md.
- **Why one task:** once T129 merges, close-task rebuilds `torno-stable`. If run-task and torno-eval still passed `acceptEdits`, every later torno run would fail with exit 64, so callers and callee change together. It spans 4 directories, but it runs through run-task anyway: run-task uses `torno-stable`, the old binary, so nothing breaks halfway (Edu).
- **Changes:**
  - `permissions.mode` takes the profile names. The project layer may set only `plan` or `ask`.
  - `--permission-mode` takes `plan`, `ask` or `edit`.
  - The checker gets `sandboxed = (shell is Bwrap)`.
  - Help text and README flag table.
  - run-task and torno-eval pass `--permission-mode edit` and drop every `--allow 'Bash(...)'`; a decision entry supersedes D-029.
- **Done when:** flag, config and script tests pass.
- **Risk:** N1. **Executor:** torno. **Turns:** 50. **Depends on:** T128, T122, T123.

**T130**: merged into T129 (external review, 2026-12-07).

**T131 shell: plan profile mounts the working directory read-only**
- **Paths:** `internal/shell/bwrap_linux.go` and tests.
- **Done when:**
  - `Bwrap.ReadOnlyRoot` makes a write in the root fail inside the sandbox.
  - /tmp stays writable.
- **Risk:** N2. **Executor:** Sonnet. **Turns:** 30. **Depends on:** T119. Can run in parallel with T128.

**T132 builtin bash: explain sandbox failures (D-032)**
- **Paths:** `internal/tool/builtin/bash.go` and tests.
- **Done when:**
  - With `Bash.Sandbox` describing profile, writable paths and network:
    - a non-zero exit whose output matches `Read-only file system`, `Permission denied` on a path outside the writable set, or a network failure with network off gets one appended note naming the limit and saying not to route around it;
    - a normal test failure gets no note.
  - Table tests.
- **Risk:** N1. **Executor:** torno. **Turns:** 40. **Depends on:** none (wired in T129).

**T133 headless: per-profile denial hint, streak constants**
- **Paths:** `internal/ui/headless/*`.
- **Done when:**
  - In `plan` the hint names only read, glob, grep and bash. In `edit` and `ask` it also names edit and write.
  - The loop and streak messages use `agent.MaxLoopStreak` and `agent.MaxDeniedStreak`.
- **Risk:** N1. **Executor:** torno. **Turns:** 20. **Depends on:** T129, T124.

**T134 permission: delete what only served acceptEdits auto-allow**
- **Paths:** `internal/permission/*`.
- **Changes:** remove the file-operation narrowing (T52: `fileOp*`, `plainFileOp`, `decideLanding`, `targetDir*`, `suffixOption`, and the like) and any helper left without a caller.
- **Done when:**
  - `deadcode`/`go vet` find no unused code.
  - The remaining tests still cover deny/ask suffix matching, redirects and the `ask` read-only list.
  - Line count reported in the summary.
- **Risk:** N2. **Executor:** Sonnet. **Turns:** 60. **Depends on:** T128, T129.

**T135 docs: profiles everywhere**
- **Paths:** README.md, docs/design.md ("Permission model v2", now as current), docs/architecture.md (permissions section), AGENTS.md if a command changes.
- **Done when:**
  - No doc names `acceptEdits`, `default` mode or `bypass` except as history.
- **Risk:** N0. **Executor:** torno. **Turns:** 30. **Depends on:** T134.

### Wave 3: reading tools, each step gated by eval (D-036)

**T136 eval: large-file scenarios and baseline**
- **Paths:** `eval/tasks/<3 new>/`, `eval/tasks/scenarios.go`, docs/eval.md.
- **Done when:**
  - 3 scenarios, each needing a change in a file over 600 lines, are copied from real torno code at a fixed commit (e.g. `internal/permission/bash.go`, `cmd/torno/models.go`, `internal/eval/eval.go`), with a hidden test.
  - The layout tests pass.
  - Baseline: coder and glm-flash × 5 runs each are recorded in docs/eval.md (pass rate, median turns, input tokens, outline and symbol calls, whole-file reads).
- **Risk:** N0. **Executor:** torno (scenarios), then Edu/Sonnet runs the eval. **Turns:** 40. **Depends on:** T126, T127.

**T137 builtin read: truncate unguided large reads with a nudge**
- **Paths:** `internal/tool/builtin/read.go` and tests.
- **Done when:**
  - A read without `offset`, `limit` or `symbol` of a file over 200 lines returns the first 200 lines, and then `[file has N lines; call outline <path> to list its symbols, then read with symbol=<name>, or pass offset/limit]`.
  - Unit tests pass.
  - An A/B against T136's baseline shows fewer input tokens at an equal or better pass rate. Otherwise the change is not merged and the result goes into docs/eval.md.
- **Risk:** N1. **Executor:** torno. **Turns:** 40. **Depends on:** T136.

**T138 builtin: descriptions v2 (outline, symbol, bash)**
- **Paths:** `internal/tool/builtin/outline.go`, `read.go`, `bash.go` (descriptions only).
- **Changes:**
  - The outline description says when to use it and gives one example.
  - The `symbol` description says it works with a name already known from grep or the task.
  - The bash description says to prefer read/grep/glob over cat/sed/head/grep.
- **Done when:** the A/B gate is as in T137.
- **Risk:** N1. **Executor:** torno. **Turns:** 30. **Depends on:** T137 (measured on top of it).

**T139 agent prompt + run-task preamble aligned**
- **Paths:** `internal/agent/prompt.go`, `scripts/run-task.sh` preamble.
- **Changes:**
  - Replace the unknowable "files over ~150 lines" trigger with the T137 behaviour ("when read says the file was cut, use outline").
  - The preamble stops contradicting the prompt (it says offset/limit at 200 lines and never mentions outline).
- **Done when:** the A/B gate is as in T137.
- **Risk:** N1. **Executor:** torno. **Turns:** 20. **Depends on:** T138.

### Wave 4: eval that separates models (D-037)

**T140 eval: 4 scenarios from real torno commits**
- **Paths:** `eval/tasks/<4 new>/`.
- **Done when:**
  - Each scenario reverts a real fix that has a test, such as T86 loop detector, T24 flock, T41 context-length classification or T25 stream idle timeout, made stdlib-only.
  - The commit's test is the hidden check.
  - The layout, unsolved-fails and solved-passes tests all pass.
- **Risk:** N0. **Executor:** Sonnet (picking and cutting commits needs judgement). **Turns:** 60. **Depends on:** none.

**T141 study: Exercism Go via Aider polyglot**
- **Output:** one decision entry. It covers licence, whether it runs offline with `GOPROXY=off`, how many Go exercises there are, how to import them as scenarios, and expected difficulty. No code.
- **Risk:** N0. **Executor:** Sonnet. **Turns:** 30. **Depends on:** none.

**T142 full re-eval**
- **Paths:** docs/eval.md, the model table in design.md.
- **Done when:** all scenarios × coder, explorer, glm-flash, kimi, qwen and gemini-flash have run (1 each, 3 each for the close calls) on the tree's binary, with the results table and cost recorded.
- **Risk:** N0. **Executor:** Edu or Sonnet. **Depends on:** waves 2–3, T140.

### Wave 5: repo, CI, release

**T143 ci: split jobs, govulncheck schedule, darwin build (D-040, D-034)**
- **Paths:** `.github/workflows/ci.yml`, `Makefile`.
- **Done when:**
  - Jobs `lint`, `test` and `build` run in parallel.
  - govulncheck runs on main pushes and weekly.
  - `windows-check` becomes `darwin-check`.
  - CI is green.
- **Risk:** N1. **Executor:** Sonnet (`.github` is protected from torno). **Turns:** 20. **Depends on:** none (can run in wave 1).

**T144 release: CHANGELOG and release workflow (D-041)**
- **Paths:** `CHANGELOG.md`, `.github/workflows/release.yml`, README (Install).
- **Done when:**
  - Pushing a tag builds `linux/amd64` and `linux/arm64` with `-trimpath`, plus `SHA256SUMS`, on a GitHub release.
  - The README shows `go install …@latest` and the binary download.
  - Edu tags `v0.1.0`.
- **Risk:** N1. **Executor:** Sonnet. **Turns:** 30. **Depends on:** waves 1–2.

**T145 builtin + cmd: stop backing up files (D-038, only if Edu accepts)**
- **Paths:** `internal/tool/builtin/edit.go`, `write.go`, `cmd/torno/main.go`.
- **Done when:** no `Snapshotter` hook remains and `make check` passes.
- **Risk:** N1. **Executor:** torno. **Turns:** 30. **Depends on:** T122.

**T146 session + checkpoint + agent: delete snapshots and checkpoints (D-038)**
- **Paths:** `internal/session/snapshot.go`, `internal/checkpoint/`, `internal/agent` (`Checkpointer`, `TurnStart.Checkpoint`).
- **Done when:** the packages are gone, events are updated, `make check` passes, and docs/architecture.md is updated.
- **Risk:** N1. **Executor:** torno. **Turns:** 40. **Depends on:** T145, T125.

### Later (after this milestone, each needs its own pillar case)

**T120 shell: seccomp filter when `sandbox_network = true` (D-031 item 4)**
- **Changes:** precompiled BPF for amd64 and arm64 refuses `socket(AF_UNIX)` and `io_uring_setup`, passed with `bwrap --seccomp` and no cgo.
- **Risk:** N2. **Executor:** Sonnet. **Turns:** 60.

**Features to consider after the milestone**, each only if it passes the pillar rule:
- `-p -` reads the prompt from stdin (pillar 5, as `claude -p`).
- Sandbox network allowlist through a proxy (pillar 1; design "Later").
- MCP client and hooks: not proposed until the harness asks for them through the contract.

## 5. Order and cost

| wave | tasks | parallel groups |
| --- | --- | --- |
| 0 | T119 → T147 → T148 | sequential; T119 Sonnet, then run-task |
| 1 | T121→T122, T123, T124→T125, T126, T127, T143 | 5 lanes |
| 2 | T131 → T128 → T129; T132 in parallel; then T133 → T134 → T135 | D-030 accepted |
| 3 | T136 → T137 → T138 → T139 | sequential (A/B chain) |
| 4 | T140 ∥ T141 → T142 | |
| 5 | T144, T145 → T146 | T145/T146 only if Edu accepts D-038 |

**Cost of the code layer (torno, deepseek-v4.1-flash):**
- Nineteen torno tasks at about $0.03–0.15 each come to about **$1–2**.
- Eval runs: the T136 baseline and three A/B arms are about 4 × 30 runs × ~$0.03 ≈ **$3.6**, and the T142 re-eval is about 80 runs ≈ **$2.5–4** (kimi is the expensive one).
- **Total ≈ $7–10.**
- Sonnet tasks (T119, T128, T131, T134, T140, T141, T143, T144, plus escalations) use the Claude plan quota, not dollars.

## 6. What the harness needs from torno (contract only)

- `-p` with `--output-format stream-json`: an init event with the session id first, and the result object last.
- Exit codes from docs/cli-contract.md.
- `--model` to escalate.
- `--max-cost` and `--max-turns` as hard limits.
- `--permission-mode edit` for unattended work inside the sandbox.
- The session JSONL `end` record with totals, for a log gate.
- `torno --version` in every eval row.

Nothing else: routing, task files, multi-model review and the TUI stay in the harness.

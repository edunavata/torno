# Tasks

One task = one prompt = one branch = one commit. Status: [ ] pending, [x] done.
Tool: CC = Claude Code (Sonnet), OC = OpenCode (free), Chat = claude.ai (Opus).

## H0. Repository

* [x] T0 Skeleton, CI, and AGENTS.md (manual)

## H1. Provider and read-only loop (docs/design.md §4)

* [x] T1 internal/config: layered TOML and config.example.toml (OC)
* [x] T2 internal/llm: types and Provider and Stream interfaces (CC)
* [x] T3 internal/llm/openai: SSE client, retries, usage, and cost (CC, after T2)
* [x] T4 internal/llm/catalog: model catalog with 24h cache (OC, after T2)
* [x] T5 internal/tool and builtin: Tool, Registry, truncation; read, glob, grep (OC)
* [x] T6 internal/agent: loop, events, cancellation (CC, after T2 and T5)
* [x] T7 internal/ui/headless and cmd/torno: -p mode, slog logs (OC, after T6)
* [x] T9 provider errors: classification, retry policy owned by agent, model fallback (CC)
* [x] T8 Milestone review against the "done" criteria (Chat)

## H2. Writing, bash, and permissions (docs/design.md §4)

Compaction is H3, not here.

* [x] T10 internal/permission: modes (default, acceptEdits, plan, bypass), `Tool(pattern)` rules, order deny>ask>allow, deny from any layer beats allow from another. Done when: table tests per mode and per layer order. (CC, after T1)
* [x] T11 permission: compound bash parsing with mvdan.cc/sh/v3 + built-in read-only list (ls, cat, pwd, git status/diff/log). Done when: `git status && git push` with deny `Bash(git push *)` is Deny; `sh -c` limitation documented. (CC, after T10)
* [x] T12 permission: protected paths (.git/, .torno/), outside-cwd always Ask; `permission.Checker` adapted as the agent `Before` hook (single point); `PermissionRequest` event; in `-p` Ask becomes Deny with reason to the model; `[permissions]` in config. Done when: agent test with fake provider sees the denial as `Result{IsError}`. (CC, after T10, T11)
* [x] T13 builtin `edit` (exact replace; error on 0 or >1 matches) and `write`: file must have been read earlier in the session; fail if changed on disk since that read (mtime/hash); preserve CRLF/LF; atomic write (temp+rename); `PermissionKey`; inject a 1-method `Snapshotter` called before writing. Done when: table tests for success, ambiguous, missing, unread, stale, CRLF kept, rename atomicity, snapshot called before write. (CC, after T5)
* [x] T14 `Shell` interface `Run(ctx, Cmd{Command, Dir, Timeout, Env}) (Result{Output, ExitCode, TimedOut}, error)` + `bash` tool: Setpgid, kill whole process group on timeout/cancel, stdin closed, truncated output. Done when: tests for timeout and cancel kill grandchildren, stdin closed, huge output truncated, no leaked goroutines. (CC, after T5)
* [x] T15 internal/instructions: load AGENTS.md (global ~/.config/torno/AGENTS.md, then repo root down to cwd; root = first dir with .git, no repo = cwd only; 32 KiB cap, truncate + warn) into `SystemPrompt`. Done when: test with temp tree. (OC, after T6)
* [x] T16 internal/session: JSONL with `"v":1` and `type`, write/read, ids. Done when: roundtrip test; future-version line tolerated. (CC, after T2)
* [x] T17 session: `Snapshotter` implementation, file backup before edit/write, tied to the session. Done when: after an edit the original is restorable. (CC, after T13, T16)
* [x] T18 agent+session: persist turns, resume, repair interrupted session (tool_calls without result). Done when: test cuts mid-turn and resumes with valid history. (CC, after T16)
* [x] T19 cmd/torno: flags `--allow`, `--permission-mode`, `--resume`, `--continue`; session id in json output. `--continue` picks the newest session in the project dir and must check that the meta `cwd` matches (`session.Dir` can collide: `/a-b` vs `/a/b`). Done when: flag tests and `make check`. (OC, after T12, T14, T18)
* [x] T19b Fixes from an external review, each with a test: shell env stripped of secrets; read-only bash with dynamic args or non-command statements asks, path args outside root ask and honour Read deny; openai `end()` flushes calls, `content_filter` fatal; tool input checked against schema (required + basic types) and counted as malformed; synthetic assistant `[interrupted]` after error/cancel and in Repair; English truncation markers, discarded-attempt usage summed, case-insensitive `pathTools`. Done when: tests and `make check`. (CC, after T19)
* [x] T20b External review fixes, each with a test: snapshot index truncates to valid prefix, syncs every append, errors on corrupt non-final line; preserve a completed tool result on later cancellation and mark it "(run cancelled afterwards)", while cancelled bash says "cancelled; the command may have partially run"; Repair drops orphan tool messages; document that FileState resets on resume; strip *_PASSWORD, *_PASS and *_URL values containing "@" from shell env. Done when: tests and `make check`. (Chat, after T19b)
* [x] T20a Permission review fixes: shell write redirects checked via `decide("write", ...)`; normalize Bash rule words (unquoted, strip `command`/`env VAR=`/binary path, git global flags); drop read-only on braces, `~user`, unresolvable globs, and check `--opt=value` paths; protect `AGENTS.md`, `CLAUDE.md`, `.envrc`, `.github/workflows`, `.vscode` (incl. via symlinks); trailing `" *"` in `wildcard` matches zero args; document best-effort deny and `go test *` implications in `docs/design.md`. Done when: tests and `make check`. (after T19b)
* [x] T20c Bash rule matching: git global options skipped generically (any `-` word before the subcommand), allow rules match the path-qualified binary only (`./git` does not inherit `Bash(git *)`). Done when: tests and `make check`. (after T20a)
* [x] T20 H2 review against "done" criteria + e2e with fake provider: fix broken test with `--allow "Bash(go test *)"`, deny blocks `git push` after `&&`, interrupted session resumes. (Chat, after all) — covered by T21–T28 and T54.

Order: T10, T11, T12 | T13, T14, T15, T16 in parallel after their deps | T17, T18 | T19 | T20.

## H2b. Hardening

Decisions: docs/decisions.md. In this batch the orchestrator marks tasks [x] in one chore commit per wave.

* [x] T21 permission: shell word unescaping and input redirects. `literal()` unescapes like bash (unquoted and inside double quotes); `$'...'` and `$"..."` are dynamic; `<` and `<>` targets (with or without fd) are decided as `read` for every subcommand; a short option with an attached path (`-f/x`) is not read-only. Done when: table tests for `cat \/etc\/passwd`, `cat \.env` with deny `Read(.env)`, `go test > \.git/hooks/x` in acceptEdits, `cat < /etc/passwd` in plan mode, `go test < /etc/passwd` with `Bash(go test *)`, `file -f/etc/passwd`, `g\it push` with deny in bypass.
* [x] T22 config: restricted project layer. `.torno/config.toml` may only add deny/ask rules, mode default or plan, default_model, and new model aliases on providers already defined; `providers.*`, `permissions.allow`, mode bypass or acceptEdits, and redefining an existing alias are load errors. docs/design.md: configuration layers, and a future `trusted_projects` list in the user config. Done when: one test per forbidden key and a valid project file loads.
* [x] T23 permission: path rules on resolved paths (deny/ask match the given or the resolved path, allow only the resolved one; path rules normalized against root and realRoot); Bash deny/ask rules match every word suffix (`exec`, `timeout 5`, `nice -n 5`, `builtin command` wrappers). Done when: symlink tests (`Edit(src/**)` and `Read(src/**)` with src/x pointing outside ask; deny holds in bypass; a symlinked root keeps allow rules working) and wrapper tests.
* [x] T24 session: exclusive flock on the session file in Create/Open, taken before reading or truncating (`ErrInUse`); cmd/torno opens the session before the backups; bash timeout clamped before multiplying. Done when: a second Open fails with ErrInUse without truncating; Open after Close works; timeout 9223372037 gives 600s.
* [x] T25 openai: ResponseHeaderTimeout and an idle-read timeout on the stream, reported as a retryable StreamError; a ctx cancel is still reported as cancel. Done when: an httptest server stalling mid-stream gives a retryable StreamError, a header stall gives a transient ProviderError, no goroutine is left behind.
* [x] T26 contracts before the TUI: `llm.Message.IsError` persisted for tool results and never sent to the provider; `TurnStart{Checkpoint}` emitted after the user message is recorded; Retry/ModelFallback docs say "since the last TurnStart, ToolResult, Retry or ModelFallback". Done when: resume keeps IsError; TurnStart carries the checkpoint; with a failing recorder TurnStart is still first.
* [x] T27 hygiene: strip PGPASSWORD, MYSQL_PWD, *_APIKEY, *_CREDENTIALS from the shell env; `git diff/log/show --ext-diff/--textconv` are not read-only; a dynamic write redirect asks in bypass; Repair's synthetic results set IsError; a new file under a symlinked dir is recorded by its resolved path; every builtin Spec accepts a valid input through checkInput. Done when: a test for each.
* [x] T28 sandbox (H4 brought forward, Linux only): bash runs under bubblewrap, writes only in the working directory and /tmp, protected paths read-only, network off unless `sandbox_network = true`; without a usable bwrap torno refuses to start unless the user config sets `sandbox = "off"`. Done when: a write to ~ fails inside the sandbox and a network call fails with network off. (after T27)

Order: T21, T22, T24, T25, T26 in parallel | T23 | T27 | T28.

## H3a. Reasoning effort and cost guards

Decisions: docs/decisions.md D-020 to D-024. The orchestrator marks tasks [x] in one chore commit per wave.

* [x] T29 llm+openai: `Request.Reasoning` (effort) sent as `reasoning: {effort}` only when set. Done when: an httptest test asserts the body with the field and without the key when empty.
* [x] T30 config: `reasoning_effort` on `[models.*]`, passed to the agent through ModelRef and sent on every request of that model. Done when: table test for valid, invalid and project-layer values. (after T29)
* [x] T31 catalog+cmd/torno: at startup each chain model's effort is checked against the catalog's supported efforts; an unsupported value fails startup naming the model and the allowed values; a model without reasoning support rejects any value. Done when: tests for a supported value, an unsupported one and a model without reasoning. (after T30)
* [x] T32 agent+config: `allow_paid_fallback` on an alias, user layer only; with it a free model may fall back to a paid one priced at most $0.40 per 1M output tokens, after normal retries. Fallbacks above the ceiling are skipped at startup; a project default_model above it fails unless chosen with --model. Done when: tests for the flag, the ceiling and the project default_model.
* [x] T33 agent: the ModelFallback event and its log line carry the source and target prices; headless prints them. Done when: a test asserts both prices from the catalog. (after T32)
* [x] T34 docs+config: design.md model table and config.example.toml aliases updated from the catalog cache (deepseek-v4.1-flash as coder, minimax-m3.1-flash as explorer, sonnet only as an explicit --model choice). Done when: every price in the table matches the cache. (after T31, T32)

Order: T29, T32 in parallel | T30 | T31, T33 | T34.

## H3. Compaction

docs/design.md §3 (automatic compaction) and §4 H3. `/compact` is manual only in the TUI (H6); the other H3 items (`stream-json` output, HTTP dump) get their own section later. Decisions: docs/decisions.md. The orchestrator marks tasks [x] in one chore commit per wave.

* [x] T35 internal/compact: `Estimate(msgs, system, tools) int` (runes/4 over message content, tool-call arguments, system prompt and tool specs) and a `Tracker` that adds the last response's `usage.prompt_tokens` to the estimate of everything appended after it. Done when: `TestEstimate` (empty, ASCII, multi-byte, tool calls, system and specs) and `TestTracker` (estimate of the messages after the last usage; a new usage resets the baseline). (OC)
* [x] T36 internal/compact: `ShouldCompact(tokens, window int, threshold float64) bool` (true from 80% of the window) and `Split(msgs, keep int) (older, recent []llm.Message)` keeping ~`KeepTokens` = 15,000 recent tokens, never separating an assistant tool-call message from its tool results. The `recent` window is what T37 keeps whole. Done when: `TestShouldCompact` (79999 false / 80000 true on a 100k window at 0.80; empty history false) and `TestSplit` (a boundary inside a tool-call group moves to the nearest safe point; `recent` never starts with a tool result). (OC, after T35)
* [x] T37 internal/compact: `TrimOldToolOutputs(older []llm.Message) []llm.Message` for the copy sent to the summarizer: every tool result in `older` (the part outside T36's recent window) is replaced by exactly `[output trimmed]`, role and `ToolCallID` unchanged. Done when: `TestTrimOldToolOutputs` (a tool result in `older` becomes the marker; assistant text and tool-call arguments are untouched; the `recent` part from T36 is unchanged). (OC, after T36)
* [x] T38 internal/compact: fixed summary prompt (goal, decisions, work done, work remaining, relevant files) and `Summarize(ctx, p llm.Provider, model string, msgs []llm.Message) (string, llm.Usage, error)`, one streamed request without tools read to EOF, plus `Replace(summary string, recent []llm.Message) []llm.Message`, which puts the summary first as a user message prefixed `Summary of the conversation so far:`. Done when: `TestSummaryPrompt` (names the five sections), `TestSummarize` (fake provider: gets the trimmed history and returns the summary text and usage) and `TestReplace` (the result is the user summary message followed by `recent`, with every tool call still paired with its result). (OC, after T36, T37)
* [x] T39 internal/session: new `"compaction"` line type at `v:1` with `{summary, keeps_from}` (keeps_from is the line ID of the first kept message); `Messages` returns the summary as a user message prefixed `Summary of the conversation so far:` followed by the messages after keeps_from; a keeps_from that is not in the file falls back to the full history with a warning. Done when: `TestCompactionRoundtrip` (summary as a user message with the prefix + kept tail), `TestCompactionUnknownKeepsFrom`, `TestCompactionThenMoreMessages`. (CC, after T38)
* [x] T40 internal/agent+internal/ui/headless: `Compacted{Summary, TokensBefore, TokensAfter}` event and the automatic path in the loop: before each model call, measure with the compact `Tracker` against `ModelRef.Info.ContextWindow` and the threshold, summarize, replace `a.history`, append the session line and continue. The summary call does not count towards `MaxTurns`; its usage is summed into the Run total (`TurnEnd.Usage`). Headless logs the event as a slog line. Done when: `TestAutoCompact` (small window, fake provider: the next request starts with the summary and is smaller, exactly one `Compacted`), `TestNoCompactUnderThreshold` and `TestCompactUsageNotATurn` (the Run total includes the summary call, the turn count does not). (CC, after T39)
* [x] T40b internal/session+internal/agent: keep the line ID of every resumed message, so a compaction recorded after a resume names a real keeps_from and the summary can be replayed (done).
* [x] T41 internal/llm+internal/llm/openai: `KindContextLength`, classified from an HTTP 400 whose message names the maximum or context length, with a recorded `testdata/error_400_context_length.json`; `decide` never retries it. Done when: `TestContextLengthClassified` and the openai errors table covers the new kind. (CC)
* [x] T42 internal/agent: on a context-length rejection, compact once and retry the same call before the normal retry and fallback policy, at most once per Run; with nothing left to compact or on a second rejection, the Run ends with `Error`. Done when: `TestCompactOnContextLength` (first Stream fails, the second receives the compacted history and succeeds) and `TestContextLengthTwiceFails`. (CC, after T40, T41)
* [x] T43 internal/config+cmd/torno: one global `[compaction] threshold` key (0 < t < 1, default 0.80), user layer only (a project file that sets it is a load error, like `sandbox` and `reasoning_effort`), passed into `agent.Config`. Done when: `TestCompactionThreshold` (default, valid, out of range, project rejection) and the wiring is covered in cmd/torno. (OC, after T40)
* [x] T44 internal/agent+internal/session: e2e with a fake provider: a session that crosses the threshold compacts, keeps working and appends the compaction line; a second Agent built from `session.Messages` of that file resumes from the summary and still sends the system prompt with AGENTS.md. Done when: `TestE2ECompactAndResume`. (Chat, after T42, T43)

Order: T35, T41 in parallel | T36 | T37 | T38 | T39 | T40 | T42, T43 | T44.

* [x] T45 configurable max turns

## H5. Evaluation (docs/design.md §"Headless mode and evaluation", §4 H5)

The harness only uses `-p` mode. One task = one folder: `repo/`, `prompt.md`, `verify.sh`.
Decisions: docs/decisions.md. The orchestrator marks tasks [x] in one chore commit per wave.

* [x] T46 internal/ui/headless: `--output-format stream-json`: one JSON event per line on stdout. `writeEvent(w io.Writer, ev agent.Event) error` encodes one minimal envelope line `{"type": "<snake_case of the event type>", ...event fields...}` (a flat `{type, ...}` object, no other wrapper) for each existing agent event (TextDelta, ToolCallStart, ToolResult, UsageUpdate, Compacted, Retry, ModelFallback, PermissionRequest without the reply channel, Error) plus a final `{"type": "result"}` object identical to the json-mode `result` struct (result, is_error, error, num_turns, duration_ms, total_cost_usd, usage, model, session_id) extended with `num_denials`, `num_compactions` and `session_path` (the session file path, so the harness needs no state-dir convention). Compactions are visible as `compacted` lines and also counted into `num_compactions`. No new agent events. Done when: `TestStreamJSONOneEventPerLine` (a fake channel of N events yields N+1 lines, each decodes as JSON, last line is the result object with `is_error=false`, `num_turns` matching the UsageUpdate count and `num_compactions` matching the Compacted count); `TestStreamJSONErrorResult` (agent.Error mid-run → final line `is_error=true`, error text preserved); `TestStreamJSONCompaction` (a Compacted event appears as one `compacted` line with before/after tokens); `TestStreamJSONSessionPath` (the result line carries the session path). Out of scope: HTTP dump, TUI consumption of stream-json, resume in stream mode. (after T6)
* [x] T47 internal/ui/headless: semantic exit codes: `ExitOK = 0`, `ExitError = 1`, `ExitMaxTurns = 2`, `ExitPermissionDenied = 3` (reserved; superseded: 3 is the cost budget since T83, D-035), `ExitCancelled = 130`. The exit code follows the run's end reason only; there is no permission-denial heuristic. `agent.ReasonMaxTurns` maps to `ExitMaxTurns` (today it is `ExitError`), `ReasonCancelled` stays `ExitCancelled`, every other end reason is `ExitError`. Denials are counted instead of signalled: the result object gains `num_denials`, incremented once per `PermissionRequest` answered with Deny. Text and json modes are unchanged apart from the codes and the new field. Done when: table tests `TestRunExitCodeOK`, `TestRunExitCodeError`, `TestRunExitCodeMaxTurns` (fake RunFunc ends with `TurnEnd{Reason: agent.ReasonMaxTurns}` → code 2, subtype `error_max_turns`), `TestRunExitCodeCancelled` (→ 130) and `TestRunNumDenials` (two PermissionRequests answered Deny → `num_denials=2`, exit code still from the end reason). Out of scope: new terminal reasons in agent, prompting in `-p` mode, TUI. (after T46)
* [x] T48 internal/eval: scenario loading and runner.
* `type Scenario struct { Name, Dir string }` and `Load(root, name string) (Scenario, error)` requiring `Dir/repo`, `Dir/prompt.md`, `Dir/verify.sh`. A scenario directory is `eval/tasks/<name>/`; it also holds `solved/`, the reference solution the scenario tests check (T50), which `Load` does not require.
* `type Options struct { Torno string; Models []string; MaxTurns int; MaxCostUSD float64; Timeout time.Duration }`.
* `type Result struct { Scenario, Model string; Pass bool; Turns, Compactions int; Usage llm.Usage; Duration time.Duration; SessionPath, Error string }`.
* `Run(ctx context.Context, sc Scenario, opt Options) []Result`: copies `Dir/repo` to a temp dir, then `git init` and an initial commit there (so torno always runs against a clean repo); launches `torno -p <prompt> --output-format stream-json --max-turns <N>` in the copy, parsing events line by line and taking turns, usage, `num_compactions` and `session_path` from the final `result` line. The runner enforces the dollar budget: it cancels the run when the streamed `total_cost_usd` exceeds `MaxCostUSD` and reports `Pass=false`, `Error="cost budget exceeded"`. Then runs `bash verify.sh` in the copy with `GOPROXY=off`, `GOFLAGS=-mod=mod` and a sandbox-independent env; `Pass` = torno ok ∧ verify exit 0.
* `WriteJSONL(w io.Writer, rs []Result) error` (one line per run: pass/fail, turns, tokens, cached tokens, cost, duration, session path, compactions) and `WriteTable(w io.Writer, rs []Result)` (per model: runs, passes, avg turns, compactions, total cost). stdlib only, no external deps.
Done when: with a fake `torno` shell fixture writing canned stream-json: `TestLoadValid`, `TestLoadMissingPrompt`; `TestRunPass` (verify ok → Pass, turns/cost/compactions/session path parsed from the result line); `TestRunRepoIsAGitRepo` (the copy has a commit before torno runs); `TestRunVerifyFails` (verify exit≠0 → Pass=false, Error set); `TestRunMaxTurns` (subtype `error_max_turns` → Pass=false); `TestRunCostBudget` (fake streams a cost above the budget → cancelled, `Error="cost budget exceeded"`); `TestWriteTable` (per-model totals present). No network: fake torno is a local script; Go-only fixtures. Out of scope: parallel model runs, retries, LLM judge, HTML report. (after T46, T47, T45)


* [x] T49 cmd/torno-eval: flags and wiring only: `--models` (comma-separated), `--tasks` (scenario root, default `eval/tasks`), `--torno` (binary path, default: `torno` from PATH), `--max-turns` (default 30), `--max-cost` (default $1.00; the H5 "$0.50 full run" criterion is a run configuration, not a default; the budget is enforced by the runner, T48), `--jsonl` (results file, default stdout), `--timeout`. Loads scenarios, calls `eval.Run` sequentially, writes JSONL and the summary table. Done when: flag/defaults parsing tests following the T19 pattern and `make check`. Out of scope: config file, parallel execution, choosing models. (after T48)
* [x] T50 eval/tasks: 5 starter scenarios, each stdlib-only Go (so `GOPROXY=off` works): `repo/` (go.mod + broken/incomplete code, no tests), `prompt.md`, `verify.sh` that writes the hidden `_test.go` from an embedded heredoc into the copy and runs `go test ./...`: `fix-off-by-one` (wrong boundary in a paging helper), `implement-clamp` (function documented but missing, hidden table tests), `dedupe-slice` (dedupe preserving order), `wrap-errors` (replace sentinel returns with `%w` wrapping per repo style), `flag-parser` (simple CLI arg parsing with defaults). Solved copies under `eval/tasks/<name>/solved/` used only by tests. Done when: `TestScenariosWellFormed` (walks `eval/tasks`: repo/, prompt.md, verify.sh exist, prompt non-empty) and `TestScenariosSolvedPass` (for each scenario, `verify.sh` against its solved copy exits 0). Out of scope: scenarios needing network or non-Go repos, more than 5 scenarios, benchmark comparisons against external suites. (after T48)
* [x] T51 H5 review against the "done" criterion: a full `torno-eval` run against the two free models and one cheap model — `gemma-free`, `nemotron-free` and `coder` per the D-022 aliases — costs under $0.50 and produces the results table; outcome recorded in docs/decisions.md (model choice is by these results, per D-020/D-022). Done when: the run log and table are committed under `eval/results/` (or a decision entry says why not). (Chat, after T49, T50)
* [x] T51a hidden test data fix: the `_test.go` files a scenario grades with are written by `verify.sh` at check time into the copy, next to the candidate's module. They are not part of `repo/`, so the model under test never sees the checks that grade it. Covered by `TestScenariosUnsolvedFail` (the starting `repo/` copy fails its own hidden check). (during T51)
* [x] T51b eval permissions: `torno-eval` passes `defaultTornoArgs` to `torno` — `--permission-mode acceptEdits`, `--allow Bash(go *)`, `--allow Bash(gofmt *)` — plus the repeatable `--torno-arg` override, so an unattended run can edit files and drive the Go toolchain without prompts. (during T51)
* [x] T52 permission: decide bash file operations `rm`, `mv`, `cp`, `mkdir` and `touch` like writes on their path arguments, including `mv`/`cp` landing paths. Grant the automatic `acceptEdits` allowance only for bare, unwrapped commands with plain literal paths, no recursion or cp dereference, and no earlier `ln`, `mv`, `cp` or `cd`; resolve target-directory option values even when they start with `-`. Keep explicit Bash rule behavior, including default-mode `Bash(rm *)` for a plain in-root `rm x`. `rm` without a path or of the working directory itself asks. Done when: `TestFileOpsAcceptEdits`, `TestFileOpsOutsideRoot`, `TestFileOpsProtected`, `TestFileOpsDynamic`, `TestFileOpsRoot`, `TestFileOpsDefaultMode`, `TestFileOpsDefaultModeExplicitAllowKept`, `TestFileOpsSymlink` and `TestFileOpsReviewBypasses`. (after T51, found in the T51 run)
* [x] T54 permission follow-up: review `sh -c`, `xargs`, `find -exec`/`-delete`, and `nice` under explicit wrapper allows, including earlier link mutations hidden by a wrapper; fold `..` before symlink resolution; resolve the `[` glob mismatch. (T52 security review note) — closed by freezing the bash permission parser to simple literal cases.

Order: T46 | T47 | T48, T50 in parallel | T49 | T51.

## H5b. Verbose output

* [x] T53 internal/ui/headless + cmd/torno: `-v` / `--verbose` for `torno -p`. With it, headless writes to stderr (never stdout, so json and stream-json stay clean) one compact line per agent event, prefixed `HH:MM:SS`: assistant text and reasoning truncated to 200 chars on one line; `▸ tool <name> <command or compact JSON input, 200 chars>`; `✓ tool` or `✗ tool <error, 200 chars>` for results; retries, model fallbacks with prices, compactions (before→after tokens), permission denials, and usage at turn end. Consecutive text or reasoning deltas are collected into one line. Colors only when stderr is a TTY (`os.Stderr.Stat` `ModeCharDevice`), plain text otherwise. Without `-v` nothing changes. `torno-eval` prints one progress line to stderr per run (`[3/15] dedupe-slice coder: pass 8 turns $0.0012`). Done when: `TestVerboseWritesStderrOnly`, `TestVerboseNoColorWhenNotTTY`, `TestVerboseTruncates`, `TestNoVerboseUnchanged`, `TestRunPrintsProgress` and `make check`. Out of scope: HTTP dump, a progress format for machine consumption, TUI. (agent)

## Tooling and polish (no milestone)

Task numbers missing here (T74, T96) were never used. T99 (`torno eval` subcommand) was dropped: `torno-eval` covers it (D-036).

* [x] T55 scripts: `run-task.sh` (worktree, one or two torno sessions, `make check`, report) and `clip.sh`.
* [x] T56 headless: the `-v` tool result line names the tool.
* [x] T57 ci: shellcheck over `scripts/*.sh` and `eval/tasks/*/verify.sh` in `make check` and CI.
* [x] T58 docs: README rewrite with badges, the architecture diagram and the eval results.
* [x] T59 permission: friendlier denial reasons, and exit 64 for command-line usage errors.
* [x] T60 llm: explicit Anthropic prompt caching breakpoints through OpenRouter.
* [x] T61 eval: UX polish for `torno-eval` and `run-task.sh`.
* [x] T62 run-task progress UX.
* [x] T63 docs: torno identity, roadmap after H5 and backlog.
* [x] T67 eval: five harder scenarios taken from real torno failures.
* [x] T68 run-task: automatic gate before the close question.
* [x] T69 CLI UX audit — covered by T97+T98.
* [x] T70 docs(design): drop TUI and subagent plans from sections 1-3.
* [x] T71 close-task: classify and retry failed closes.
* [x] T72 cli: `torno models` to list the catalog and config models.
* [x] T73 feat(eval): parallel runs in `torno-eval`.
* [x] T75 scripts: run gate, escalate model, help and untracked report.
* [x] T76 cli: help to stdout, clear usage errors and per-turn verbose lines.
* [x] T77 torno-eval UX.
* [x] T78 session cost.
* [x] T79 permission: allow safe read-only `sed`, `jq`, `sort`, `cut`, `uniq`, `diff`, `head` and `tail` (no for loops).
* [x] T80 fix(scripts): reset gate per pass, close child stdin and guard `close-task`.
* [x] T81 docs(workflow): single commit convention.
* [x] T81b docs(agents): torno-specific section in AGENTS.md, drop deleted scripts.
* [x] T82 docs: align design, README and TASKS with the code.
* [x] T83 agent: `--max-cost` dollar budget per run (exit 3).
* [x] T84 scripts: share `lib.sh` and wait for CI once with progress output.
* [x] T85 scripts: prune unused scripts, `run-task.sh` quiet and max-cost flags.
* [x] T86 agent: stop `-p` on a repeated failing tool call (exit 4).
* [x] T87 agent: keep the working directory out of the cacheable prefix; show cached % in `-v`.
* [x] T88 scripts: `run-task.sh` tells the model this is a real task.
* [x] T89 ui: skip empty verbose assistant lines and duplicate denial lines.
* [x] T90 agent: stop `-p` after repeated permission denials.
* [x] T91 audit session logs for wasted turns, including `diff -r` and `grep -r` following symlinks — done (T92 digest, T110 plan, T111–T115 fixes).
* [x] T91a fix(agent): cut wasted turns: edit-tools hint, read-only git branch, verify tools in run-task.
* [x] T91b fix(scripts): tell the second session to finish, not search.
* [x] T92 scripts: `run-task.sh` always proposes a commit message.
* [x] T93 eval: prefix hidden scenario test names with `TestHidden`.
* [x] T94 docs: align TASKS, README and design with main after T79–T95.
* [x] T95 agent: pass the workspace note as a `Config` field.
* [x] T97 feat(cli): CLI contract polish: `--version`, exit code 5 for denied streak, hand-written help, clearer usage errors.
* [x] T98 feat(scripts): clearer run-task output and stable rebuild.
* [x] T100 docs(tasks): sync TASKS.md with main.
* [x] T101 eval: clean Ctrl+C and live `-v` output in `torno-eval`.
* [x] T102 agent: fewer wasted turns: read/edit hints, `-p` stray argument.
* [x] T103 scripts: gate paths, summary fallback, close retry.
* [x] T104 ci: faster CI.
* [x] T105 cli+permission: read-only `--add-dir` and spec `read_paths:`, grep pattern path fix, and no-change run-2 handover.
* [x] T106 scripts: narrow `Bash(go *)` allow rules in `run-task.sh` to safe subcommands.
* [x] T107 sandbox: hide `$HOME` in `bwrap` except root, `--add-dir`, Go dirs and worktree git dirs (after T105).
* [x] T108 feat(scripts):: check close preconditions before committing
* [x] T109 fix(shell): prepend GOROOT/bin to PATH inside bwrap.
* [x] T110 docs(audit): digest and remediation plan for 314 historical sessions (T91).
* [x] T111 fix(headless): tell the model a -p denial is final and what to use instead.
* [x] T112 fix(scripts): preamble forbids scratch files, bash writes and whole-file reads.
* [x] T113 fix(permission): reasonCd tells the model to drop the cd.
* [x] T114 feat(agent): record why each run ended in the session file (`TypeEnd`).
* [x] T115 fix(eval): allow `bash ask.sh` in the eval defaults for stdin-prompt (D-029).
* [x] T116 docs(specs): plan the outline tool and read-by-symbol (T66a, T66b); prompt hint for outline (97cf7b9).
* [x] T117 tool: `outline` lists symbols and line ranges of a file (T66a).
* [x] T118 tool: `read` reads one symbol by name (T66b).

## H6. Efficient reading for cheap models

T66 was split into T117 (`outline`) and T118 (`read` with `symbol`), both done. `refs`, the repo map and the multi-path `outline` of the old T116 text are dropped until outline adoption is measured (D-036). Large-file truncation and description changes continue as P-wave 3 (T136–T139), gated by eval.

## P. Core polish (docs/plan-core-polish.md)

> The T119, T147 and T148 block is lifted (D-044): the gate runs `torno-stable sandbox -- make check`. N2 diffs still get a strong review.

Executors (Edu): Sonnet writes code only in T119, T128, T131, T134, T140, T143 and T144. Every other task goes through `scripts/run-task.sh --model coder` on `torno-stable`, with spec, diff review and close by the orchestrator. A task torno fails twice goes to Sonnet, with the reason logged in docs/decisions.md. If `make check` passes and only the turn limit failed, the orchestrator reviews the diff itself and does not escalate (D-046).

Goals, paths, done criteria, risk, executor and turns per task are in docs/plan-core-polish.md §4. Decisions D-030 to D-044 (D-030, D-038 and D-041 accepted by Edu on 2026-12-07).

Wave 0, security:
* [x] T119 shell: tmpfs over all of /run (D-Bus, Docker escapes), private /tmp, socket env stripped (D-031). N2, Sonnet.
* [x] T147 cmd/torno: `torno sandbox -- CMD` runs one command in the sandbox without network (D-044, after T119). N2, torno.
* [x] T148 scripts+hook: run-task gate, close-task and pre-push run `torno-stable sandbox -- make check` (D-044, after T147). N2, torno.

Wave 1, contract and correctness:
* [x] T121 headless: contract v1 events and counts (D-035). N1, torno.
* [x] T122 cmd/torno: setup errors as results, exit 64/130, build version in meta, help in sync (after T121). N1, torno.
* [x] T123 config: project layer only lowers max_turns, XDG_CONFIG_HOME, example in sync (D-043). N1, torno.
* [x] T124 agent: end record with totals, exported streak constants (D-039). N1, torno.
* [x] T125 llm+agent: denied tool results are typed (after T124). N1, torno.
* [x] T126 eval: "1 run" plural, torno version in banner and JSONL (D-037). N0, torno.
* [x] T127 scripts: alphanumeric task ids, evals use the tree's binary. N1, torno.
* [x] T143 ci: split jobs, govulncheck on main and weekly, darwin build check (D-040, D-034). N1, Sonnet.
* [x] T151 eval: TestParallelRespectsPerModelLimit is flaky on CI (timing overlap); make it deterministic. N0, torno.
* [x] T149 scripts: run-task preamble says to stop when make check passes and the spec is covered (D-046). N1, torno.

Wave 2, permission model v2 (D-030):
* [x] T131 shell: plan profile mounts the working directory read-only. N2, Sonnet.
* [x] T128 permission: profiles plan/ask/edit, bash auto-allowed inside the sandbox when the network is off (after T119, T131). N2, Sonnet.
* [x] T129 config+cmd/torno+torno-eval+scripts: wire profiles in one step, `edit` in run-task and eval, supersede D-029 (after T128, T122, T123). N1, torno.
* T130 merged into T129.
* [x] T132 builtin bash: explain sandbox failures to the model (D-032). N1, torno.
* [x] T133 headless: per-profile denial hint, streak constants (after T129, T124). N1, torno.
* [x] T134 permission: delete code that only served acceptEdits auto-allow (after T128, T129). N2, Sonnet.
* [x] T135 docs: profiles everywhere (after T134). N0, torno.

Wave 3, reading tools, each gated by an A/B eval (D-036):
* [x] T136 eval: three large-file scenarios and a baseline (docs/eval.md). N0, torno.
* [x] T137 builtin read: truncate unguided large reads with an outline/symbol hint (after T136). N1, torno. A/B failed for coder: not merged (docs/eval.md, branch t137-read-hint).
* [x] T138 builtin: outline, symbol and bash descriptions v2 (after T137). N1, torno. A/B neutral: not merged (D-050).
* [ ] T139 (deferred, D-050) agent prompt and run-task preamble aligned (after T138). N1, torno.
* [x] T150 eval+agent: measure turns after the first green make check (measurement on main, `turns_after_green`; median 1 in the baseline, no fix needed); fix in the prompt or the loop (D-046, after T149). N1, torno.

Wave 4, eval that separates models (D-037):
* [x] T140 eval: four scenarios from real torno commits. N0, Sonnet.
* [x] T141 study: Exercism Go through Aider polyglot, decision entry only. N0, Sonnet. D-049.
* [x] T153 eval: import 10 Exercism Go exercises as scenarios (D-049). N0, torno.
* [x] T142 full re-eval on the tree's binary (after waves 2–3, T140). N0, Edu/Sonnet. Results in docs/eval.md.

Wave 5, release and cleanup:
* [x] T144 release: CHANGELOG, release workflow, install docs; Edu tags v0.1.0 (D-041). v0.1.0 tagged by Edu. N1, Sonnet.
* [x] T145 builtin+cmd: stop backing up files (D-038, if accepted). N1, torno.
* [x] T146 session+checkpoint+agent: delete snapshots and checkpoints (after T145, T125). N1, torno.

Later:
* T120 moved to milestone F.

## F. Friction (docs/plan-friction.md)

Wave 1 (parallel):
* [x] T156 edit: on old_string not found, return the closest lines; tolerant match only for whitespace and only if unique (F2). N1, torno.
* [x] T157 builtin: read-before-write error carries the file content and marks it read (F3). N1, torno.
* [x] T158 study: is the stream-idle-timeout scenario ambiguous? (F6). N0, torno.
* [x] T159 measure: turns and cost after the first green check, per scenario and model (F5; the fix is Edu's decision). N0, torno.

Wave 1b:
* [x] T160 scratch /tmp for file tools and sandboxed bash, semantics chosen by Edu (F1, after T156, T157). N2, Sonnet.
* [x] T161 eval: stream-idle-timeout: widen the one load-sensitive timing margin (T158 verdict: model limit, not ambiguous) (F6). N0, torno.
* [x] T165 eval: turns_after_green ignores vacuous greens (no test files, masked FAIL, build errors). N1, torno.

Wave 2:
* [x] T120 shell: seccomp filter inside bwrap: AF_UNIX, io_uring, namespaces, mount (F4, D-031, after T160). N2, Sonnet.

Close:
* [x] T166 docs: close wave 1 (tasks, D-052 to D-056, edit flow). N0, torno.
* [x] T167 docs: close waves 1b and 2 (D-057 to D-059, sandbox diagram). N0, torno.
* [x] T162 re-eval of the affected scenarios (paid, Edu's OK). N0, lead.
* [x] T163 docs: polish-impact before and after (after T162). N0, torno.
* [x] T164 release: CHANGELOG for v0.2.0; Edu tags (D-033, D-041). N1, torno.

## N. Network egress through a proxy (docs/ideas/network-proxy.md, D-060, D-061)

Done before the milestone:
* [x] T168 shell: strip git repository-location variables in the sandbox. N1, torno.
* [x] T169 builtin bash: explain seccomp denials in the sandbox note. N1, torno.
* [x] T171 agent: say the permission profile in the workspace note. N1, torno.
* [x] T174 design: egress proxy with domain allowlist, transport by fd passing over an inherited socketpair. N0, Sonnet.

Tasks (one branch and one commit each):
* [x] T175 netproxy: policy (allowlist match, host normalisation, denied address classes incl. private ranges, host-interface check, dialer re-check). N2, Sonnet.
* [x] T176 netproxy: CONNECT server (limits, deadlines, errors, tunnel). N2, Sonnet (after T175).
* [x] T177 netproxy: fd transport on Linux (host receiver with fd checks, sandbox relay). N2, Sonnet (after T176).
* [x] T178 shell: bwrap wiring (socketpair, hidden relay subcommand, proxy env), real-bwrap tests. N2, Sonnet (after T177; lead reviews hardest).
* [x] T179 config: `network_allow` key, project layer narrows only, load errors, example config, cli-contract. N1, torno (parallel with T175 to T178).
* [x] T180 permission and wiring: bash auto-allowed when the proxy is active, plan without network, docs. N2, Sonnet (after T178, T179).
* [x] T181 visibility: slog records and the denial note in the tool result, no contract change. N1, torno (after T178).

## M. Measurement (docs/plan-measurement.md)

* [x] T194 agent: budget note: at 80% of max_turns or max_cost, one line appended to the next tool result telling the model what is left and to finish, leave a verifiable state and summarize; measured with an eval at a deliberately low turn limit, with and without the note (docs/decisions.md D-069). N1, torno.
* [x] T195 eval: the three new scenarios (T186-T188) passed 12/12 on coder and glm-flash; make them harder or add harder ones so the eval separates models. N1, torno.
* [x] T196 cli: run metrics in the result JSON (model_ms, tool_ms, tool calls and errors per tool, retries, fallback, budget note) (D-070). torno.
* [x] T197 scripts: task metrics as git trailers on the task commit (D-070). torno.
* [x] T199 docs: run metrics and budget note flow in docs/architecture.md. torno.
* [x] T200 watch: torno-watch, read-only viewer for sessions and stream-json (covers T172, T173; D-071). torno.
* [x] T201 scripts: close-task rebuilds torno-watch. torno.
* [x] T202 watch: UX review of torno-watch: header and aligned columns, eval runs titled by the prompt's first line or scenario instead of /tmp/torno-eval-N, grouping by eval batch or task with totals, active sessions first and highlighted, a short reason for error endings, flags accepted after the ID. First torno uses it on real sessions and proposes, then Edu picks, then torno implements. torno.
* [x] T203 release: CHANGELOG [Unreleased] for T194-T201 (budget note, result metrics, commit trailers, torno-watch, harder scenarios), then Edu tags v0.4.0. Next session, first. torno.
* [x] T204 eval: larger run on the hard scenarios with more models (coder, glm-flash, qwen, gemini) to fix the cheapest model per verified task; recheck the budget note (D-072). About $2-3, needs Edu's OK. After T203.
* [x] T205 netproxy: flaky TestReceiveInFlightCap waits for the last callback. torno.
* [x] T207 study: a fresh Opus session researches the state of the art in LLM and agent evaluation (SWE-bench Verified method, pass@k and run variance, confidence intervals for small A/B samples, contamination, trajectory analysis, online evals from real use) and reviews ours (eval harness, logstats, cost-per-task, session format, commit trailers, D-069 to D-073); output docs/ideas/eval-strategy.md with prioritized recommendations, value and cost each. Research only. Opus tokens: Edu launches it.
* [x] T209 audit: size and dead code across the repo (pillar 4); report in docs/ideas/, no code changes. torno.
* [x] T210 eval: labelled rows and `--reps` (R1-R2). torno.
* [x] T211-T214, T217-T220 eval: discriminating scenarios (R4). torno.
* [x] T215 eval: compare with paired bootstrap CI (R3). torno.
* [x] T216 docs: outside review fixes (D-074). torno.
* [x] T221 eval: smoke tier and inconclusive verdicts (R5). torno.
* [x] T222-T225 eval: four more discriminating scenarios. torno.
* [x] T226 docs: Edu's direction for milestone M (D-075 to D-077). Documentation only. torno.
* [x] T227 study: audit of all model-facing text (system prompt, workspace note, tool descriptions, errors and denial notes, budget note, compaction prompt, run-task preamble, AGENTS.md) against the code and the decisions; findings classed FALSE, CONTRADICTION or IMPROVEMENT; output docs/ideas/prompt-audit.md. Sonnet.
* [x] T228 fix: one commit correcting every FALSE and CONTRADICTION from T227 (after T227). Sonnet.
* [x] T229 study: scenario sources table docs/ideas/scenario-sources.md, replay of task history against deterministic mutations. torno.
* [x] T230 eval: scenario generator from the chosen source (after T229). torno.
* [x] T231 eval: 3 or 4 deliberately ambiguous scenarios (prerequisite of D-076). torno.
* [x] T232 scripts: cheat detection in run-task.sh, diff of test files and of files outside the spec's paths, a pass with a cheat does not count (R11). torno.
* [x] T233 eval: calibration pilot, about 180 runs, about $4, Edu's explicit OK first. torno.
* [x] T235 fix: the workspace note must be true per profile (ask and plan), found by Edu after T228. torno.
* [x] T236 eval/mutate: bug reports in generated prompts name the failing test, built from `go test -json` output. torno.
* [x] T237 eval: split the scenarios into eval/tasks/dev/ and eval/tasks/heldout/ (eval hygiene). torno.
* [x] T238 study: held-out privacy (OpenRouter `data_collection` deny and `zdr`) and public Go benchmarks as a source; docs/ideas/eval-privacy.md. Sonnet.
* [x] T239 eval: scenario metadata `meta.toml` (creation date, tier, canary) and the canary in all four places. torno.
* [x] T240 eval: mutation calibration: single-site mutants of internal/permission and internal/tool/builtin are too easy; mutation is not a held-out source (D-081). torno.
* [x] T241 fix(eval): read the final message only from the result line, so tool events with a `result` object no longer fail the parse. torno.
* [x] T242 test(eval): three hard scenarios (interval-set, expr-eval, dep-resolver); calibration in D-080. Sonnet.
* [x] T243 refactor: one internal/cli package for the CLI helpers of the three binaries (size audit, D-075). torno.
* [x] T244 chore: close milestone M with the calibration results (D-078 to D-081). torno.
* [x] T245 study: why each of the 28 failed calibration-pilot runs failed (12 MB of session logs, verify output as ground truth); output docs/ideas/pilot-failures.md with cause codes and the hypotheses to measure. torno.
* [x] T246 fix(agent): a response cut by max tokens is recoverable: drop the incomplete tool call, tell the model to write files in pieces, continue; end after 2 consecutive truncated turns. torno.
* [x] T247 fix(eval): remove the lru-ttl-cache prompt ambiguity: state that a Set replacing an expired entry reports ReasonReplaced, only Get reports ReasonExpired. torno.
* [x] T248 scripts: gate fixes: an eval smoke check when the diff touches eval code, and the stray-name rule skipped under eval/tasks/. torno.
* [x] T249 config: coder is the default model, glm-flash its fallback, fallback price ceiling $0.50 (D-082). torno.
* [x] T250 eval: target subsets (`--subset turns`, `--subset edges`) for the hypotheses of milestone I, and compare --subset. torno.

## Public (docs/plan-public.md)

The pre-flip audit and the work that made the repository public (D-085). T254 and T255 stay open in milestone I.

* [x] T252 audit: read-only pre-public audit of the history (289 commits), secrets, licenses, the heldout scenarios, workflows and internal files; output docs/plan-public.md. lead.
* [x] T253 eval: retire the 4 heldout scenarios to dev before the repo goes public (git mv, Names, drop Heldout and its tests and README, Makefile wildcard). torno.
* [x] T256 docs: scrub personal paths and internal files before going public (docs, .gitignore, opencode.json, eval/mutate testdata). torno.
* [x] T257 docs: MIT license, THIRD_PARTY_NOTICES.md with the dependency licenses, README License section. torno and lead (.github/).
* [x] T258 docs: public-facing docs: SECURITY.md, a short CONTRIBUTING.md and a README status note. torno.
* [x] T259 ci: run on fork pull requests and pin actions by SHA; job-level permissions and the release write permission. lead.
* [x] T260 chore(agents): drop the personal lead profile from the public tree and reword AGENTS.md. lead.

## I. Measured improvement (docs/plan-improvement.md)

* [ ] T254 eval: heldout tooling: `TORNO_HELDOUT_DIR` in new-scenario.sh and the scenario tests, torno-eval help text, docs (D-083). torno.
* [ ] T255 eval: first heldout batch: the private repository torno-heldout and 12 scenarios written by Sonnet there; calibration about $2. Sonnet.
* [x] T264 chore: record the decisions since v0.4.0 (D-082 to D-086) and open the milestone "measured improvement". torno.
* [ ] T265 eval: new baseline on dev with coder: 57 runs (19 scenarios x 3 reps), about $1.9. torno.
* [x] T266 agent: H1: turn the prompt's stated edge cases and examples into tests before finishing; verdict rejected, not adopted (D-087). torno.
* [x] T267 agent: H2: the spec is the only oracle; verdict no effect, not adopted (D-088). torno.
* [x] T268 agent: the finish tool (D-076); verdict not adopted (D-089). torno.
* [x] T269 fix(agent): the workspace note says bash cannot see host processes. torno.
* [x] T270 agent: the finish tool experiment; verdict not adopted, branch t270 not merged (D-089). torno.
* [x] T271 docs(ideas): classify the coder eval failures (D-090). torno.
* [x] T272 fix(eval): ambiguous verifiers accept a stop stated in prose (D-090). torno.
* [x] T273 fix(eval): semver-range states the range component rules; frozen-legacy rejects the go.mod ignore workaround (D-090). torno.
* [x] T274 feat(scripts): capture eval candidates at task close (D-092). torno.
* [x] T275 fix(security): the sandbox removes protected paths a command creates; .githooks and .mcp.json join the list (D-093). torno.
* [x] T276 feat(eval): compare says what its CI can and cannot see; two-stage bootstrap kept (D-091). torno.
* [x] T277 test(shell): drop the core-dumping SIGSEGV exit status case. torno.
* [x] T278 fix(security): seams fail closed (D-094). torno.
* [x] T279 test(headless): verbose comparison ignores result timings. torno.
* [x] T280 fix(scripts): the gate runs worktree code in the sandbox (D-095). torno.
* [x] T283 fix(security): eval verify.sh runs in the sandbox; $HOME and its ancestors are refused as a sandbox root; project config from the repo root (D-097). torno.
* [x] T284 fix(security): NUL-safe gate paths, grep follows no symlink, verdict runs use a fresh GOCACHE in the sandbox /tmp, sandbox env is an allowlist (D-098). torno.
* [x] T285a fix(security): host cleanup never follows symlinks inside the worktree; one os.Root walk (D-099). torno.
* [x] T285 fix(security): protected names guarded at any depth, deny rules bind bash; the gate fails on deny-rule paths (D-100). torno.
* [ ] T286 feat(cli): optional `--write-scope <paths>`: the worktree is read-only except the scope and the file tools obey it; error "outside the write scope: <path>; allowed: <list>". After a wider spec template (the package's _test.go and testdata by default) (D-102). torno.
* [x] T287 study: how often tasks wrote outside their spec's paths (docs/ideas/write-scope-history.md) (D-102). torno.
* [x] T288 fix(hooks): pre-push never runs make check on the host; refuses when torno-stable is missing and uses a fresh GOCACHE in the sandbox (D-101). torno.
* [ ] Parser simplification (wave 4, needs a paid eval in ask mode): bash in ask mode runs in the read-only sandbox, commands with explicit --allow in the writable one; drop the read-only list and the bash path/symlink logic, keep the subcommand split for deny/ask. torno.

## Backlog (no milestone)

* [x] T172 UX: live viewer for humans (spinner, thinking, main thread, cost) and readable Markdown, as an external script over stream-json, outside the core; concept in docs/ideas/ux-render.md. Needs Edu's call on scope.
* [x] T183 cli+config: startup errors that name XDG_STATE_HOME, say max_retries is required, and say an SSE stream was expected; --help lists XDG_CONFIG_HOME/XDG_STATE_HOME; align --add-dir (docs/ideas/agent-feedback.md). N1, torno.
* [x] T182 netproxy: writable torno-owned module cache in proxy mode (D-066). N2, Sonnet.
* [x] T186 eval: ini-config-merge scenario. torno.
* [x] T187 eval: retry-backoff scenario. torno.
* [x] T188 eval: cli-subcommands scenario. torno.
* [x] T189 study: cost per verified task, docs/ideas/logstats/cost.py and docs/ideas/cost-per-task.md. torno.
* [x] T190 CHANGELOG: unreleased entries since 0.2.0. torno.
* [x] T192 shell: egress proxy refusals logged at INFO, off stderr (D-068). torno.
* [x] T193 scripts: task specs kept in docs/specs/ (D-067). torno.
* T206 watch: the TITLE of run-task sessions shows the run-task prompt preamble; use the spec's first heading line instead (the first line starting with 'T<digits>' or '#' after the preamble). torno.
* T234 cli: `-p -` (prompt from stdin), not part of milestone M. torno.
* T198 tool: `torno-stats`, outside the core: aggregate commit trailers, eval JSONL and sessions into the scoreboard (first try, after fix, escalated) and cost per verified task per model. After a few weeks of trailers. torno.
* [x] T173 UX: list active evals and run-task sessions and follow one live (tail its session JSONL), same external-script shape as T172; note in docs/ideas/ux-render.md. Needs Edu's call on scope.
* [x] T65 choose a mid-tier model: resolved by eval 2026-12-06, no mid tier; coder default, sonnet escalation.
* T64 free tiers (Groq, OpenCode DeepSeek): moved to the harness backlog (D-042).
* T170 superseded by milestone N (network egress proxy, D-060, D-061).

# Tasks

One task = one prompt = one branch = one commit. Status: [ ] pending, [x] done.
Tool: CC = Claude Code (Sonnet), OC = OpenCode (free), Chat = claude.ai (Opus).

## H0. Repository
- [x] T0 Skeleton, CI, and AGENTS.md (manual)

## H1. Provider and read-only loop (docs/design.md §4)
- [x] T1 internal/config: layered TOML and config.example.toml (OC)
- [x] T2 internal/llm: types and Provider and Stream interfaces (CC)
- [x] T3 internal/llm/openai: SSE client, retries, usage, and cost (CC, after T2)
- [x] T4 internal/llm/catalog: model catalog with 24h cache (OC, after T2)
- [x] T5 internal/tool and builtin: Tool, Registry, truncation; read, glob, grep (OC)
- [x] T6 internal/agent: loop, events, cancellation (CC, after T2 and T5)
- [x] T7 internal/ui/headless and cmd/torno: -p mode, slog logs (OC, after T6)
- [x] T9 provider errors: classification, retry policy owned by agent, model fallback (CC)
- [x] T8 Milestone review against the "done" criteria (Chat)

## H2. Writing, bash, and permissions (docs/design.md §4)
Compaction is H3, not here.
- [x] T10 internal/permission: modes (default, acceptEdits, plan, bypass), `Tool(pattern)` rules, order deny>ask>allow, deny from any layer beats allow from another. Done when: table tests per mode and per layer order. (CC, after T1)
- [x] T11 permission: compound bash parsing with mvdan.cc/sh/v3 + built-in read-only list (ls, cat, pwd, git status/diff/log). Done when: `git status && git push` with deny `Bash(git push *)` is Deny; `sh -c` limitation documented. (CC, after T10)
- [x] T12 permission: protected paths (.git/, .torno/), outside-cwd always Ask; `permission.Checker` adapted as the agent `Before` hook (single point); `PermissionRequest` event; in `-p` Ask becomes Deny with reason to the model; `[permissions]` in config. Done when: agent test with fake provider sees the denial as `Result{IsError}`. (CC, after T10, T11)
- [x] T13 builtin `edit` (exact replace; error on 0 or >1 matches) and `write`: file must have been read earlier in the session; fail if changed on disk since that read (mtime/hash); preserve CRLF/LF; atomic write (temp+rename); `PermissionKey`; inject a 1-method `Snapshotter` called before writing. Done when: table tests for success, ambiguous, missing, unread, stale, CRLF kept, rename atomicity, snapshot called before write. (CC, after T5)
- [x] T14 `Shell` interface `Run(ctx, Cmd{Command, Dir, Timeout, Env}) (Result{Output, ExitCode, TimedOut}, error)` + `bash` tool: Setpgid, kill whole process group on timeout/cancel, stdin closed, truncated output. Done when: tests for timeout and cancel kill grandchildren, stdin closed, huge output truncated, no leaked goroutines. (CC, after T5)
- [x] T15 internal/instructions: load AGENTS.md (global ~/.config/torno/AGENTS.md, then repo root down to cwd; root = first dir with .git, no repo = cwd only; 32 KiB cap, truncate + warn) into `SystemPrompt`. Done when: test with temp tree. (OC, after T6)
- [ ] T16 internal/session: JSONL with `"v":1` and `type`, write/read, ids. Done when: roundtrip test; future-version line tolerated. (CC, after T2)
- [x] T17 session: `Snapshotter` implementation, file backup before edit/write, tied to the session. Done when: after an edit the original is restorable. (CC, after T13, T16)
- [x] T18 agent+session: persist turns, resume, repair interrupted session (tool_calls without result). Done when: test cuts mid-turn and resumes with valid history. (CC, after T16)
- [x] T19 cmd/torno: flags `--allow`, `--permission-mode`, `--resume`, `--continue`; session id in json output. `--continue` picks the newest session in the project dir and must check that the meta `cwd` matches (`session.Dir` can collide: `/a-b` vs `/a/b`). Done when: flag tests and `make check`. (OC, after T12, T14, T18)
- [x] T19b Fixes from an external review, each with a test: shell env stripped of secrets; read-only bash with dynamic args or non-command statements asks, path args outside root ask and honour Read deny; openai `end()` flushes calls, `content_filter` fatal; tool input checked against schema (required + basic types) and counted as malformed; synthetic assistant `[interrupted]` after error/cancel and in Repair; English truncation markers, discarded-attempt usage summed, case-insensitive `pathTools`. Done when: tests and `make check`. (CC, after T19)
- [x] T20b External review fixes, each with a test: snapshot index truncates to valid prefix, syncs every append, errors on corrupt non-final line; preserve a completed tool result on later cancellation and mark it "(run cancelled afterwards)", while cancelled bash says "cancelled; the command may have partially run"; Repair drops orphan tool messages; document that FileState resets on resume; strip *_PASSWORD, *_PASS and *_URL values containing "@" from shell env. Done when: tests and `make check`. (Chat, after T19b)
- [x] T20a Permission review fixes: shell write redirects checked via `decide("write", ...)`; normalize Bash rule words (unquoted, strip `command`/`env VAR=`/binary path, git global flags); drop read-only on braces, `~user`, unresolvable globs, and check `--opt=value` paths; protect `AGENTS.md`, `CLAUDE.md`, `.envrc`, `.github/workflows`, `.vscode` (incl. via symlinks); trailing `" *"` in `wildcard` matches zero args; document best-effort deny and `go test *` implications in `docs/design.md`. Done when: tests and `make check`. (after T19b)
- [x] T20b Bash rule matching: git global options skipped generically (any `-` word before the subcommand), allow rules match the path-qualified binary only (`./git` does not inherit `Bash(git *)`). Done when: tests and `make check`. (after T20a)
- [ ] T20 H2 review against "done" criteria + e2e with fake provider: fix broken test with `--allow "Bash(go test *)"`, deny blocks `git push` after `&&`, interrupted session resumes. (Chat, after all)

Order: T10, T11, T12 | T13, T14, T15, T16 in parallel after their deps | T17, T18 | T19 | T20.

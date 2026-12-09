# Changelog

All notable user-visible changes to torno are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Security

- Protected paths now include `.githooks` and `.mcp.json`, and live in one list (`internal/protect`) shared by the permission layer, the bash sandbox and the task gate.
- A sandboxed bash command that creates a protected path at the root of the working directory (`CLAUDE.md`, `.envrc`, `.githooks/pre-push`, `.github/workflows/x.yml`, ...) no longer leaves it on the host: the path is removed when the command ends and the result is an error that says so (T275).
- The task gate of `scripts/run-task.sh` fails a diff that touches a protected path unless the spec's `paths:` names it explicitly (T275).

## [0.4.0] - 2026-12-08

### Added

- A budget note when a run reaches 80% of `max_turns` or `max_cost`: one line appended to the next tool result says what is left and asks to finish, leave a verifiable state and summarize (T194, D-069, D-072).
- Run metrics in the result JSON: `model_ms`, `tool_ms`, `num_tool_calls`, `num_tool_errors`, `tool_calls` per tool, `num_retries`, `model_fallback` and `budget_note` (T196, D-070).
- `torno-watch`, a read-only viewer for sessions and live `stream-json` runs, listing the runs grouped with totals and the active ones first (T200, T202, D-071).
- Held-out eval scenarios: `eval/tasks/heldout/`, separate from `eval/tasks/dev/`, never inspected or tuned against (T237, D-078).
- Scenario metadata: every scenario ships a `meta.toml` with its creation date, its tier and a canary that also appears in `prompt.md`, `verify.sh` and one `solved/` source file (T239).
- Cheat detection in the task gate: `scripts/run-task.sh` fails a run that modified or deleted a test file the spec did not list (T232).

### Changed

- Harder eval scenarios: `ini-config-merge`, `retry-backoff` and `cli-subcommands` separate the models (T195).
- The note that opens the first user message is true per profile: in `ask` and `plan` it no longer promises a scratch `/tmp` or a network that a `-p` run cannot use (T228, T235).
- Eval scenarios: `interval-set` separates the models, while `expr-eval` and `dep-resolver` move to the smoke tier with `csv-dialect` and `ini-config-merge` (T242, D-080).

### Fixed

- `torno-eval`: the final message is read only from the result line, so a tool event whose `result` is an object no longer fails the run (T241).

## [0.3.0] - 2026-12-08

### Added

- Network access from the bash sandbox through an egress proxy with a domain allowlist: `network_allow` in the user config lists hosts, `*.suffix`, `host:port` and IP literals, port 443 by default. HTTPS through `CONNECT` only; the sandbox keeps its own network namespace, with loopback and no resolver, and loopback, private, link-local, multicast, reserved and cloud metadata addresses are always refused. A project config can only narrow the list, `plan` never gets the network, `torno sandbox` keeps none, and a refusal reaches the model as one line in the bash result. See D-060 to D-065.
- In proxy mode, Go modules download into a torno-owned cache, `$XDG_CACHE_HOME/torno/gomod`, writable from the sandbox; the user's own module cache stays read-only. Allow `proxy.golang.org` and `sum.golang.org` for it.
- The note that opens the first user message states the permission profile: `plan` is read-only, `ask` needs approvals a `-p` run cannot give, and `edit` allows edits in the working directory and says whether non-read-only bash is auto-allowed or denied.
- The sandbox note explains a seccomp denial: an `EPERM` or `ENOSYS` line naming socket, unix, io_uring, unshare, setns, mount, pivot_root, namespace or clone adds that unix sockets, io_uring, new namespaces and mount are blocked. A bare `EPERM`, as from `chmod`, does not.

### Fixed

- Inside the sandbox, git repository-location variables are stripped: the ones `git rev-parse --local-env-vars` lists (`GIT_DIR`, `GIT_INDEX_FILE` and the rest), plus `GIT_CONFIG_KEY_*` and `GIT_CONFIG_VALUE_*`, so a git hook no longer makes git inside the sandbox point at the host repository.
- Clearer startup and provider errors: a state directory that cannot be created names the directory and says `XDG_STATE_HOME` moves it, a provider without `max_retries` says the field is required, and a 200 response that is not an event stream fails with "expected an SSE stream" and its `Content-Type` instead of a bare unexpected EOF. `--help` lists `XDG_CONFIG_HOME` and `XDG_STATE_HOME`.

## [0.2.0] - 2026-12-07

### Added

- A per-session scratch `/tmp`, shared by the file tools and the sandboxed bash, so a file written by one is visible to the other. Only with the bwrap sandbox.
- A seccomp filter for every sandboxed command on amd64 and arm64: no `AF_UNIX` sockets, no `io_uring`, no new namespaces or mounts. On another architecture the sandbox still runs, without the filter, with one warning.

### Changed

- `edit`: when `old_string` is not found, the error shows the closest lines and whether `new_string` is already present, and a match that differs only in trailing whitespace or indentation is applied when it is unique.
- The read-before-write error of `edit` and `write` includes the file's content and marks it read, so the retry needs no read.
- `torno-eval`: `turns_after_green` no longer counts vacuous greens such as "no test files".
- The `stream-idle-timeout` scenario has a wider timing margin.

### Security

- Inside the sandbox, programs that need unix sockets now fail: the seccomp filter denies `socket(AF_UNIX)` with `EPERM`.

## [0.1.0] - 2026-12-07

First release. Linux only: the OS sandbox is bubblewrap on Linux.

### Added

- Headless runs: `torno -p "task"` with `text`, `json` or `stream-json` output, semantic exit codes (0, 1, 2, 3, 4, 5, 64, 130) and per-run token and dollar totals.
- `stream-json` contract v1: one JSON event per line (`text_delta`, `reasoning_delta`, `tool_call_start`, `tool_result`, `usage_update`, `compacted`, `retry`, `model_fallback`, `permission_request`, `error`), a `system`/`init` line with the session id and path, model, permission profile, working directory and version, and a final `result` object with `num_turns`, `num_denials`, `num_compactions` and `session_path`.
- `torno sandbox -- CMD`: run one command inside the bash sandbox (working directory writable, the rest read-only, no network) and exit with the command's own status. The same sandbox the `bash` tool uses.
- `torno models`: browse the model catalog and the configured aliases, read-only.
- Tools: `read` (a whole file or one symbol by name), `glob`, `grep`, `edit`, `write`, `bash` and `outline` (symbols with their line ranges).
- Permission profiles `plan`, `ask` and `edit`, `--allow RULE` rules, `--add-dir` for extra read-only directories, and protected paths (`.git/`, `.torno/`, `.claude/`, `AGENTS.md`, `CLAUDE.md`, `.envrc`, `.github/workflows`, `.vscode`) that always ask.
- Layered TOML config: embedded defaults, user config, a restricted project `.torno/config.toml`, then flags. Model aliases with fallback chains, per-model `reasoning_effort`, `max_turns`, `max_cost`, `allow_paid_fallback` under a price ceiling, a compaction threshold and `[permissions]` rules.
- Sessions: append-only JSONL under `$XDG_STATE_HOME`, `--resume <id>` and `--continue`, an end record with the reason and the run totals, and repair of a turn interrupted mid-tool.
- Project instructions: the global `AGENTS.md` and every `AGENTS.md` from the repo root down to the working directory are loaded into the system prompt.
- Automatic compaction near the model's context window, configurable threshold, with the summary kept in the session under a `Summary of the conversation so far:` prefix, plus one compact-and-retry on a context-length rejection.
- Provider handling: SSE streaming with retries and classified errors (429, 5xx, mid-stream stall, invalid payload, context length), fallback chains between aliases, and paid fallback only when enabled and under $0.40 per 1M output tokens.
- `-v` / `--verbose`: one compact line per event on stderr, never on stdout.
- `torno-eval`: the evaluation harness, with bundled Go scenarios, hidden checks, parallel runs, JSONL and a summary table.
- `torno --version` and hand-written `--help`.

### Changed

- Permissions: profiles are now `plan` (read-only, bash in a read-only sandbox), `ask` (default; edits and non-read-only bash ask) and `edit` (edits and bash run without asking, inside the sandbox). They replace the old `default`, `acceptEdits`, `plan` and `bypass` modes; an old name is a usage error on the flag (exit 64) and a setup error in the config. Breaking change.
- Configuration: the user config is read from `$XDG_CONFIG_HOME/torno/config.toml`, and the project layer may only lower limits (extra deny/ask rules, `max_turns`, mode `plan` or `ask`, `default_model`, and new aliases on providers that already exist).
- Denial reasons, help text, usage errors and error messages are plain English and name the rule that decided a call.
- A setup that cannot run the sandbox fails before the first model call, as a result object and a clear message.

### Removed

- File backups and checkpoints: no `<session>.backups` directory, no per-turn checkpoints and no snapshot/restore API. Git and the worktree are the undo.
- The `bypass` mode and the automatic `acceptEdits` allowances.

### Security

- Bash runs under `bwrap --unshare-all`: writes only in the working directory and `/tmp`, protected paths read-only, network off unless `sandbox_network = true`. Without a usable bwrap torno refuses to start unless the user config opts out with `sandbox = "off"`.
- The sandbox hides `/run` (D-Bus and container sockets) and gives the command a private `/tmp`.
- Socket environment variables are stripped from the shell (`DBUS_SESSION_BUS_ADDRESS`, `SSH_AUTH_SOCK`, `GPG_AGENT_INFO`, `XDG_RUNTIME_DIR`, `DISPLAY`, `WAYLAND_DISPLAY`), together with secrets: `PGPASSWORD`, `MYSQL_PWD`, `CDPATH`, any `*_KEY`, `*_TOKEN`, `*_SECRET`, `*_PASSWORD`, `*_PASS`, `*_APIKEY`, `*_CREDENTIALS`, and `*_URL` values carrying credentials.
- Permission rules are checked on resolved paths, so a symlink out of the working directory still asks or denies, and shell words, redirects, wrapper commands and file operations (`rm`, `mv`, `cp`, `mkdir`, `touch`) are decided before bash runs.

[Unreleased]: https://github.com/edunavata/torno/compare/v0.4.0...HEAD
[0.4.0]: https://github.com/edunavata/torno/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/edunavata/torno/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/edunavata/torno/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/edunavata/torno/releases/tag/v0.1.0

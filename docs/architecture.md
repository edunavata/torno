# Architecture

The state of the code at 2026-12-07 (HEAD 97cf7b9). The "why" lives in docs/design.md and docs/decisions.md, the external contract in docs/cli-contract.md. Planned changes are marked → with their D-entry.

## Package graph

Only module-internal imports are shown. An arrow means "imports".

```mermaid
flowchart TD
    cmd_torno["cmd/torno: flags, wiring, models subcommand"]
    cmd_eval["cmd/torno-eval: flags, wiring"]
    eval["internal/eval: scenario runner (spawns torno -p)"]
    headless["internal/ui/headless: -p output, exit codes, -v"]
    perm["internal/permission: modes, rules, bash parser"]
    agent["internal/agent: loop, retry, fallback, compaction, events"]
    session["internal/session: JSONL, lock, repair, backups"]
    builtin["internal/tool/builtin: read outline grep glob edit write bash"]
    tool["internal/tool: Tool, Registry, truncation"]
    shell["internal/shell: Local, Bwrap"]
    openai["internal/llm/openai: the only HTTP client"]
    catalog["internal/llm/catalog: model list, prices, 24h cache"]
    llm["internal/llm: Message, Provider, errors"]
    compact["internal/compact"]
    misc["config, instructions, id, checkpoint, llm/backoff: leaves"]

    cmd_torno --> headless & perm & agent & session & builtin & openai & catalog & shell & misc
    cmd_eval --> eval
    eval --> llm
    headless --> agent
    perm --> agent & tool
    agent --> compact & tool & catalog & llm
    session --> compact & llm
    builtin --> tool & shell
    tool --> llm
    openai --> llm
    catalog --> llm
    compact --> llm
```

Rules (AGENTS.md):
- `agent` imports neither `ui/*` nor `llm/openai`.
- `llm/openai` is the only package with `net/http` outside tests.
- `ui/*` consumes agent events and never the reverse.
- `permission` plugs into `agent` through the `Before` hook (`permission/hook.go`), so it imports `agent` and not the other way round.
- `cmd/torno/models.go` (the table renderer) and `cmd/torno-eval/main.go` hold presentation code beyond plain wiring. This is accepted: it is subcommand output with no other consumer.

## Data flow of one run

```mermaid
sequenceDiagram
    participant C as cmd/torno
    participant H as ui/headless
    participant A as agent
    participant P as llm/openai
    participant X as executor + permission
    participant T as tool (bash → shell.Bwrap)
    participant S as session (JSONL)
    C->>C: load config layers, catalog, AGENTS.md, pick shell (bwrap or refuse)
    C->>S: create or open + lock + repair
    C->>H: Run(prompt)
    H->>A: Run(ctx, prompt) → event channel
    loop until stop, budget, loop, denied streak, cancel
        A->>A: compact if ≥ threshold of the window
        A->>P: stream request (system + tools cached, workspace note in 1st user msg)
        P-->>A: deltas, tool calls, usage (retry / fallback decided in agent/retry.go)
        A->>S: message + usage lines
        A->>X: each tool call: schema check → Before hook (allow/ask/deny)
        X->>T: run
        T-->>A: Result (errors are results, never Go errors to the loop)
    end
    A->>S: end line (reason, turns)
    A-->>H: TurnEnd
    H-->>C: result object + exit code
```

- **Retries and fallback** are decided in one place, `agent/retry.go` `decide`:
  - Transient errors: up to `max_retries` with backoff.
  - Pool saturated: one retry after 2 s.
  - Rate limit: `max(backoff, Retry-After)`, or fallback when the reset is more than 60 s away.
  - Out of credits: fallback only to a free model.
  - Model unavailable: fallback.
  - Context length: compact once, then resend.
  - Tool calls are never retried. A failed tool is a result the model sees.
- **Run guards** (`agent/agent.go`):
  - 3 consecutive malformed calls: error.
  - 3 identical failures: `loop_detected`.
  - 5 consecutive denials: `denied_streak`.
  - The cost budget is checked before each model call.
  - The compaction summary call is not a turn.
- **Prompt caching:** system prompt and tool specs are byte-stable (no date, cwd or id). The working directory opens the first user message (`agent.WorkspaceNote`). Usage carries cached tokens. The session id is sent for provider-side caching.

## Permissions and sandbox (today)

```mermaid
flowchart TD
    call["tool call"] --> schema{"schema ok?"}
    schema -->|no| mal["malformed result"]
    schema -->|yes| check["permission.Checker.Check"]
    check -->|bash| parse["mvdan.cc/sh: subcommands, redirects, wrappers"]
    parse --> rules["deny > ask > allow; protected paths; outside cwd; read-only list; file-op narrowing"]
    check -->|path tools| paths["resolved path vs rules, root, --add-dir, protected"]
    rules --> dec{"allow / ask / deny"}
    paths --> dec
    dec -->|ask in -p| deny["denied + hint"]
    dec -->|allow| run["tool runs; bash inside bwrap"]
```

- **The sandbox** (`shell/bwrap_linux.go`):
  - Host `/` is read-only; `/dev` and `/proc` are fresh.
  - The working directory is writable, with its protected paths re-bound read-only.
  - `/run` (and `/var/run`, when it is a real directory) is an empty tmpfs: no host sockets (user D-Bus, Docker). With `sandbox_network = true`, the file `/etc/resolv.conf` resolves to is bound back read-only when it lives under `/run`.
  - `/tmp` is a private tmpfs per command; the working directory and any `--add-dir` under `/tmp` are bound back after it.
  - The Go build cache is a host directory, `<user cache dir>/torno/go-build`, writable and bound at its own path (`GOCACHE` points to it). Without it, the cache lives in the private `/tmp` and does not persist.
  - `DBUS_SESSION_BUS_ADDRESS`, `SSH_AUTH_SOCK`, `GPG_AGENT_INFO`, `XDG_RUNTIME_DIR`, `DISPLAY` and `WAYLAND_DISPLAY` are removed from the sandbox environment (D-031).
  - `$HOME` is an empty tmpfs except the working directory, `--add-dir`, GOROOT/GOMODCACHE, worktree git dirs and PATH entries (D-028).
  - `--unshare-all`, with `--share-net` only when `sandbox_network = true`.
  - `--new-session` and `--die-with-parent`.
  - The run-task gate, close-task and the pre-push hook run `make check` on the host (→ `torno sandbox --`, D-044).
- **Without usable bwrap,** torno refuses to start unless the user config says `sandbox = "off"` (D-016).
- → D-030 replaces modes with profiles (`plan`, `ask`, `edit`): in `plan` and `edit`, bash runs inside the sandbox without asking, and the parser keeps only rule matching, compound splitting and the `ask` read-only list.

## Configuration

- Layers: embedded `internal/config/config.example.toml` < `~/.config/torno/config.toml` < `.torno/config.toml` < flags.
- The project layer can add deny/ask rules, set mode `default` or `plan`, set `default_model`, add new aliases on known providers, set `max_turns` (→ lower only, D-043) and lower `max_cost`. Anything else is a load error.

## Session format

- **File:** one JSONL file per session at `$XDG_STATE_HOME/torno/sessions/<dir>/<id>.jsonl`.
- **Lock:** an exclusive `flock` while open (`ErrInUse`).
- **Line format:** `{"v":1,"type","id","parent_id","time","data"}`.

| type | data |
| --- | --- |
| `meta` | `torno` (version, → real build version), `model`, `cwd` |
| `message` | `llm.Message`: role, content, reasoning, tool calls, tool_call_id, is_error (never sent to the provider), model, provider data |
| `compaction` | `summary`, `keeps_from` (line id of the first kept message) |
| `usage` | `turn`, `model`, `input_tokens`, `output_tokens`, `cached_tokens`, `cost_usd` |
| `end` | `reason`, `turns` (→ totals, D-039) |

- **Resume:** replays the messages after the last compaction. Repair closes tool calls that have no result, and adds a synthetic `[interrupted]` assistant message.
- **Backups:** `<id>.backups/` with `index.jsonl` copies each file before edit/write; nothing restores them (→ removed, D-038).

## Evaluation

- `torno-eval` runs `torno -p --output-format stream-json` per scenario × model in a temporary git copy of `eval/tasks/<name>/repo`.
- It reads the final result line, then runs `verify.sh`, which writes the hidden `TestHidden*` tests and runs `go test` with `GOPROXY=off`.
- Output is JSONL per run plus a summary table on stderr.
- Runs go in parallel: `-j` and `--per-model`.

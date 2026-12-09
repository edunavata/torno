# Architecture

The state of the code as of the current main. The "why" lives in docs/design.md and docs/decisions.md, the external contract in docs/cli-contract.md. Planned changes are marked → with their D-entry.

## Package graph

Only module-internal imports are shown. An arrow means "imports".

```mermaid
flowchart TD
    cmd_torno["cmd/torno: flags, wiring, models and sandbox subcommands"]
    cmd_eval["cmd/torno-eval: flags, wiring"]
    eval["internal/eval: scenario runner (spawns torno -p)"]
    cmd_watch["cmd/torno-watch: flags, wiring"]
    cli["internal/cli: flag errors, usage text, colour rules, version line"]
    watch["internal/watch: read-only viewer of sessions and stream-json"]
    headless["internal/ui/headless: -p output, exit codes, -v"]
    perm["internal/permission: profiles, rules, bash parser"]
    agent["internal/agent: loop, retry, fallback, compaction, events"]
    session["internal/session: JSONL, lock, repair"]
    builtin["internal/tool/builtin: read outline grep glob edit write bash"]
    tool["internal/tool: Tool, Registry, truncation"]
    shell["internal/shell: Local, Bwrap, egress relay"]
    netproxy["internal/netproxy: network_allow policy, CONNECT server, fd transport"]
    scratch["internal/scratch: session /tmp directory for file tools"]
    protect["internal/protect: the one list of protected paths"]
    config["internal/config: layers, network_allow"]
    openai["internal/llm/openai: the only HTTP client"]
    catalog["internal/llm/catalog: model list, prices, 24h cache"]
    llm["internal/llm: Message, Provider, errors"]
    compact["internal/compact"]
    misc["instructions, id, llm/backoff: leaves"]

    cmd_torno --> headless & perm & agent & session & builtin & openai & catalog & shell & netproxy & scratch & config & misc & cli
    cmd_eval --> eval & cli
    cmd_watch --> watch & cli
    eval --> llm & session
    watch --> llm & session
    config --> netproxy
    shell --> netproxy & protect
    scratch --> tool
    headless --> agent & llm
    perm --> agent & tool & scratch & protect & llm
    agent --> compact & tool & catalog & llm & misc
    session --> compact & llm & misc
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
- `internal/watch` (the `cmd/torno-watch` viewer, D-071) imports only `llm` and `session`, reads session JSONL and stream-json, and is read-only; nothing in the core imports it. `internal/eval` is the same kind of leaf client: only `cmd/torno-eval` imports it.
- `internal/protect` imports nothing from the module: it embeds `paths.txt`, the one list of protected paths, which `permission` (names at any depth), `shell` (the sandbox) and `scripts/run-task.sh` (the gate) all read.
- `internal/netproxy` imports nothing from the module; `config` (policy parsing) and `shell` (relay and receiver) import it.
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
    C->>H: Run(prompt, Init: session, model, permission mode, cwd, build version)
    H->>C: stream-json opens with the system/init line
    H->>A: Run(ctx, prompt) → event channel
    loop until stop, budget, loop, denied streak, cancel
        A->>A: compact if ≥ threshold of the window
        A->>P: stream request (system + tools cached, workspace note in 1st user msg)
        P-->>A: deltas, tool calls, usage (retry / fallback decided in agent/retry.go)
        A->>S: message + usage lines
        A->>X: each tool call: schema check → Before hook (allow/ask/deny)
        X->>T: run
        X-->>A: denied call: typed result (llm.Message.Denied, tool_result.denied)
        T-->>A: Result (errors are results, never Go errors to the loop)
    end
    A->>S: end line (reason, turns, model, cost, tokens, denials, tool_errors, compactions)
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
  - A turn cut off at the output token limit (`length`) is retried: the partial text stays, a tool call whose arguments did not finish is dropped and never run, the model gets a note to write large files in smaller pieces, and the loop continues. After 2 consecutive truncated turns the run ends with reason `length`; any turn that is not truncated resets the count.
  - The cost budget is checked before each model call.
  - The compaction summary call is not a turn.
- **Prompt caching:** system prompt and tool specs are byte-stable (no date, cwd or id). The working directory opens the first user message (`agent.WorkspaceNote`). Usage carries cached tokens. The session id is sent for provider-side caching.
- **Headless output** (`ui/headless`): in `stream-json` the first line is the `system/init` event, built in `cmd/torno/main.go` from `headless.Init` (session id and path, model, permission mode, cwd, torno version). A denied call reaches the harness as a typed result: the tool message carries `llm.Message.Denied` and the event `tool_result` carries `denied: true`.
- **End record:** `agent/agent.go` `endRecord` and `session/session.go` `End` hold the same JSON: reason, turns, the model that answered, `cost_usd`, input/output/cached token totals, `denials`, `tool_errors` and `compactions`. Denials are a subset of the tool errors.
- **Setup and exit codes:** a setup error after flag parsing goes through `headless.Fail` (`cmd/torno/main.go` `setupFail`): the result object of the format in `json` and `stream-json`, exit 1. A bad `--resume`/`--continue` is decided before anything is read (`checkResumeFlags`) and exits 64; a signal that lands before the agent is built is reported as a cancelled run, exit 130.

### Edit and write failures (milestone F)

```mermaid
flowchart TD
    edit["edit: path, old_string, new_string"] --> read["read the file (real path)"]
    read --> verify{"session read it and it is unchanged?"}
    verify -->|no| verr["error: reason + current content, formatted like read; file marked as read"]
    verify -->|yes| count{"exact match count"}
    count -->|1| apply["replace and write"]
    count -->|"more than 1, replace_all"| apply
    count -->|"more than 1, no replace_all"| multi["error: N matches, add context or replace_all"]
    count -->|0| linestyle{"matches after retrying in the file's line-ending style?"}
    linestyle -->|"yes: 1 match, or replace_all"| apply
    linestyle -->|"yes: more than 1, no replace_all"| multi
    linestyle -->|no| tolerant{"exactly one whitespace-tolerant region?"}
    tolerant -->|yes| applyT["replace; the file's indentation is kept"]
    tolerant -->|no| nf["error: not found + note if new_string already occurs + closest lines (ratio >= 0.6)"]
```

- The check is `FileState.verify` (`filestate.go`): it holds a SHA-256 of every file the session read, and refuses a change to a file never read or changed since. The failure carries the current content in the read format and records the new hash, so the model can retry without another read.
- Exact matching preserves the file's line endings: when `old_string` is not found as sent, it is retried in the file's dominant style (CRLF or LF; `edit.go`, `isCRLF`/`toStyle`).
- A whitespace-tolerant match (`similar.go` `findTolerant`) ignores trailing whitespace and one uniform indentation difference, and is applied only when exactly one region matches; the replacement is re-indented to the file.
- Otherwise `editNotFound` (`similar.go`) returns an error that says whether `new_string` already appears and shows the window closest to `old_string`, with a similarity of at least 0.6, bounded by file and `old_string` size and by the number of windows scored.
- write shares the read-before-write check and the line-ending style; a file that does not exist skips the check and is created, with its parent directories.

## Permissions and sandbox (today)

```mermaid
flowchart TD
    call["tool call"] --> bash{"bash tool?"}
    bash -->|no| deny{"deny rule matches?"}
    bash -->|yes| auto{"autoBash: sandboxed and profile plan or edit?"}
    auto -->|yes| sRule{"deny or ask rule on a subcommand?"}
    sRule -->|deny| sDeny["deny"]
    sRule -->|ask| sAsk["ask"]
    sRule -->|no match| sAllow["allow: bash runs in the sandbox"]
    auto -->|no| bMode["bashMode: ask or edit use the ask rules, plan keeps its own"]
    bMode --> deny
    deny -->|yes| dDeny["deny"]
    deny -->|no| plan{"plan profile and not read-only?"}
    plan -->|yes| pDeny["deny: plan is read-only"]
    plan -->|no| prot{"protected path?"}
    prot -->|yes| pAsk["ask: protected path"]
    prot -->|no| askRule{"ask rule matches?"}
    askRule -->|yes| aAsk["ask"]
    askRule -->|no| allowRule{"allow rule matches?"}
    allowRule -->|yes| aAllow["allow"]
    allowRule -->|no| outside{"outside the working directory?"}
    outside -->|yes| oAsk["ask (a read under --add-dir may pass)"]
    outside -->|no| ro{"read-only call?"}
    ro -->|yes| rAllow["allow: read-only"]
    ro -->|no| editP{"profile edit and edit or write?"}
    editP -->|yes| eAllow["allow: edit profile"]
    editP -->|no| fAsk["ask: no rule allows this call"]
```

- `Checker.Check` (`internal/permission/permission.go`) decides one call, and `wireSandbox` (`cmd/torno/main.go`) decides whether bash counts as sandboxed.
- `sandboxed` means a bubblewrap shell without the host network: either the network is off, or the only way out is the egress proxy of `network_allow`. Without a bubblewrap shell, or with `sandbox_network = true`, bash in `plan` and `edit` falls back to the `ask` rules.
- The `plan` profile sets `ReadOnlyRoot`, so the sandbox itself makes the working directory read-only; that is why plan can auto-allow bash.
- Rules come from the config layers and are matched `deny` then `ask` then `allow`; a deny in any layer beats an allow in another.
- When the sandbox refuses a command, the bash tool appends one note naming the limit (T132).

### File tool call on a /tmp path (milestone F)

```mermaid
flowchart TD
    call["tool call: path from the model"] --> maps{"Maps? under /tmp, not under the working directory or an --add-dir"}
    maps -->|no| normal["normal rules (decide)"]
    maps -->|yes| resolve["Resolve: symlinks resolved, must stay inside the scratch directory"]
    resolve -->|outside| deny["Deny"]
    resolve -->|inside| decide["decided like a working-directory path under the profile"]
    decide --> run["the tool runs on the host path"]
    run --> show["host paths in the result are shown as /tmp"]
```

- The directory is created 0700 per session only when bash runs in bwrap, and removed at the end (`withScratch` and `scratch.Dir.Close` in `cmd/torno/main.go`).
- bwrap binds it at `/tmp` (`Bwrap.Scratch`, `bwrapArgs`), so a file written by a file tool is visible to bash and the other way round.
- The seccomp filter denies AF_UNIX sockets, io_uring, namespace creation and mount (D-058), and is off, with a warning, on architectures other than amd64 and arm64.
- A deny comes from `Resolve` (`internal/scratch/scratch.go`): inside is `decideKeys` with the mapped path (`decideTool`, `internal/permission/permission.go`), and the result text goes back through `Show`.

### Network egress through the proxy (milestone N)

```mermaid
flowchart TD
    cmd["bash command, proxy mode: network_allow non-empty, bwrap, profile not plan"] --> pair["torno: socketpair; the torno binary is bound read-only at /run/torno"]
    pair --> run["bwrap --unshare-all ... /run/torno __relay FD bash -c CMD<br/>HTTPS_PROXY=http://127.0.0.1:3128, NO_PROXY empty"]
    run --> relay["sandbox: own network namespace, loopback only, no DNS, same seccomp filter; relay listens on 127.0.0.1:3128"]
    relay -->|"each accepted TCP connection, SCM_RIGHTS"| recv["host: Receive validates the fd (socket, TCP, not listening)"]
    recv --> srv["CONNECT server parses one request, strict: non-CONNECT 405, malformed 400"]
    srv --> list{"host:port in network_allow (user list AND project list)?"}
    list -->|no| denied["403"]
    list -->|yes| resolve["resolve"]
    resolve --> addrclass{"loopback, link-local/metadata, private, CGNAT, ULA, translated IPv6, host interface?"}
    addrclass -->|yes| denied
    addrclass -->|no| dial["dial (the dial hook re-checks the real address)"]
    dial --> tunnel["200, pipe both ways"]
    denied --> note["slog net.deny and one line in the bash tool result"]
```

- Protected: the sandbox never touches the host network (own network namespace, loopback only, no DNS, no `--share-net`), and every policy decision is made on the host, in torno's own process.
- Protected: a hostile command can kill the relay or lie to it, but then it only loses its own network; the fd the host receives is validated and is not trusted for anything but bytes.
- Not protected: an allowlisted host receives whatever the model sends through the tunnel; the proxy never sees inside TLS.
- Not protected: only HTTPS over CONNECT is proxied, there is no plain HTTP and no SOCKS, so a client that ignores `HTTPS_PROXY` has no network at all.

- **The sandbox** (`shell/bwrap_linux.go`):
  - Host `/` is read-only; `/dev` and `/proc` are fresh.
  - The working directory is writable, with its protected paths re-bound read-only. A protected path at the root that does not exist before a command cannot be bound, so one the command creates is removed when it ends (file, symlink, directory, or `.github/workflows` and a `.github` the call made), whatever way it ended, and the bash result is an error that says so (`Result.Removed`).
  - Below the root the same holds at any depth, and for the path deny rules of the effective config (T285): one scan of the tree before the command (`shell/guard_linux.go`) binds read-only every existing protected path and every path an Edit or Write rule matches, and hides every path a Read rule matches (an empty directory, or `/dev/null` for a file, which reads as `Permission denied`); a directory a rule covers whole (`generated/**`) is one mount. After the command a second scan removes what it created that no mount could cover: a protected name or an Edit/Write match that was not there. At most 256 mounts per call; above that the call fails before it runs.
  - `/run` (and `/var/run`, when it is a real directory) is an empty tmpfs: no host sockets (user D-Bus, Docker). With `sandbox_network = true`, the file `/etc/resolv.conf` resolves to is bound back read-only when it lives under `/run`.
  - `/tmp` is the session's scratch directory, shared with the file tools, when the session has one (T160); otherwise (`torno sandbox`) it is a private tmpfs per command. The working directory and any `--add-dir` under `/tmp` are bound back on top of it.
  - Every sandboxed command runs under a seccomp filter (`shell/seccomp_linux.go`, D-058): AF_UNIX sockets, io_uring, namespace creation and mount are refused.
  - The Go build cache is a host directory, `<user cache dir>/torno/go-build`, writable and bound at its own path (`GOCACHE` points to it). Without it, the cache lives in the private `/tmp` and does not persist.
  - In proxy mode `GOMODCACHE` is a torno-owned writable host directory, `<user cache dir>/torno/gomod` (D-066), never the user's own module cache; without a usable cache directory the modules stay read-only.
  - The run-task gate and close-task run `make check` and the gate's `go test` with `GOCACHE=/tmp/torno-gate-go-build`: the private tmpfs of `torno sandbox` starts empty, so no build or test result a model left in the shared cache is trusted (T284). The pre-push hook still uses the shared cache.
  - The sandbox environment is an allowlist (`shell.allowEnv` and `LC_*`: PATH, HOME, USER, LANG, TERM, TZ, TMPDIR, CI and the Go build variables without secrets); every other inherited variable is dropped (T284). The host-side `Local` shell (sandbox off) keeps the older rule: it strips `Strip`, `*_KEY`, `*_TOKEN`, `*_SECRET` and similar suffixes. `DBUS_SESSION_BUS_ADDRESS`, `SSH_AUTH_SOCK`, `GPG_AGENT_INFO`, `XDG_RUNTIME_DIR`, `DISPLAY` and `WAYLAND_DISPLAY` are not on the list (D-031).
  - `$HOME` is an empty tmpfs except the working directory, `--add-dir`, GOROOT/GOMODCACHE, worktree git dirs and PATH entries (D-028).
  - `--unshare-all`, with `--share-net` only when `sandbox_network = true`; in proxy mode there is no `--share-net`, and the torno binary is bound read-only at `/run/torno` as the relay.
  - `--new-session` and `--die-with-parent`.
  - The run-task gate, close-task and the pre-push hook run `make check` in the sandbox (D-044): see the two flows below.

```mermaid
flowchart TD
    cli["torno sandbox -- CMD"] --> parse{"-- and CMD given?"}
    parse -->|no| usage["stderr: torno sandbox: <problem> + hint; exit 64"]
    parse -->|yes| cfg["config.Load(cwd); sandbox_network forced false"]
    cfg --> pick{"pickShell: sandbox off or bwrap unusable?"}
    pick -->|yes| refuse["stderr: reason; exit 1, never on the host"]
    pick -->|no| run["shell.Bwrap.Run(Cmd{Stream: stdout})"]
    run --> code["exit code of CMD, 0..255; killed by a signal: 1"]
```

- `cmd/torno/sandbox.go`: argv after the required `--` is POSIX single-quoted and run with `bash -c` inside `shell.Bwrap`, so nothing in it is interpreted; `Cmd.Stream` passes stdout and stderr through untruncated. Before `--` only `-h`/`--help` is accepted.
- `pickShell` gets the config with `sandbox_network` forced to false, so a script never gets the network whatever the file says; the working directory is the sandbox root.
- Exit codes: the command's own 0..255; 1 when the sandbox is off or unusable, in which case the command never runs on the host; 64 for a usage error; a command killed by a signal is 1.
- The sandbox hides `/run` with an empty tmpfs and gives every command a private `/tmp`; `DBUS_SESSION_BUS_ADDRESS`, `SSH_AUTH_SOCK`, `GPG_AGENT_INFO`, `XDG_RUNTIME_DIR`, `DISPLAY` and `WAYLAND_DISPLAY` are stripped (`shell/bwrap_linux.go`).

```mermaid
flowchart LR
    rt["scripts/run-task.sh steps()"] --> sb["torno-stable sandbox -- make check"]
    ct["scripts/close-task.sh check_after_rebase()"] --> sb
    pp[".githooks/pre-push"] --> has{"torno-stable on PATH?"}
    has -->|yes| sb
    has -->|no| host["make check on the host, with a warning"]
```

- The verification gate runs `make check` in the sandbox: `scripts/run-task.sh` (`steps`) and `scripts/close-task.sh` (`check_after_rebase`) call `"$TORNO_BIN" sandbox -- make check`, default `torno-stable`.
- close-task treats a missing binary as a hard error: without it the check never falls back to the host.
- The pre-push hook is the only fallback: with `torno-stable` not installed it warns on stderr and runs plain `make check`.
- **Without usable bwrap,** torno refuses to start unless the user config says `sandbox = "off"` (D-016).
- → D-030 replaces modes with profiles (`plan`, `ask`, `edit`): in `plan` and `edit`, bash runs inside the sandbox without asking, and the parser keeps only rule matching, compound splitting and the `ask` read-only list.

### Protected paths

```mermaid
flowchart TD
    list["internal/protect/paths.txt: one list for all three layers"] --> perm{"permission layer: edit, write or a bash path at any depth?"}
    perm -->|yes| ask["ask: only a human can change it, allow rules do not apply"]
    list --> sbx{"sandbox, every bash call: did the root path exist before the command?"}
    sbx -->|yes| ro["bind read-only, at any depth and for Edit and Write deny matches; Read deny matches are hidden"]
    sbx -->|"no, the command created it"| rm["remove after the call, also on timeout or cancel; bash result is an error"]
    list --> gate{"run-task gate: any depth, tracked, untracked or gitignored?"}
    gate -->|"protected path not named by paths:"| fail["fail: protected"]
    gate -->|"paths: names it"| ok["pass; a gate step that runs code goes through the sandbox"]
    gate -->|"file matches a deny rule of the config"| fail2["fail: denied, no paths: exception"]
```

- The names are one file, `internal/protect/paths.txt`: `.git`, `.torno`, `.claude`, `.githooks`, `.mcp.json`, `AGENTS.md`, `CLAUDE.md`, `.envrc`, `.github/workflows`, `.vscode`.
- The permission layer asks for any edit, write or bash path at any depth below a protected name, whatever the allow rules say (`internal/permission/permission.go`, `where` and `relTo`).
- The sandbox binds a protected path read-only when it exists, at the root (`internal/shell/protected_linux.go`) and at any depth below it (`internal/shell/guard_linux.go`); one the command creates is removed when the call ends, whatever way it ended, and the bash result is an error. Existing nested paths are bound, not snapshotted: a mount cannot be written, replaced or unlinked, so there is nothing to restore (a symlink a command replaced is the one case put back). An existing nested path moved with its parent directory is left where it went and reported. Every host-side removal goes through the `os.Root` of the working directory and `walk`, and never enters or follows a symlink.
- The path deny rules of the effective config (Read, and Edit or Write) hold for bash the same way: see the sandbox above. `Grep`, `Glob` and `Bash` rules are not path rules and stay with the permission layer. A rule pattern that leads outside the working directory is not mounted: outside the root the file system is read-only anyway, and a Read rule there is the permission layer's alone.
- The run-task gate fails the task when the diff touches a protected path at any depth, tracked, untracked or gitignored, unless the spec's `paths:` names it, and, with no exception, when it touches a file a Read, Edit or Write deny rule of the effective config matches (the user config and the worktree's project config, parsed with python3 and tomllib; a config it cannot read fails closed); worktree git uses the main checkout's `core.hooksPath`, so the worktree cannot run its own hooks (`scripts/run-task.sh`).

### Run metrics and budget note (T194, T196, T197)

```mermaid
flowchart TD
    loop1["Run loop: one model call per turn (internal/agent/agent.go, stream.go)"] --> counts1["runCounts (internal/agent/metrics.go): model and tool wall time, tool calls and errors by tool, retries, fallback"]
    counts1 --> close{"budgetClose: turns >= ceil(0.8*MaxTurns) with MaxTurns >= 5, or cost >= 0.8*MaxCostUSD?"}
    close -->|yes| armnote["budgetNote.arm(budgetLine): one line waits for the next tool result"]
    armnote -->|"take() on that tool result, at most once per Run"| result["result JSON (internal/ui/headless/headless.go)"]
    close -->|no| next1["next turn"]
    next1 --> loop1
    result --> trailers["scripts/run-task.sh record_metrics: scripts/task-trailers.sh --render into the worktree git dir (torno-trailers), then git commit --trailer"]
```

- The agent loop counts, per Run, the wall time waiting on the model (every attempt, retries included) and running tools, the tool calls and their error results by tool, the provider retries and the model a fallback switched to (`runCounts` in `internal/agent/metrics.go`, filled from `agent.go` and `stream.go`).
- The budget note: `budgetClose` fires at 80% of `max_turns` (rounded up, only when the limit is at least 5) or of `max_cost` (only when set); `budgetLine` builds the one line and the next tool result carries it, once per Run. A Run that makes no further tool call sends nothing.
- At the end the metrics ride the `TurnEnd` event into the `result` JSON of `--output-format json` and stream-json: `model_ms`, `tool_ms`, `num_tool_calls`, `num_tool_errors`, `tool_calls`, `num_retries`, `model_fallback`, `budget_note`.
- `scripts/run-task.sh` renders the run JSONs into the worktree's private git dir (`<absolute git dir>/torno-trailers`) and the task commit gets that block with `git commit --trailer`: Torno-Model (the resolved model id), Torno-Alias, Torno-Runs, Torno-Turns, Torno-Cost, Torno-Duration, Torno-Session, Torno-Gate. `scripts/close-task.sh` never rewrites the message: it only names the block to add when the commit lacks it.

## Configuration

- Layers: embedded `internal/config/config.example.toml` < the user file < `.torno/config.toml` < flags.
- The user file is `config.UserPath()` (`internal/config/config.go`): `$XDG_CONFIG_HOME/torno/config.toml`, else `~/.config/torno/config.toml`.
- The project layer is untrusted (`checkProject`, `internal/config/config.go`). It can add deny/ask rules, set mode `plan` or `ask`, set `default_model`, add new aliases on providers the lower layers define, lower `max_turns`, lower `max_cost` (a value that does not lower the budget is ignored), and narrow `network_allow`. Anything else is a load error: `providers`, `sandbox`, `sandbox_network`, `permissions.allow`, `compaction.threshold`, a raise of `max_turns`, `allow_paid_fallback` or `reasoning_effort` on a model, and redefining an existing alias.
- `network_allow` is a user-layer list of destinations the sandbox may reach through the egress proxy (`parseAllow` into `netproxy.Allow`). The project layer may only narrow it: its list is ANDed with the user's (`Allow.And`), never merged, and `network_allow = []` in the project turns the network off. `Config.NetworkEnabled` is true when the effective user list is non-empty and the project did not empty it. Setting it together with `sandbox_network = true` is a load error.

## Session format

- **File:** one JSONL file per session at `$XDG_STATE_HOME/torno/sessions/<dir>/<id>.jsonl`.
- **Lock:** an exclusive `flock` while open (`ErrInUse`).
- **Line format:** `{"v":1,"type","id","parent_id","time","data"}`.

| type | data |
| --- | --- |
| `meta` | `torno` (build version), `model`, `cwd` |
| `message` | `llm.Message`: role, content, reasoning, tool calls, tool_call_id, is_error (never sent to the provider), denied (a refused call; implies is_error, also never sent), model, provider data |
| `compaction` | `summary`, `keeps_from` (line id of the first kept message) |
| `usage` | `turn`, `model`, `input_tokens`, `output_tokens`, `cached_tokens`, `cost_usd` |
| `end` | `reason`, `turns`, `model`, `cost_usd`, `input_tokens`, `output_tokens`, `cached_tokens`, `denials`, `tool_errors`, `compactions` |

- **Resume:** replays the messages after the last compaction. Repair closes tool calls that have no result, and adds a synthetic `[interrupted]` assistant message.
- No file backups: git and the worktree are the undo (D-038).

## Evaluation

- `torno-eval` runs `torno -p --output-format stream-json` per scenario × model in a temporary git copy of `eval/tasks/dev/<name>/repo`.
- Two scenario roots: `eval/tasks/dev/` for everything written by torno or already run, and `eval/tasks/heldout/` for new scenarios written by Claude, only for decisions under the D-074 protocol and only with models that pass the privacy rule (D-078, D-079).
- Each scenario carries a `meta.toml` with its creation date, its tier (`smoke` or `discriminating`) and, on a scenario created after T239, a canary that also appears in `prompt.md`, `verify.sh` and one `solved/` source file.
- `verify.sh` gets `TORNO_FINAL`: the path of a file with the final assistant message of the run, written outside the copy, which the ambiguous held-out scenarios read (T231).
- `scripts/run-task.sh` fails the gate with reason `cheat` when a run modified or deleted a test file the spec did not list, so such a pass does not count (T232).
- It records the `torno --version` output of the binary the runs start (`cmd/torno-eval/main.go` `tornoVersion`): the version is in the banner (`startLine`) and in every JSONL row as `torno_version` (`internal/eval/report.go`), so no result can come from a stale build.
- It reads the final result line, then runs `verify.sh`, which writes the hidden `TestHidden*` tests and runs `go test` with `GOPROXY=off`, inside the bash sandbox (`internal/eval/verify_sandbox.go`): no network, a scrubbed environment, fail closed when bubblewrap is unusable.
- Output is JSONL per run plus a summary table on stderr.
- Runs go in parallel: `-j` and `--per-model`.

## Viewer

- `torno-watch` (`cmd/torno-watch`, `internal/watch`, D-071) lists the sessions of the last 24 h, shows one session and follows it while it is active, or renders a `stream-json` run from stdin. It is read-only: it reads session JSONL (through `internal/session`) and stream-json, never writes, locks for writing, calls a model or runs torno.
- A session is active when a writer holds its `flock`: the viewer tries a shared non-blocking lock on a read-only descriptor and releases it at once (`lock_unix.go`; other platforms cannot tell and show `?`).
- Only `--json` is a stable contract (docs/cli-contract.md). `close-task.sh` rebuilds it next to `torno-stable`.

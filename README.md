# torno

**A small coding agent in Go: one `-p` prompt, OpenRouter models, a permission engine, and a real OS sandbox.**

[![ci](https://github.com/edunavata/torno/actions/workflows/ci.yml/badge.svg)](https://github.com/edunavata/torno/actions/workflows/ci.yml)
![Go 1.27](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)

> [!NOTE]
> torno is a personal project. It is headless only (`torno -p`); the TUI belongs to the separate multi-agent harness, not here. See `docs/design.md` §0.

## Why torno

- **Small and Go-native.** A custom agent loop with streaming, `context` cancellation and typed events — no agent framework. Two dependencies: `BurntSushi/toml` and `mvdan.cc/sh/v3` for parsing bash before deciding on it.
- **OpenRouter.** One OpenAI-compatible client speaks Chat Completions to OpenRouter, with SSE streaming, classified errors (429, 5xx, mid-stream, context length), retries, and fallback chains between model aliases.
- **Permissions *and* an OS sandbox.** Profiles (`plan`, `ask`, `edit`) plus `deny`/`ask`/`allow` rules decide what runs; bubblewrap is the boundary that actually contains bash.
- **Built for automation.** `-p` runs unattended with semantic exit codes and `text`, `json` or `stream-json` output (the format the evaluation harness consumes). Every run reports tokens and dollar cost, plus metrics: model and tool time, tool calls and errors per tool, retries and fallback.

## Install

Linux only: the sandbox is [bubblewrap](https://github.com/containers/bubblewrap) on Linux, so no macOS or Windows builds are published (D-034). Either build with the Go toolchain or download a release binary.

With Go 1.27+:

```bash
go install github.com/edunavata/torno/cmd/torno@latest
go install github.com/edunavata/torno/cmd/torno-eval@latest   # optional: the eval harness
go install github.com/edunavata/torno/cmd/torno-watch@latest  # optional: the read-only session viewer
```

From the GitHub release page (`v0.3.0`): `torno-linux-amd64` and `torno-linux-arm64`, with `SHA256SUMS`.

```bash
curl -LO https://github.com/edunavata/torno/releases/download/v0.3.0/torno-linux-amd64
curl -LO https://github.com/edunavata/torno/releases/download/v0.3.0/SHA256SUMS
sha256sum -c SHA256SUMS --ignore-missing
chmod +x torno-linux-amd64
mkdir -p ~/.local/bin && mv torno-linux-amd64 ~/.local/bin/torno   # or anywhere in PATH
```

The binary needs bubblewrap installed: torno refuses to start without a usable sandbox (see [Permissions & sandbox](#permissions--sandbox)).

## Quick start

Needs an OpenRouter API key.

```bash
export OPENROUTER_API_KEY=sk-or-...
torno -p "what does this repo do?"
```

The default alias is `coder` (`deepseek/deepseek-v4.1-flash`), with `glm-flash` (`z-ai/glm-5.3-flash`) as its fallback; `--model` takes a config alias or a raw `vendor/name` id. Add `-v` to watch the run: one line per event on stderr, never on stdout, so the machine-readable formats stay clean.

```bash
torno -p "fix the off-by-one in paging.go and run the tests" \
  --permission-mode edit --max-turns 40 -v
```

From a clone, `make check` runs exactly what CI runs (shellcheck, gofmt, vet, build, a macOS cross-build, `go test -race`). `make fmt` formats.

<details>
<summary><b>All flags</b></summary>

| Flag | Meaning |
| --- | --- |
| `-p <task>` | Required. Run non-interactively and print the answer. The task is the value of `-p` and nothing may follow it: a stray argument, or a value that looks like a flag (`torno -p -v "task"`), is a usage error (exit 64) naming the argument. |
| `--model <alias\|vendor/name>` | Model alias from config, or a raw id (default: `default_model`). |
| `--max-turns <n>` | Model calls per run (0: config `max_turns`). |
| `--max-cost <usd>` | Dollar budget per run (0: config `max_cost`; unlimited if unset). Stops before the next model call; exit code 3. |
| `--output-format <f>` | `text` (default), `json` or `stream-json`. |
| `--permission-mode <m>` | `plan` (read-only, bash runs in a read-only sandbox), `ask` (default; edits and non-read-only bash ask) or `edit` (edits in the working directory and bash run without asking, inside the sandbox). D-030. |
| `--allow <rule>` | Allow a rule without asking, e.g. `"Bash(go test *)"`. Repeatable. |
| `--add-dir <dir>` | Also let the read tools and read-only bash read `dir` (never write). Repeatable. |
| `--resume <id>` | Reopen a session. |
| `--continue` | Resume the newest session of this directory. |
| `-v`, `--verbose` | One compact line per agent event on stderr. |
| `--quiet` | Do not print the usage line (text format). |
| `-V`, `--version` | Print `torno <version> (<revision>[, dirty])` and exit 0. |
| `--debug` | Debug logging to stderr and the session log file. |
| `-h`, `--help` | Print usage, exit codes and config paths, exit 0. |

</details>

## Features

| Feature | Status | Where |
| --- | --- | --- |
| Streaming agent loop, typed events, cancellation | done | `internal/agent` |
| OpenRouter Chat Completions client (SSE, retries, usage/cost) | done | `internal/llm/openai` |
| Model catalog with a 24 h on-disk cache, browsable with `torno models` | done | `internal/llm/catalog`, `cmd/torno` |
| Fallback chains, opt-in free→paid under a $0.50/1M output ceiling | done | `internal/agent`, `internal/config` |
| Tools: `read` (a file or one symbol), `outline`, `glob`, `grep`, `edit`, `write`, `bash` | done | `internal/tool/builtin` |
| Permission profiles and `deny`/`ask`/`allow` rules | done | `internal/permission` |
| OS sandbox for bash (bubblewrap, Linux) | done; macOS Seatbelt deferred (D-034) | `internal/shell` |
| Sessions: append-only JSONL, `--resume`, `--continue` | done | `internal/session` |
| Automatic compaction and context-length recovery | done | `internal/compact`, `internal/agent` |
| `AGENTS.md` project instructions | done | `internal/instructions` |
| Headless `text` / `json` / `stream-json`, semantic exit codes | done | `internal/ui/headless` |
| `-v` verbose event log | done | `internal/ui/headless` |
| Evaluation harness `torno-eval` + 30 scenarios | done | `internal/eval`, `eval/tasks/dev` |
| Network egress through a proxy with a domain allowlist (`network_allow`) | done | `internal/netproxy`, `internal/shell`, `internal/config` |
| Run metrics in the result JSON and budget note near the turn or cost limit | done | `internal/agent`, `internal/ui/headless` |
| `torno-watch`: read-only viewer for sessions and live `stream-json` runs | done | `internal/watch`, `cmd/torno-watch` |
| TUI (Bubble Tea v2) | moved to the separate multi-agent harness | `docs/design.md` §0 |

## Architecture

```mermaid
flowchart TD
    A["torno -p prompt"] --> B["Load config + AGENTS.md"]
    B --> C["Open or resume session (JSONL)"]
    C --> D{"Context near the window?"}
    D -- "yes" --> E["Summarize older turns, append compaction line"]
    E --> F["Call the model (OpenRouter, SSE, retries, fallback)"]
    D -- "no" --> F
    F --> G["Stream events: text, reasoning, usage, cost"]
    G --> H{"Tool calls?"}
    H -- "no" --> I["Final answer"]
    H -- "yes" --> J["Permission check: mode + rules"]
    J -- "deny" --> K["Result{IsError: true} back to the model"]
    J -- "allow" --> L["Tool runs: file tools, or bash inside bubblewrap"]
    L --> K
    K --> D
    I --> M["Headless output + exit code"]
    M --> N["Session JSONL, usage and cost"]
```

Every event (`TextDelta`, `ToolCallStart`, `ToolResult`, `UsageUpdate`, `Compacted`, `Retry`, `ModelFallback`, `PermissionRequest`, `Error`, `TurnEnd`) is consumed by headless mode (torno-eval runs `torno -p --output-format stream-json` and reads its output); `internal/ui/*` depends on `internal/agent`, never the reverse. Sessions live under `$XDG_STATE_HOME/torno/sessions/<slugified-cwd>/<id>.jsonl` (a meta line, then one JSON line per message, compaction, usage or run end). Each usage line records the tokens and cost of one model call, and `--resume` and `--continue` append to the same file, so a session's totals stay cumulative.

## Permissions & sandbox

Permission profiles (`plan`, `ask`, `edit`) over the OS sandbox (D-030). The profile is the approval policy; the sandbox is the boundary.

> [!WARNING]
> The bash permission parser is **deliberately narrow, not a security boundary**. It decides the words it is given; the shell decides what they mean. `sh -c`, scripts, `xargs` and other indirection can defeat `Bash` rules, and `Bash(go test *)` is equivalent to allowing arbitrary code execution in the workspace. The OS sandbox is the real barrier — the rules only reduce prompts. See `docs/design.md` §"Permission model" for the full list of accepted limitations.

- **Profiles:** `plan` (read-only: bash runs without asking inside a sandbox whose working directory is read-only), `ask` (the default: edits and non-read-only bash ask, while a short read-only list and allow rules run) and `edit` (edit and write allowed in the working directory; bash runs without asking inside the sandbox).
- **Without the sandbox,** or with `sandbox_network = true`, bash in `plan` and `edit` falls back to the `ask` rules; `plan` denies what is not read-only.
- **Rules:** `allow`, `ask`, `deny` in config, written `Tool(pattern)` such as `Bash(go test *)` or `Edit(src/**)`. Evaluated deny → ask → allow, first match wins, and a `deny` from any config layer beats an `allow` from another.
- **Compound bash:** parsed with `mvdan.cc/sh/v3`; every subcommand must be allowed, redirect targets are decided as reads or writes, and a built-in read-only list (`ls`, `cat`, `pwd`, `git status`…) avoids prompts.
- **Protected paths:** `.git/`, `.torno/`, `.claude/`, `.githooks/`, `.mcp.json`, `AGENTS.md`, `CLAUDE.md`, `.envrc`, `.github/workflows`, `.vscode` and anything outside the working directory ask in every profile.
- **In `-p` mode** nothing can answer a prompt: whatever would ask is denied, with the reason returned to the model as a tool error. Five denials in a row, with no allowed call between them, stop the run (exit code `5`, subtype `error_denied_streak`): the model cannot make progress that way, and the loop detector would miss it because the model tends to vary the command instead of repeating it.
- **Sandbox:** bash runs under `bwrap --unshare-all`, writes only in the working directory and `/tmp`, protected paths read-only, network off unless `network_allow` lists HTTPS hosts for the egress proxy, or `sandbox_network = true` gives the host network. If bwrap is unusable, torno does not start and says how to install it or how to set `sandbox = "off"` explicitly. macOS Seatbelt is deferred (D-034).

## Headless & automation

`torno -p` is the whole public interface for scripts and the eval harness. The stable contract — flags, streams, exit codes, JSON schemas and the stability promise — is [docs/cli-contract.md](docs/cli-contract.md).

- `--output-format text` (default): the answer on stdout, a `model=… tokens in=… out=… cached=… cost=$…` line on stderr unless `--quiet`.
- `--output-format json`: one final `result` object on stdout.
- `--output-format stream-json`: one `{"type": …}` envelope line per event on stdout, then the same final `result` object.
- `torno-watch` — read-only viewer: lists the sessions of the last 24 h as an aligned table (active first, eval batches and task worktrees grouped, `--wide` and `--flat` to change it, `--json` for scripts) and shows one session, following it while it is active.
- `torno -p "..." --output-format stream-json | torno-watch -` — renders a live run with a running status line and the run metrics.

The final `result` object carries `type`, `subtype`, `is_error`, `result`, `error`, `num_turns`, `num_denials`, `num_compactions`, `duration_ms`, `total_cost_usd`, `usage`, `model`, `session_id` and `session_path`, plus the run metrics `model_ms`, `tool_ms`, `num_tool_calls`, `num_tool_errors`, `tool_calls` (per tool), `num_retries`, `model_fallback` and `budget_note`. Event types are `system` (first line, `init`), `text_delta`, `reasoning_delta`, `tool_call_start`, `tool_result`, `usage_update`, `compacted`, `retry`, `model_fallback`, `permission_request`, `error` and `result` (last).

| Exit code | Meaning |
| --- | --- |
| `0` | Success. |
| `1` | Run or setup error. |
| `2` | Max turns reached. Only that. |
| `3` | Cost budget reached (`--max-cost` / `max_cost`). |
| `4` | Loop detected (`error_loop_detected`: the same tool call failed with the same output 3 times in a row). |
| `5` | Denied streak (`error_denied_streak`: 5 tool calls in a row denied by permissions). |
| `64` | Command-line usage error (`EX_USAGE`): unknown flag, bad value, missing `-p` task, bad `--output-format`. |
| `130` | Cancelled (SIGINT/SIGTERM). |

Exit code `4` is the loop detector: the same tool, with the same arguments, returned the same error three times in a row, so the run stopped instead of spending its remaining turns. Its subtype is `error_loop_detected` and the error message names the tool.

Exit code `5` is the denied-streak detector: five tool calls in a row denied by the permission engine, with no allowed call between them, stop the run the same way. Its subtype is `error_denied_streak` and the error message names the last denied call. Five denials in a row mean the model cannot make progress, and a model that is stuck tends to vary the command (`go test -v`, `go test ./x`…) rather than repeat it, so the identical-call detector alone would let it burn its remaining turns. An allowed call — a success or an ordinary tool error — resets the count.

`torno -h` prints the usage to stdout, grouped as Task and session, Safety and budget, and Output, with every exit code and the user config path, and exits 0 (`torno models -h` for the subcommand). `torno --version` (`-V`) prints one line to stdout and exits 0, without reading config or credentials. A bad command line prints one error line (`torno: unknown flag: --bogus`, `torno: flag needs a value: -p`) and `run 'torno -h' for usage` to stderr and exits 64, with no flag dump.

In `-p` mode a call that needs approval is refused, and the tool error the model sees names the cause, e.g. `subcommand "cat ~/x": path outside project root`.

## Evaluation

`torno-eval` copies each scenario's `repo/` to a temp directory, initializes a git repo there, runs `torno -p --output-format stream-json` under a turn and dollar budget, then grades with the scenario's `verify.sh`, whose hidden tests are copied in only at verify time. Each scenario is a folder with `repo/`, `prompt.md`, `verify.sh` and a reference `solved/` copy used by the harness tests. The scenarios are described in [docs/eval.md](docs/eval.md).

Runs go in parallel: `-j N` sets the runs in flight (default: one per model, so the models run side by side) and `--per-model N` caps how many runs of the same model happen at once (default: 1, because free models rate-limit). Each run keeps its own copy of the repository and its own `--max-cost` budget. The JSONL report is written in a fixed order — scenario first, then model — whatever order the runs finish in. Ctrl-C cancels every run in flight through its context; the runs already finished keep their results.

```bash
torno-eval --models gemma-free,nemotron-free,coder --max-turns 30 --max-cost 1.00 --jsonl results.jsonl
```

Other flags: `--tasks <dir>` (default `eval/tasks/dev`), `--torno <path>` (default: `torno` from `PATH`), `--torno-arg <arg>` (repeatable; default `--permission-mode edit`), `-j`, `--per-model`, `--timeout`, `-v`/`--verbose`, `-V`/`--version`, `-h`. The flags are spelled like those of `torno`; `torno-eval -h` lists them with their defaults. A bad command line exits 64 with one error line on stderr, and a missing `torno` binary is a setup error (exit 1) before any run starts.

Results go to `~/torno-results/eval-YYYYMMDD-HHMMSS.jsonl` when `--jsonl` is not given (the directory is created), to stdout with `--jsonl -`, or to the given file. The path is printed when the run starts and when it ends. The human-readable summary goes to stderr.

Quiet by default. Progress goes to stderr: a first line with what will run (`10 scenarios x 2 models = 20 runs, 2 in flight`), a heartbeat every 30s with the elapsed time for a run that is still going, and one line per finished run:

```
[3/20] dedupe-slice gemma-free: PASS 6 turns $0.0012 41s
[4/20] dedupe-slice coder: FAIL 30 turns $0.2400 4m12s - max turns reached (30)
[5/20] exit-codes gemma-free: FAIL 9 turns $0.0031 1m3s - hidden tests TestHiddenExitMax, TestHiddenExitCost failed
```

The reason on a FAIL is short: the failed hidden tests, the first compiler error, the turn limit, the exit code of `torno` or of `verify.sh`, a timeout, or the cost budget. The full text stays in the `error` field of the JSONL line. The lines of the runs in flight interleave, so every one carries the `[i/N scenario model]` label of its run.

At the end a table has one row per model — passes out of runs, average turns, total cost, total run time — sorted by passes (most first), then cost (cheapest first), followed by a `total cost` line. With `-v` each run also gets a start line and its stderr is forwarded live, prefixed the same way; add `--torno-arg -v` to make the inner `torno` verbose too. Colors (PASS green, FAIL red, headings bold) only when stderr is a terminal and `NO_COLOR` is unset.

<details>
<summary><b>First eval run (D-026, 2026-12-05)</b></summary>

5 starter scenarios per model, all stdlib-only Go:

| model | runs | passes | avg turns | cost |
| --- | --- | --- | --- | --- |
| gemma-free | 5 | 4 | 17.8 | $0.0000 |
| nemotron-free | 5 | 4 | 9.0 | $0.0000 |
| coder | 5 | 5 | 13.8 | $0.0287 |

Total under $0.03, against the H5 target of under $0.50. Caveat recorded with the result: the 5 scenarios are easy and model-written, so they validate the harness, not the model choice. `nemotron-free` failed `flag-parser` because `rm` was denied in `acceptEdits` (the mode before D-030) and it emptied the test file instead; T52 addressed that.

</details>

## Configuration

Layers, later wins: embedded defaults < `~/.config/torno/config.toml` < `.torno/config.toml` < flags. API keys never go in a file: name the environment variable. The project layer is untrusted and restricted (D-001/D-002): it may add `deny`/`ask` rules, set `mode` to `plan` or `ask`, set `default_model`, add aliases on providers already defined, lower `max_turns` and `max_cost`, and narrow `network_allow`; nothing else. The full annotated defaults are in [`internal/config/config.example.toml`](internal/config/config.example.toml).

```toml
default_model = "coder"
max_turns     = 50                 # 1..500, model calls per run

[providers.openrouter]
base_url    = "https://openrouter.ai/api/v1"
api_key_env = "OPENROUTER_API_KEY"
max_retries = 5                    # on 429, 5xx and network errors

[models.coder]                     # the default alias, writing code
provider         = "openrouter"
id               = "deepseek/deepseek-v4.1-flash"
reasoning_effort = "high"
fallback         = ["glm-flash"]

[models.glm-flash]                 # coder's fallback
provider         = "openrouter"
id               = "z-ai/glm-5.3-flash"
reasoning_effort = "low"           # none, minimal, low, medium, high, xhigh, max
fallback         = ["mimo-flash"]

[permissions]
mode  = "ask"                      # plan, ask, edit
allow = ["Bash(go test *)"]
deny  = ["Bash(git push *)"]

[compaction]
threshold = 0.80                   # fraction of the context window; -1 disables

# sandbox         = "on"           # "off" runs bash unsandboxed: only on purpose
# sandbox_network = false          # network inside the sandbox
# network_allow = ["github.com"]   # HTTPS hosts the sandbox may reach through the egress proxy; a project file may only narrow it
```

`reasoning_effort`, `allow_paid_fallback`, `sandbox`, `sandbox_network`, `network_allow` (the project layer may only narrow it) and `compaction.threshold` are user-layer only, so a cloned repository cannot change cost, permissions or the sandbox. Instructions come from `~/.config/torno/AGENTS.md` plus every `AGENTS.md` from the repo root down to the working directory (32 KiB cap); the closest file takes precedence and the user's message overrides all of them.

## Listing models

`torno models` lists the models that support tools, cheapest input price first: id, dollars per million input tokens, output tokens and cache reads, context window, and the config alias that points to each one. It reads the same 24 h cache as a run, so it normally makes no request at all.

```bash
torno models                          # every tool-capable model, cheapest first
torno models --free                   # $0 models, or ids ending in ":free"
torno models --max-price 0.5          # at most $0.50 per 1M input tokens
torno models --search gemma --cache   # gemma models with a cache-read price
torno models --batch                  # also the ":batch" variants (hidden by default)
torno models --refresh                # download the catalog again first
torno models --json | jq '.[].id'     # stable field names, for scripts
```

```
ID                          IN$/M  OUT$/M  CACHE$/M  CONTEXT  ALIAS
google/gemma-4-31b-it:free      0       0         -   262144  gemma
z-ai/glm-5.3-flash            0.3     1.2      0.06   200000  coder
acme/paid-pro                 0.5       2       0.1   400000  -
```

On a terminal the columns are aligned and colored, and `NO_COLOR` turns the colors off; through a pipe the same rows come out as TSV (header first) so `cut`, `awk` and `jq` work on them. A missing price is `-` in the table and `null` in JSON. Usage errors exit 64.

`torno models --config` answers the other question: what the merged config actually defines. One row per alias, alphabetically, with the model id, its `reasoning_effort`, the layer that defined it (`default`, `user` or `project`), whether it is `default_model`, its fallback chain, and the current catalog prices. An alias whose id is missing from the catalog, or whose model does not support tools, shows a `WARNING` instead of prices.

```
ALIAS       LAYER    DEFAULT  ID                          EFFORT  FALLBACK    IN$/M  OUT$/M  CACHE$/M  WARNING
coder       user     yes      z-ai/glm-5.3-flash          high    gemma         0.3     1.2      0.06
gemma       user     -        google/gemma-4-31b-it:free  -       -               0       0         -
glm-flash   default  -        z-ai/glm-5.3-flash          low     mimo-flash    0.3     1.2      0.06
mimo-flash  default  -        xiaomi/mimo-v2.6-flash      -       -               -       -         -  not in catalog
```

## Roadmap

Milestones H1–H5b, P (core polish, `v0.1.0`), F (friction, `v0.2.0`) and N (network egress proxy, `v0.3.0`) are done; history in `docs/design.md` §4, `TASKS.md` and `CHANGELOG.md`.

**Current: M. Measurement** ([docs/plan-measurement.md](docs/plan-measurement.md)):

- run metrics, the budget note and commit trailers (done)
- harder eval scenarios and the four-model eval that fixed the task models (done)
- `torno-watch` (done)
- a study of LLM and agent evaluation practice
- a size and dead-code audit of the repo
- `v0.4.0`

After M, each item only if it passes the pillar rule:

- `-p -` (prompt from stdin)

Out of scope: the TUI, subagents, routing and escalation. These belong to the separate harness, which drives torno through the CLI contract.

<details>
<summary><b>Development</b></summary>

- `make check` — shellcheck, gofmt, `go vet`, `go build ./...`, `GOOS=darwin go build ./...`, `go test -race ./...`. CI runs the same checks as separate lint, test and build jobs, plus `govulncheck`.
- `make fmt` — `gofmt -w .`
- `docs/workflow.md` — how a task in `TASKS.md` is run with torno itself.
- `scripts/run-task.sh N SLUG SPEC_FILE [--model M] [--max-turns T] [--escalate-model M] [--max-cost D] [--quiet]` — worktree, torno sessions, `make check`, report. torno streams `-v` by default; `--quiet` prints the session log path and a heartbeat instead, and `--max-cost` caps each torno run in dollars (exit 3). Every prompt starts with a fixed preamble saying this is a real task in a real repository, not a benchmark, and asks the model to end its summary with a `commit: <conventional commit message> (TN)` line, which the script reads to propose the commit.
- `scripts/close-task.sh` — close a task branch (merge fast-forward only, push main, clean up) and rebuild the installed `torno-stable` and the `torno-eval` next to it when the merge touched `cmd/` or `internal/`.
- Conventions and package dependencies: `AGENTS.md`. Decisions and their rationale: `docs/decisions.md`.

</details>

## License

MIT, see [LICENSE](LICENSE). The licenses of the third-party modules linked into the release binaries are reproduced in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

# Coding Agent in Go: State of the Art and Core Architecture

Dec 4, 2026 · @Edu · updated 2026-12-07 (core-polish design session)

Companion documents: docs/architecture.md (the code as it is), docs/cli-contract.md (what scripts rely on), docs/decisions.md (every decision, D-NNN), docs/plan-core-polish.md (the current milestone).

v0 is a headless Go core that speaks Chat Completions with OpenRouter and emits events that any consumer can subscribe to. It is built in three milestones, followed by sandboxing and evaluation. Almost all decisions follow what Claude Code, Codex, OpenCode, and Crush already do; where they differ, the rationale is explained in section 1.

## 0. Identity

torno is an agent for unattended work: cheap, safe, and measurable. You hand it a task and can trust the result. It is not a chat app; nobody watches the loop, so the loop has to be right.

1. **Safe without supervision by default.** An OS sandbox, strict permissions, and protected paths that no allow rule can bypass.
2. **Honest, minimal cost per verified task: not the cheapest model, but the lowest total cost to get a task done and verified.** Every token and every cent counted, a per-run budget, free models first with fallback, and careful prompt caching.
3. **Measurable.** The evaluation harness is built in; the model choice is tested on real tasks, not assumed.
4. **Small and understandable.** Every package has one job and a documented boundary; trust comes from being reviewable, not from being large. Readable in an afternoon is no longer the goal (D-075).
5. **Stable contract for scripts.** `-p`, JSON output, and documented exit codes: a composable Unix piece, not an app.

Rule: a feature that does not strengthen one of these pillars does not go in. Go helps — a static binary and cheap concurrency for parallel runs — but it is not itself the differentiator. Non-goal: competing with Claude Code, Codex, or OpenCode on features.

Every optimization must show in the eval that it lowers cost, raises success or cuts time without weakening safety. Decisions are sourced (docs/decisions.md), never invented.

**Out of scope for torno:** the TUI, orchestration of several agents or models, routing, task files, multi-model review, and escalation to a stronger model after a failed task. All of these belong to the harness, which drives torno only through the CLI contract (docs/cli-contract.md; plan §6). Subagents are out for the same reason.

**Role in the multi-agent harness** (a separate project): the default executor for bounded low and medium risk tasks, overflow when the flat-rate agents run out of quota, the reference adapter contract, and the source of model routing data through `torno-eval`.

## Decision summary

| Piece | Decision | Primary reference |
| --- | --- | --- |
| Loop | Custom loop with streaming, `context` cancellation, and typed events | Crush, Claude Code |
| Provider | Custom Chat Completions client behind `Provider`; retries and fallback in core | OpenRouter |
| v0 tools | read, edit, write, bash, glob, grep, with truncated output | Claude Code |
| Editing | Exact text replacement with unique match | Claude Code, OpenCode, Crush |
| Context | Compaction at 80% with structured summary | OpenCode, Goose, Claude Code |
| Instructions | AGENTS.md from repo root down to current directory | AAIF standard, Codex |
| Sessions | Append-only JSONL, resumable | Claude Code, Codex |
| Undo | git (the backups before each edit are proposed for removal, D-038) | Codex |
| Permissions | Profiles `plan`/`ask`/`edit` over the OS sandbox, plus allow/ask/deny rules and protected paths (D-030) | Claude Code, Codex |
| Sandbox | Bubblewrap on Linux, the boundary; Seatbelt deferred (D-034) | Claude Code, Codex |
| Configuration | Layered TOML; API keys only via environment variable | Codex |
| TUI | Not in torno; the TUI belongs to the separate harness (section 0) | Crush |
| Platforms | Linux; macOS builds but runs only with `sandbox = "off"`; Windows via WSL2 (D-034) | Claude Code |

## 1. State of the art by piece

Reference agents agree on almost everything that matters for a core: a custom loop with streaming, around six basic tools, exact-replacement editing, threshold-based compaction, sessions saved to disk, and allow/ask/deny permission rules. Where they differ, I state the difference and choose. The reviewed agents are [Claude Code](https://code.claude.com/docs/en/tools-reference), [Codex CLI](https://learn.chatgpt.com/docs/agent-approvals-security.md), [OpenCode](https://opencode.ai/docs/compaction.md), [Crush](https://deepwiki.com/charmbracelet/crush) (the most relevant for you: it is written in Go), [Goose](https://mintlify.com/block/goose/concepts/architecture), [Aider](https://aider.chat/docs/more/edit-formats.html), and [Pi](https://lucumr.pocoo.org/2026/1/31/pi.md), a minimalist agent that has become a reference for doing a lot with very little.

### Agent loop

All of them use the same loop: send history and tools to the model, receive the streaming response, execute tool calls, append results, and repeat until the model responds without requesting tools. Crush implements this in Go in `internal/agent` (a `Coordinator` and a `SessionAgent`), and its frontends receive updates through a `pubsub.Broker`. That separation between core and consumers via events is exactly what you want.

- **Cancellation:** OpenRouter cancels generation and stops billing if the streaming connection is closed, except with some providers such as Google, Groq, or Bedrock ([streaming](https://openrouter.ai/docs/api/reference/streaming)). Therefore, cancelling means cancelling the HTTP request with `context.Context`.
- **Headless mode:** Claude Code has `claude -p` with text or line-delimited JSON output, and Codex has `codex exec --json`. Both are used for automation and evaluations.

**Adopted:** custom loop (not an agent library such as `charm.land/fantasy`, which Crush uses, because the loop is precisely what you want to control), with streaming and `context` cancellation.

### Minimal tools

Your proposed list matches Claude Code's core: Read, Edit, Write, Bash, Glob, and Grep ([tools reference](https://code.claude.com/docs/en/tools-reference)). Pi shows that read, write, edit, and bash are enough to get work done, but glob and grep prevent the model from improvising fragile `find` commands.

| Tool | Reference behavior (Claude Code) | For v0 |
| --- | --- | --- |
| read | Returns numbered lines, with `offset` and `limit` for large files | Same, max 2,000 lines per read |
| edit | `old_string` must appear exactly once; otherwise error or `replace_all` | Same, plus require reading the file first |
| write | Creates or overwrites; requires reading an existing file first | Same |
| bash | Default timeout 2 min and max 10 min; inline output up to ~30,000 chars and the rest to a file | Same, keeping head and tail of output |
| glob | Sorted by modification time, max 100 results with truncation notice | Same |
| grep | Uses ripgrep and returns its syntax errors to the model | ripgrep if installed; otherwise a Go search |

### Edit format

There are three schools here. Claude Code, OpenCode, and Crush use **exact text replacement** as a tool. Codex uses `apply_patch`, a patch format tuned for OpenAI models. Aider uses search-and-replace blocks inside text because it predates tool calling, and chooses the format depending on the model ([Aider edit formats](https://aider.chat/docs/more/edit-formats.html)).

**Adopted:** exact replacement, which is the de facto standard for agents with tool calling and works best across varied models. `apply_patch` remains a possible additional tool.

### Context management

All of them compact at a threshold, summarizing older conversation and keeping recent turns:

- **Goose:** compacts at 75% of the window.
- **OpenCode:** compacts when reaching the window minus a 15% buffer (minimum 16k tokens). Keeps about 15,000 recent tokens alongside the summary. If the provider rejects the request as too long, it compacts and retries once ([compaction](https://opencode.ai/docs/compaction.md)).
- **Claude Code:** after compacting, re-injects CLAUDE.md/AGENTS.md from disk and re-reads up to five recent files ([context window](https://code.claude.com/docs/en/context-window)).

The summary follows a fixed structure (goal, decisions, work done and remaining, relevant files) so another agent can continue.

### Project instructions

`AGENTS.md` is the standard. OpenAI and Anthropic donated it to the Linux Foundation in December 2025, under the Agentic AI Foundation ([AAIF](https://agentic-ai.readthedocs.io/en/latest/Standards/agents-md/)). The rule is that the file closest to the code being edited takes precedence, and the user's message overrides any AGENTS.md ([monorepo guide](https://www.mintlify.com/agentsmd/agents.md/guides/monorepos)). Codex concatenates AGENTS.md files from the repo root down to the current directory ([Codex AGENTS.md](https://developers.openai.com/codex/guides/agents-md)). Claude Code has read AGENTS.md since September 2026 when no CLAUDE.md is present ([DevOps.com](https://devops.com/claude-code-adds-agents-md-fallback-cutting-instruction-file-sprawl/)).

**Adopted:** global user AGENTS.md plus AGENTS.md files from the repo root down to the current directory, with `CLAUDE.md` as a configurable fallback name.

### Sessions

There are two options in use:

- **JSONL, one line per event:** Claude Code, Codex (in `~/.codex/sessions/`, with a separate SQLite file only as an index), and Pi ([Codex sessions](https://codex.danielvaughan.com/2026/04/11/codex-cli-session-lifecycle-resume-fork-rollouts)).
- **SQLite:** Crush (with `modernc.org/sqlite`, CGO-free), Goose, and OpenCode.

**Adopted:** append-only JSONL. It is human-readable, survives an abrupt crash (at most the last line is lost), serves as a debug trace, and feeds evaluations with no extra tooling. A SQLite index is only needed once there are hundreds of sessions.

### Undoing changes

Claude Code creates a checkpoint per user message, saves copies of files before its edit tools touch them, persists it with the session, and offers `/rewind` to restore code, conversation, or both. It does not track changes made via bash: for that it relies on git ([checkpointing](https://code.claude.com/docs/en/checkpointing.md)). Aider, by contrast, makes a git commit per change. We follow the Claude Code model.

### Permissions

The two mature models are Claude Code's and Codex's, and they combine well:

- **Claude Code:** permission modes `default` (prompts before editing or executing), `acceptEdits` (edits without prompting), `plan` (read-only), `dontAsk` (denies what would prompt, for scripts), and `bypassPermissions` ([modes](https://code.claude.com/docs/en/permission-modes)); torno followed those modes before D-030 and now keeps only the profile shape. On top sit `allow`, `ask`, and `deny` rules in the form `Bash(go test *)` or `Edit(src/**)`. Evaluated in order deny, ask, allow; first match wins. In compound commands (`&&`, `;`, `|`), every subcommand must be allowed. There is a built-in list of read-only commands that do not prompt ([permissions](https://code.claude.com/docs/en/permissions)).
- **Codex:** separates approval policy (`on-request`, `never`) from the sandbox (`read-only`, `workspace-write`, `danger-full-access`). With `workspace-write`, networking is disabled and `.git` and `.codex` are read-only.

**Adopted:** profiles (`plan`, `ask`, `edit`) that pair an approval policy with declared sandbox capabilities, Claude Code's rules, and Codex's protected paths (`.git` and the agent's own config). D-030 replaced the Claude Code modes with the profiles; the sandbox, not the rule parser, is the boundary.

### Providers, errors, and cost

- **OpenRouter errors:** before streaming starts they arrive as HTTP 429, 502, or 503; mid-stream they arrive as a final chunk with `error` and `finish_reason: "error"`, with HTTP 200. Lines starting with `:` are keep-alives and must be ignored ([streaming](https://openrouter.ai/docs/api/reference/streaming)).
- **Fallback:** OpenRouter accepts a `models` array, but if a free model fails and the next one is paid, it bills the paid one ([fallbacks](https://openrouter.ai/docs/guides/routing/model-fallbacks)). On a $13 budget, core should decide fallback and log it.
- **Tool support:** OpenRouter already routes only to providers supporting `tools`; `provider.require_parameters: true` enforces it strictly for all parameters ([provider selection](https://openrouter.ai/docs/guides/routing/provider-selection.md)).
- **Cost:** every response includes `usage.cost` in credits, `cached_tokens`, and `cache_write_tokens` without needing to opt in ([usage accounting](https://openrouter.ai/docs/guides/administration/usage-accounting)).
- **Caching:** with `session_id`, OpenRouter sticks to the same provider from the first request for 60 minutes of inactivity. DeepSeek, Z.ai, and Gemini cache automatically; Anthropic requires `cache_control` ([prompt caching](https://openrouter.ai/docs/guides/features/prompt-caching)).

### Chosen models (prices from the catalog cache, December 5, 2026)

All are currently available on OpenRouter. Prices per million tokens, taken
from `~/.cache/torno/models.json`. Roles: `coder` writes code and is the
default alias; `explorer` reads and searches; both can be chosen with
`--model`; `sonnet` runs only
when named explicitly, never as a fallback.

| Model | OpenRouter slug | Input | Output | Context | Note |
| --- | --- | --- | --- | --- | --- |
| [Gemma 4 31B](https://openrouter.ai/google/gemma-4-31b-it%3Afree?view=api) | `google/gemma-4-31b-it:free` | free | free | 262K | `gemma-free`; native tool calling |
| [Nemotron 3.5 Super VL](https://openrouter.ai/nvidia/nemotron-3.5-super-vl:free) | `nvidia/nemotron-3.5-super-vl:free` | free | free | 1M | `nemotron-free`; NVIDIA logs prompts: do not send confidential data |
| [GLM 5.3 Flash](https://openrouter.ai/compare/xiaomi/mimo-v2.6-flash/z-ai/glm-5.3-flash/deepseek/deepseek-v4.1-flash) | `z-ai/glm-5.3-flash` | $0.15 | $0.50 | 1M | `glm-flash`, `coder`'s fallback at the ceiling |
| DeepSeek V4.1 Flash | `deepseek/deepseek-v4.1-flash` | $0.0503 | $0.48 | 1M | `coder`, the default alias; automatic caching |
| MiniMax M3.1 Flash | `minimax/minimax-m3.1-flash` | $0.075 | $0.30 | 1M | `explorer`; `overrides` double the price for part of the day |
| MiMo-V2.6-Flash | `xiaomi/mimo-v2.6-flash` | $0.14 | $0.28 | 1M | `mimo-flash`; cheapest paid fallback |
| [Claude Sonnet 5.5](https://openrouter.ai/anthropic/claude-sonnet-5.5/llms.txt) | `anthropic/claude-sonnet-5.5` | $2 | $10 | 1M | `--model sonnet` only, never a fallback |

The full re-eval of T142 ([docs/eval.md](eval.md#full-re-eval-t142)) gives each
tested alias's pass rate: glm-flash 95.9%, coder 93.9%,
gemini-3-flash-preview 89.8%, explorer 85.7%, qwen3-coder-next 73.5%,
kimi-k3 100% (27 runs only).

The same cache answers what the pages do not: every model above lists `tools`
in `supported_parameters`, and `reasoning.supported_efforts` gives the efforts
each one accepts.

## 2. Proposed architecture

The core is a Go library that knows nothing about terminals: it receives a user message, runs the loop, and emits typed events over a channel. `-p` mode and the evaluation harness are two distinct consumers of those same events. This is the separation Crush uses (`internal/agent` plus a `pubsub.Broker` to its frontends).

```text
   -p (headless)       eval
        \              /
      ======  Run ↓   events ↑  ======
                   agent
   llm · tool · permission · session · compact · instructions · config
```

Run and permission replies flow down; events flow up. Nothing below the boundary imports a consumer.

### Components and responsibilities

| Component | Responsibility | Does not do |
| --- | --- | --- |
| `agent` | Turn loop: call model, execute tools, decide when to stop or compact, emit events | Draw anything, speak HTTP |
| `llm` | Common types (message, tool call, usage) and `Provider` interface | Know which provider is behind it |
| `llm/openai` | Chat Completions client with SSE, retries, and OpenRouter extras | Agent logic |
| `llm/catalog` | Per-model metadata: context window, prices, tool support | Call the model |
| `tool` | `Tool` interface and registry; built-in tools in `tool/builtin` | Decide permissions |
| `permission` | Profiles, allow/ask/deny rules, compound command parsing, protected paths | Execute anything |
| `session` | Save and resume JSONL sessions; file backups for undo | Decide what to save |
| `compact` | Measure context and summarize conversation near the limit |  |
| `instructions` | Find and load AGENTS.md |  |
| `config` | Load layered configuration: user, project, flags |  |
| `ui/headless` | Consume events and render them | Contain agent logic |

> Changed: `session` no longer keeps file backups for undo; git and the worktree are the undo (D-038). The repository layout below still lists them.

### Turn flow

1. The consumer calls `agent.Run(ctx, message)` and receives an event channel (or `ErrBusy`).
2. The agent builds the request: fixed system prompt, AGENTS.md, history, and tool definitions, always in the same order so prompt caching hits.
3. The provider streams chunks; the agent re-emits them as `TextDelta` and assembles complete tool calls.
4. For each tool call, the agent consults `permission`. If the answer is "ask", it emits `PermissionRequest` with a reply channel and waits; in `-p` mode the answer is "deny" unless a rule allows it.
5. It runs the tool, truncates huge output, emits `ToolResult`, and appends it to history.
6. Each new message is appended to the session JSONL as soon as it exists, not at the end of the turn.
7. It repeats until the model responds without tools, the step limit is reached, or it is cancelled. Emits `TurnEnd` with tokens and cost.

If cancelled mid-turn, tool calls without a result receive a synthetic one ("cancelled by user"). That keeps the history valid for the API, which requires a response for every tool call.

File edit permission state (`FileState`, which records files read during a run) is in-memory and is not saved in the session. After resuming a session, the agent starts with empty file state, so the first edit or write of a file requires reading it again.

### Session format

The session is an append-only JSONL file. Each line is `{"v":1,"type":…,"id":…,"parent_id":…,"time":…,"data":{…}}`, chained to the line before it. Five types go in (field list in docs/architecture.md):

- `meta`: the first line, with the torno version, the model and the working directory.
- `message`: an `llm.Message` of the conversation.
- `compaction`: the summary that replaced the history before it and the ID of the first message line kept whole.
- `end`: one per run, why it stopped and after how many model calls (T114; D-039 adds the run totals).
- `usage`: one per model call, `{"type":"usage","turn":N,"model":id,"input_tokens":…,"output_tokens":…,"cached_tokens":…,"cost_usd":…}`. `turn` is the position of the call in its Run, starting at 1; a summarization call is billed to the turn whose request it precedes.

Only `message` lines carry the conversation, so usage lines never reach the model and sessions written before the type existed still load. The totals of a session are the sum of its usage lines, and `--resume` and `--continue` append to the same file, so they stay cumulative.

### Main interfaces in Go

These are contracts, not final code. What matters is where each boundary is drawn.

```go
// llm: what the core needs from any provider.
type Provider interface {
    Stream(ctx context.Context, req Request) (Stream, error)
}

type Stream interface {
    Next() (Chunk, error) // io.EOF when finished
    Close() error
}

type Request struct {
    Model     string
    System    string
    Messages  []Message
    Tools     []ToolSpec
    SessionID string        // for OpenRouter caching
    MaxTokens int
}

type Usage struct {
    InputTokens, OutputTokens, CachedTokens, CacheWriteTokens, ReasoningTokens int
    CostUSD float64 // usage.cost from OpenRouter; if missing, computed from catalog
}

// tool: everything the model can call.
// An MCP server will later be another implementation of this.
type Tool interface {
    Spec() llm.ToolSpec                       // name, description, JSON Schema
    ReadOnly() bool                           // permissions and, in the future, parallelism
    PermissionKey(input json.RawMessage) string // what rules match against: command, path
    Run(ctx context.Context, input json.RawMessage) (Result, error)
}

type Result struct {
    Content string // what the model sees, already truncated
    IsError bool   // the model sees the error and can self-correct
    Display any    // extra UI data, such as a diff
}

// permission: one question, three answers.
type Checker interface {
    Check(call ToolCall) Decision // Allow, Ask, or Deny, with reason
}

// agent: what -p mode and the evaluation harness see.
type Event interface{ isEvent() }
// TurnStart, TextDelta, ReasoningDelta, ToolCallStart,
// ToolResult{Call, Result, Denied}, PermissionRequest{Call, Reply chan<- Decision},
// Retry, ModelFallback, Compacted, UsageUpdate, TurnEnd, Error

func (a *Agent) Run(ctx context.Context, input string) (<-chan Event, error) // ErrBusy if a Run is in progress
```

Why this shape:

- **`Stream` with `Next()`** instead of a callback: the loop controls the pace and cancellation is simply cancelling `ctx`.
- **`ReadOnly()` and `PermissionKey()` on each tool:** the permission engine does not need to know each tool, and a future MCP tool only needs to answer those two questions.
- **Tool errors return to the model as a result (`IsError`)**, rather than breaking the loop. That lets it self-correct, which is what all reference agents do.
- **`PermissionRequest` carries a reply channel:** the core does not know whether a rule or the evaluation harness answers.

### Provider robustness

- **Retries:** on 429, 5xx, and network errors, with exponential backoff and jitter, respecting `Retry-After`. Configurable maximum, e.g., 5. If an error arrives mid-stream, the partial response is discarded and retried in full; `Retry` is emitted so the user sees it.
- **Model fallback:** ordered list in config. After exhausting retries, switch to the next model and emit `ModelFallback`. Never fall back from a free model to a paid one unless config explicitly allows it. The opt-in also has a ceiling: a fallback above $0.50 per 1M output tokens is skipped at startup, also between paid models (D-021/D-024).
- **Malformed tool calls:** if arguments are not valid JSON or fail the schema, return an error result explaining the failure. After three consecutive failures in the same turn, stop with a clear error. If a tool call arrives without an id, generate one.
- **Models without tools:** check the catalog (`supported_parameters`) at startup and reject the model with a clear message instead of failing mid-session.
- **Context too long:** if the provider rejects it, compact and retry once, like OpenCode.

> Changed: 2026-12-08, ceiling $0.50 so glm-flash can back coder (Edu).

### Custom HTTP client

I recommend a custom Chat Completions client (~400 lines) instead of the official `openai-go` SDK. The reason is that what makes the agent robust lives right there: tolerating quirky chunks from different providers, ignoring keep-alive lines, reading `usage.cost`, and sending `session_id`, `provider`, or `cache_control`. With the SDK all of that would have to be stuffed into extra fields. Since it sits behind `Provider`, we can change our minds without touching the core.

- **Anthropic cache breakpoints:** for `anthropic/*` models the client marks the system message and the last two messages that have content (tool-call-only messages are skipped) with `cache_control: {"type":"ephemeral"}`, so OpenRouter caches the prompt prefix instead of reporting `cached=0`.

### Context and caching

- **Measurement:** use actual `prompt_tokens` from the last response plus an estimate (characters divided by 4) for anything added afterward. No per-model tokenizer is needed.
- **Compaction:** at 80% of the model window (configurable). Summarizes with a structured prompt, keeps about 15,000 recent tokens, and re-injects AGENTS.md. Before summarizing, old tool outputs are trimmed, which is cheapest.
- **Caching:** `session_id` equal to the session id, stable prefix (no date or time in the system prompt), and automatic `cache_control` when the model is Anthropic.

### Configuration

Layered TOML: `~/.config/torno/config.toml`, then project `.torno/config.toml`, then flags. Codex uses TOML; Claude Code and Crush use JSON. I choose TOML because it is written by hand and supports comments. API keys never go into the file: the environment variable name is specified instead.

```toml
default_model = "coder"

[providers.openrouter]
base_url = "https://openrouter.ai/api/v1"
api_key_env = "OPENROUTER_API_KEY"

[models.coder]
provider = "openrouter"
id = "deepseek/deepseek-v4.1-flash"
fallback = ["glm-flash"]

[models.glm-flash]
provider = "openrouter"
id = "z-ai/glm-5.3-flash"
fallback = ["mimo-flash"]

[permissions]
mode = "ask"
allow = ["Bash(go test *)", "Bash(go build *)"]
deny  = ["Bash(git push *)"]
```

#### Configuration layers

Three layers, merged in order: embedded defaults, the user file, the project file.

- **Embedded defaults and user file** (`~/.config/torno/config.toml`): trusted, full schema.
- **Project file** (`.torno/config.toml`): untrusted, because a cloned repository controls it. It may only set `permissions.deny`, `permissions.ask`, `permissions.mode` (`plan` or `ask`), `default_model`, and new `[models.*]` aliases whose provider is already defined by the defaults or the user file. These are load errors, naming the key and the file: any `providers.*` key, `permissions.allow`, a `permissions.mode` other than `plan` or `ask`, a model alias that redefines one from a lower layer, and an alias on an unknown provider.
- **Flags**: applied by the caller on top.

A later `trusted_projects` list in the user config will let a trusted project use the full schema.

### Observability

- **Structured logging** with `log/slog` in JSON, in `~/.local/state/torno/logs/`, one per session. `debug` level with `--debug`.
- **Optional HTTP dump** of each request and response with the API key scrubbed. This is what helps most when debugging a misbehaving model.
- **The JSONL session** is itself a full trace: every message, tool call, result, retry, fallback, and cost.
- **OpenTelemetry** is left for later.

### Repository structure

```text
torno/
├── cmd/torno/           main: flags, picks -p
├── internal/
│   ├── agent/           loop, events, turn
│   ├── llm/             types and Provider
│   │   ├── openai/      Chat Completions + SSE + OpenRouter
│   │   └── catalog/     window, prices, tool support
│   ├── tool/            Tool, Registry, output truncation
│   │   └── builtin/     read, edit, write, bash, glob, grep
│   ├── permission/      profiles, rules, command parsing
│   ├── session/         JSONL, resume, undo backups
│   ├── compact/         measurement and summary
│   ├── instructions/    AGENTS.md
│   ├── config/
│   └── ui/
│       └── headless/    text, json, stream-json
├── cmd/torno-eval/      evaluation harness command
├── eval/
│   └── tasks/           one folder per task
├── scripts/             task workflow scripts
└── AGENTS.md
```

Compound commands are parsed with `mvdan.cc/sh/v3/syntax`, the pure-Go shell parser that Crush also uses. It splits `a && b | c` into subcommands to check each one against the rules, like Claude Code does.

### What is expensive to change later

There are three things locked down in H1 because changing them later forces data migration or touching the whole codebase:

- **Custom internal message format**, not Chat Completions'. It must support text, tool calls, reasoning, and an opaque per-provider field, such as Anthropic reasoning signatures. That way a future native adapter loses no information.
- **Versioned session JSONL:** each line carries `"v": 1` and a `type`, so old sessions can still be read as the format grows.
- **Events and `Tool`** as specified above. They are the contract with `-p` mode, the evaluation harness, and future MCP tools.

The HTTP client and configuration format can be changed later at low cost.

### Permission model (D-030, D-031, D-032)

The OS sandbox is the security boundary. Permission rules reduce prompts and act as an emergency brake, but they are not a boundary. A run has one profile, and a profile is an approval policy plus declared sandbox capabilities:

| profile | edit/write tools | bash with the sandbox on | sandbox |
| --- | --- | --- | --- |
| `plan` | denied | runs | working directory read-only, private /tmp, no network |
| `ask` (default) | ask | read-only list and allow rules run, the rest asks | working directory writable except protected paths, private /tmp, no network |
| `edit` | allowed in the working directory | runs | same as `ask` |

> Changed: with `network_allow` the sandbox reaches the network through the egress proxy in `ask` and `edit` (D-060 to D-065); `plan` still has none, and bash stays auto-allowed in `edit`.

- Deny and ask rules hold in every profile. For bash in `plan` and `edit` they are a hint, not a barrier (`sh -c`, scripts); the sandbox is the barrier.
- `plan`/`edit` auto-allow needs the network off; with `sandbox_network = true` bash uses `ask` rules.
- Without the sandbox (`sandbox = "off"`, or no usable bubblewrap) bash always uses the `ask` rules, and `plan` denies every subcommand that is not read-only.
- The read tools ask outside the working directory and `--add-dir`, because what they read goes to the provider.
- `-p` turns every ask into a denial. The denial text names only what works in the profile.
- When the sandbox refuses a command, the bash tool appends one note naming the limit (D-032).
- The sandbox mounts an empty `/run`, which hides the user D-Bus, Docker and the other host sockets, and gives each command its own `/tmp` (D-031).
- The verification gate (`make check` in run-task, close-task and pre-push) runs in the same sandbox through `torno sandbox --` (D-044).
- The bash parser keeps compound splitting, rule matching on every word suffix, redirect targets for the edit tools' protected paths, and the trivial read-only list used by `ask`.

**Rules:** `allow`, `ask`, and `deny` lists in config, of the form `Tool(pattern)`. Evaluation order: deny, then ask, then allow. A deny from any config layer beats an allow from another.

**Compound bash:** every subcommand must be allowed; one matching a deny or ask is enough for it to apply.

**Built-in read-only:** `ls`, `cat`, `pwd`, `git status`, `git diff`, `git log`, and similar commands do not prompt. Also `head`, `tail`, `wc`, `cut` (only known options), `uniq` (one file only: a second argument is its output), `diff` (only `-u`, `-U N`, `-c`, `-q`, `-r`, `-N`, `-w`, `-b`, `-B`, `-i`, `-y`, `--brief`, `--unified=N`, `--color=never`; no `--from-file`/`--to-file`, `-l`, `-X`), `sort` (not `-o`, `--compress-program`, `-T`), `jq` (only flags without a value: no `-f`, `-L`, `--arg`, `--argjson`, `--indent`, `--rawfile`, `--slurpfile`; no filter using `import`, `include`, `env` or `$ENV`) and `sed` only as `sed -n` with print-only scripts (`1,10p`, `/re/p`, `$p`; no `-i`, `-f`, and no `w`, `e`, `r`, `s` or other commands). Every path argument and redirection is still checked against the working directory, and any write redirection or command substitution asks. Every option value (`sort -k/-t/-S`, `uniq -f/-s/-w`, `cut -d/-f`, `head`/`tail -n`) must be a non-empty literal; any expansion asks. Loops (`for`, `while`, `until`) always ask: there are no for loops in the read-only list.

**Protected paths:** writing to `.git/` or `.torno/` always prompts, as in Codex.

**Outside working directory:** reading or writing outside always prompts. `--add-dir DIR` (CLI only, repeatable) allows `read`, `glob`, `grep` and read-only bash commands under `DIR`, never writes, and never `git` or `go` (both run configuration found in the tree they read, such as `git core.fsmonitor`); deny rules, ask rules, protected segments and symlinks are resolved first, so the flag grants nothing through a link that leaves `DIR`, on a protected segment below it (`.git`, `.envrc`, ...), or on a `git`/`go` argument or `cd` base inside it.

### Permissions before D-030 (history)

- **Modes:** `default` (prompts before editing and before non-read-only bash), `acceptEdits` (edits without prompting, bash still prompts), `plan` (read-only), and `bypass` (everything allowed, for containers only; `deny` rules still apply, as the emergency brake). These were Claude Code's with the same meanings.
- **Bash file operations were deliberately narrow:** `rm`, `mv`, `cp`, `mkdir` and `touch` got the automatic file-op allow in `acceptEdits` only when the command was one the engine could actually read: a bare command word (no `./rm`, `/bin/rm`, `env`, `command`, `VAR=val`), plain literal path arguments (no `..` segment, no `{ } [ ] * ? ~ $ \`), no recursive flag (`-r`, `-R`, `-rf`, `--recursive`; `cp` also rejected `-a`/`--archive`) and no `cp` dereference (`-L`, `-H`, `--dereference`), no earlier command of the line that may have changed what a path means (`ln`, `mv`, `cp`, `cd`), and — for `mv`/`cp` into an existing directory — the landing path `dst/basename(src)` decided as well. `-t`/`--target-directory` values were paths; `-S`/`--suffix` values were consumed as option values even when they start with `-`. Otherwise the normal bash decision applied, including an explicit allow rule; for example, `Bash(rm *)` still allowed a plain in-root `rm x` in `default` mode. Paths were still checked, so protected or outside paths asked. This was a deliberate narrowing, not a completeness claim: the review that produced it found that `rm out/../secret`, `rm {a,/etc/passwd}`, `rm -rf [`, `env -C/etc rm passwd`, `PATH=. rm x`, `./rm x`, `cp -rL sub dst` and `cp payload sub` into a directory whose `sub/payload` is a symlink outside all reached the file-op allow. The engine decides the words it is given; the shell decides what they mean.

These rules are not a security boundary: `Bash` and `Read` `deny` rules are best effort — a command can bypass `Bash` rules (for example, with `sh -c`, scripts, or indirection), recursive `grep`/`glob` calls do not filter individual matched files against `Read` deny rules, and allowing `Bash(go test *)` is equivalent to allowing arbitrary code execution in the workspace. Claude Code warns about this in its documentation. The real boundary is the OS sandbox (H4), which is what actually contains a bash command that writes where it should not. Inside it, `go test` and any compiled code can no longer read `$HOME` outside the working directory, the `--add-dir` values, the Go directories, the worktree git directories and the `PATH` directories under it, but they can still read the rest of the host.

**Parser freeze principle:** the bash permission parser is frozen to simple literal commands; it only auto-allows trivial read-only commands and explicit rule matches for comfort. Anything it cannot model exactly (`..` path segments, `[..]`/`{..}`/`**`/extglob patterns, `sh -c`/`xargs`/`find -exec|-delete`, wrapped commands whose inner command is not allowed, or reads after symlink creation) must `Ask`. `Deny` rules still apply across wrappers and glob expansion when matched.

Accepted trade-off: the auto-allowed `sort` may write temporary files to `TMPDIR` (or `/tmp`) on large inputs.

### Headless mode and evaluation

The full contract (flags, streams, exit codes, JSON schemas, stability promise) is docs/cli-contract.md. This section is the summary.

`torno -p "task"` prints the final answer and exits with code 0, or non-zero on error: `1` run or setup error, `2` max turns reached (only that), `3` cost budget reached (`--max-cost` / `max_cost`), `4` loop detected (the same tool call failed with the same output three times in a row), `5` denied streak (five tool calls in a row denied by the permission engine, with no allowed call between them), `64` command-line usage error (`EX_USAGE`), `130` cancelled. With `--output-format json`, it prints a final object with result, tokens, cost, model, and session id; with `stream-json`, one event per line. These are the same formats as `claude -p`. In text format the usage and cost line goes to stderr, so stdout holds only the answer. `torno --version` (`-V`) prints one line and exits 0. Other flags: `--model`, `--max-turns`, `--max-cost`, `--permission-mode`, `--allow`, `--resume <id>`, `--continue`.

`torno models` is the only subcommand: it reads the catalog cache (or the merged config, with `--config`) and prints what the aliases and the provider offer, with `--free`, `--max-price`, `--search`, `--cache`, `--batch`, `--json` and `--refresh`. It never calls the model, only the model list.

> Changed: `torno sandbox -- CMD` is a second subcommand (D-044), and `torno-eval` and `torno-watch` are two more binaries; `torno models` is still the only subcommand that reads the catalog.

The evaluation harness is a separate program that only uses that mode:

- **One task is one folder:** `repo/` with starting code, `prompt.md` with the task prompt, `verify.sh`, which exits 0 if the task is done properly (usually `go test` on hidden tests), and `solved/`, a reference solution with the same layout as `repo/` that the scenario's own tests check. The folders live under `eval/tasks/<name>/`.
- **Execution:** for each task and model, copy `repo/` to a temp directory, launch `torno -p --output-format json` with a turn and dollar budget, and then run `verify.sh`. Runs go in parallel: `-j` bounds the runs in flight (default: one per model) and `--per-model` bounds how many runs of the same model overlap (default: 1, because the free models rate-limit). Each run keeps its own copy of the repository and its own `--max-cost` budget, and Ctrl-C cancels every run in flight through its context. Quiet by default: stderr gets one line per finished run — `[i/N scenario model]` label, PASS or FAIL, turns, cost, time and, on a FAIL, a short reason (failed hidden tests, first compiler error, turn limit, exit code, timeout, cost budget) — and `-v` adds a start line and the live stderr of each run. The flags are spelled like those of `torno`, a bad command line exits 64, and a missing `torno` binary is a setup error before any run starts.
- **Result:** one JSONL line per run with pass or fail, turns, tokens, cached tokens, cost, duration, and session path. The JSONL lines keep the queue order — scenario first, then model — whatever order the runs finish in, and the JSONL writer is safe under concurrency. A summary table per model on stderr (passes out of runs, average turns, total cost, total time), sorted by passes then cost, and a total cost line.

Follows Terminal-Bench and the Aider benchmark: real task, automatic verification, no LLM judge. Start with 5 to 10 small tasks.

## 3. Scope: what goes into v0

Your initial list is confirmed in full, with four additions that reference agents treat as basic: rule-based permissions, undo backups, large output truncation, and per-model tool-support checks. "Planned" means the interface already exists in v0 and the new piece plugs in without touching the core.

> Changed: the file backups were removed (D-038); git and the worktree are the undo. The mandatory table below still lists them.

### Mandatory in v0

| Piece | Why it is mandatory |
| --- | --- |
| Loop with streaming and mid-turn cancellation | It is the core. Without clean cancellation, history breaks and the session cannot be resumed |
| Chat Completions provider with retries, fallback, and tool-call errors | Free and cheap models fail often (429, malformed tools). Without this the agent is unusable on your budget |
| Model catalog (window, prices, tool support) | Compaction needs the window and cost needs prices when `usage.cost` is missing |
| `read`, `edit`, `write`, `bash`, `glob`, `grep` tools with truncated output | Claude Code's minimal set; one huge untruncated output fills context in a single step |
| Permissions: modes, allow/ask/deny rules, protected paths | From day one the agent runs bash on your machine |
| Instructions from AGENTS.md | AAIF standard, minimal cost |
| Resumable JSONL sessions | Explicit requirement, and also the trace for debugging and evaluation |
| File backups before editing | Cheap if done when designing `session`; adding it later forces format migration |
| Automatic compaction | With 262K models and long sessions you hit the limit |
| Tokens and cost per turn and session, with `session_id` caching | $13 budget |
| Layered TOML configuration | Explicit requirement |
| `slog` logs and optional HTTP dump | Without them you cannot debug a misbehaving model |
| `-p` mode with text, json, and stream-json output | Basis for the evaluation harness and end-to-end tests |
| Tests with a fake provider replaying recorded responses | Lets you test the loop without spending credits or depending on the network |

### Planned: interface ready, unimplemented

| Piece | Where it fits | Why not in v0 |
| --- | --- | --- |
| macOS sandbox (Seatbelt) | Another `Shell` implementation, next to bubblewrap | Undocumented profile language, no macOS test machine (D-034) |
| MCP client | Each remote tool is just another `Tool` in the registry | The registry already treats all tools identically |
| Hooks (before and after each tool) | A single point in the tool runner, right after `permission` | Needs config design; the hook point already exists |
| Skills | Files listed in the system prompt and loaded with a tool | Depends on the system prompt being stable |
| Native Anthropic adapter | Another `Provider` implementation | Chat Completions via OpenRouter covers Sonnet |
| Parallel read-only tools | `ReadOnly()` is already on the interface | Sequential is easier to debug; small gain |
| Native Windows | `Shell` interface and `filepath` paths | Costs a whole milestone; WSL2 covers the case |

> Changed: MCP client and hooks are out of scope (D-077).

### Later

| Piece | Why wait |
| --- | --- |
| Sandbox networking with domain allowlist | Needs a proxy outside the sandbox; that is the hard part of isolation |
| `apply_patch` tool | Only helps OpenAI models, which are not on your list |
| SQLite session index | Only needed with hundreds of sessions |
| Web search and fetch | Useful, but not part of the core |
| LSP and post-edit diagnostics | Crush has it; improves quality but adds lots of code |
| OpenTelemetry | Logs and JSONL are enough for a personal project |
| Session forking and conversation `/rewind` | Needs a human to pick the point; git is the undo of a headless run (D-038) |
| Auto mode with classifier | Requires a second model and heavy evaluation |

> Changed: sandbox networking with a domain allowlist is done (`network_allow`, D-060 to D-065): egress through a proxy in torno's process, and `plan` never has network.

## 4. Milestone roadmap

Each milestone has a verifiable "done" criterion. The first three form the headless v0; none starts until the previous one passes its tests.

1. **H1. Provider and read-only loop.** TOML config, model catalog, Chat Completions client with SSE, retries, and cost. Loop with `read`, `glob`, and `grep` tools. `-p` mode with text and json output. `slog` logs. Done.
   - Done when: `torno -p "what does this repo do?"` answers with a free model and displays tokens and cost; loop tests pass with a fake provider; Ctrl+C stops streaming without corrupting history.
2. **H2. Writing, bash, and permissions.** `edit`, `write`, and `bash` tools with timeout and truncation. Full permission engine with compound command parsing. JSONL sessions with `--resume` and `--continue`. File backups before editing. AGENTS.md. Done.
   > Changed: the file backups were removed (D-038); git and the worktree are the undo.
   - Done when: the agent fixes a broken test in a sample repo in `-p` mode with `--allow "Bash(go test *)"`; a deny blocks `git push` even after `&&`; an interrupted session resumes cleanly.
   - The T20 final review of this milestone is covered by T21–T28 and T54.
3. **H3. Robustness.** Model fallback, malformed tool calls, context too long, automatic compaction, caching with `session_id` and `cache_control`, `stream-json` output. Done. **v0 ends here.**
   - Not done, moved to the backlog: HTTP dump, manual `/compact`.
   - Done when: recorded-response tests exist for 429, mid-stream error, invalid JSON arguments, and exceeded context; a long session compacts automatically and keeps working.
4. **H4. OS sandbox, step A.** Known escapes through host sockets under `/run` (D-Bus, Docker) are fixed by T119 (D-031). `Shell` implementation with bubblewrap on Linux and Seatbelt on macOS: writes allowed only in the working directory and `/tmp`, networking enabled or disabled. Reads of `$HOME` are hidden except the working directory, the `--add-dir` values, the Go directories, the worktree git directories and the `PATH` directories under it (D-028). Done on Linux; Seatbelt planned (D-018).
   - Done when: a command writing to `~` fails inside the sandbox, and one using the network fails when networking is disabled.
5. **H5. Evaluation harness.** `torno-eval` with 5 to 10 tasks, running against several models and producing a results table with cost. Done (T46–T52).
   - Done when: a full run against the two free models and one cheap model costs under $0.50 and produces the table. The first run cost under $0.03 (D-026); a re-eval on 2026-12-06 had `nemotron-free` and `gemma-free` pass 5/5 each.
6. **H5b. Verbose output.** `-v` for `torno -p` and one progress line per run for `torno-eval`, all on stderr. Done (T53).
7. **H6. Efficient reading for cheap models.** `outline` (T117) and `read` with `symbol` (T118) are done. In logs they are almost unused (D-036), so the rest is dropped until steering by truncation is measured (plan wave 3). An `outline <file>` tool that returns functions, types, the first docstring line and line numbers — Go through `go/ast`, any other language through a regex heuristic, no cgo — then reading by symbol, `refs`, and a token-budgeted repo map. References: Aider's repo map and the LSP tools of Serena and OpenCode.
   - Enters only if an A/B eval shows fewer tokens at an equal pass rate: measure first, then build.

**The TUI is not a milestone of torno.** It is removed from this roadmap: the TUI belongs to the separate multi-agent harness, after its core. torno keeps at most a minimal interactive mode; `-p` remains the interface.

8. **P. Core polish (current).** Security fix of the sandbox, CLI contract v1, permission model v2, reading tools gated by eval, harder eval scenarios, CI and the first release. Tasks, waves and cost: docs/plan-core-polish.md.
   - Done when: every task of TASKS.md §P is closed, `v0.1.0` is tagged, and a full re-eval on the tree's binary is recorded (T142).

After P, in whatever order is most useful, and each only if it passes the pillar rule of section 0: `-p -` (prompt from stdin) and sandbox networking with a domain allowlist (done, D-060 to D-065). MCP client and hooks are out (D-077). Subagents are out: orchestrating several agents is the harness's job, not the executor's.

## 5. Instructions for coding agents

Conventions are in `AGENTS.md` and tasks, each with its prompt, are in `TASKS.md`.

## Sources

Pages consulted on December 4, 2026.

**Claude Code**

- [Tools reference](https://code.claude.com/docs/en/tools-reference)
- [Permission modes](https://code.claude.com/docs/en/permission-modes)
- [Configure permissions](https://code.claude.com/docs/en/permissions)
- [Context window and compaction](https://code.claude.com/docs/en/context-window)
- [Checkpointing](https://code.claude.com/docs/en/checkpointing.md)
- [Sandboxing](https://code.claude.com/docs/en/sandboxing.md)
- [Claude Code reads AGENTS.md (DevOps.com)](https://devops.com/claude-code-adds-agents-md-fallback-cutting-instruction-file-sprawl/)

**Codex CLI**

- [Agent approvals & security](https://learn.chatgpt.com/docs/agent-approvals-security.md)
- [Sandboxing](https://learn.chatgpt.com/docs/sandboxing.md)
- [Custom instructions with AGENTS.md](https://developers.openai.com/codex/guides/agents-md)
- [Session lifecycle and JSONL rollouts](https://codex.danielvaughan.com/2026/04/11/codex-cli-session-lifecycle-resume-fork-rollouts)

**Other agents**

- [OpenCode: compaction](https://opencode.ai/docs/compaction.md)
- [Crush: architecture (DeepWiki)](https://deepwiki.com/charmbracelet/crush)
- [Goose: architecture](https://mintlify.com/block/goose/concepts/architecture)
- [Aider: edit formats](https://aider.chat/docs/more/edit-formats.html)
- [Pi (Armin Ronacher)](https://lucumr.pocoo.org/2026/1/31/pi.md)
- [Fantasy, Charm agent library](https://docsearch.algolia.com/mcp/docs/repo/charmbracelet/fantasy)

**Standards and libraries**

- [AGENTS.md and the Agentic AI Foundation](https://agentic-ai.readthedocs.io/en/latest/Standards/agents-md/)
- [AGENTS.md in monorepos](https://www.mintlify.com/agentsmd/agents.md/guides/monorepos)
- [Bubble Tea, Lip Gloss, and Bubbles v2](https://charm.land/blog/v2/)
- [openai-go](https://github.com/openai/openai-go)
- [Go 1.27](https://go.dev/doc/go1.27)

**OpenRouter**

- [Prompt caching and sticky routing](https://openrouter.ai/docs/guides/features/prompt-caching)
- [Usage accounting](https://openrouter.ai/docs/guides/administration/usage-accounting)
- [Model fallbacks](https://openrouter.ai/docs/guides/routing/model-fallbacks)
- [Provider selection](https://openrouter.ai/docs/guides/routing/provider-selection.md)
- [Streaming and errors](https://openrouter.ai/docs/api/reference/streaming)
- [Gemma 4 31B (free)](https://openrouter.ai/google/gemma-4-31b-it%3Afree?view=api)
- [Nemotron 3.5 Super VL (free)](https://openrouter.ai/nvidia/nemotron-3.5-super-vl:free)
- [Comparison: MiMo-V2.6-Flash, GLM 5.3 Flash, DeepSeek V4.1 Flash](https://openrouter.ai/compare/xiaomi/mimo-v2.6-flash/z-ai/glm-5.3-flash/deepseek/deepseek-v4.1-flash)
- [Claude Sonnet 5.5](https://openrouter.ai/anthropic/claude-sonnet-5.5/llms.txt)

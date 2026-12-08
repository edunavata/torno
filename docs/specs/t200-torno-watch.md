paths: cmd/torno-watch/** internal/watch/** Makefile docs/cli-contract.md docs/architecture.md README.md .gitignore
T200 torno-watch: a read-only viewer for running and finished torno sessions and for a live stream-json run (T172 and T173, decision D-071).

## Design (decided by the lead; do not change it, ask if something blocks you)
- A separate binary, `cmd/torno-watch`, like `cmd/torno-eval`: Go, standard library only, no TUI library (plain ANSI escape codes, and plain text when stdout is not a terminal or NO_COLOR is set). Built by `make check` like the other binaries.
- Logic in a new package `internal/watch`; `cmd/torno-watch` is flags and wiring only. `internal/watch` may import internal/session (and internal/llm for message types) to read session files; it must not be imported by internal/agent, internal/ui, internal/session or cmd/torno (the core never depends on the viewer).
- Strictly read-only: it never writes, locks for writing, deletes or renames anything, and opens session files O_RDONLY. It never calls a model and never runs torno.
- Inputs are the public formats only: session JSONL (docs/architecture.md "Session format") and stream-json (docs/cli-contract.md). Readers ignore unknown fields and unknown line or event types.

## Commands
1. `torno-watch` (no args): list sessions under $XDG_STATE_HOME/torno/sessions (default ~/.local/state/torno/sessions; follow the same resolution as torno, read it in the code) modified in the last 24 h (`--since DURATION` changes it), newest first. One line each: ACTIVE/done (active = the file's exclusive flock is held by another process: try a non-blocking shared flock on an O_RDONLY descriptor and release it at once; on platforms without flock show "?"), session id (short), age, model, cwd shortened (home as ~, worktree names like torno-t196 kept visible), turns, cost, and for done sessions the end reason. `--active` shows only active ones. `--json` prints one JSON object per session instead (fields: id, path, active, model, cwd, turns, cost_usd, end_reason, modified) for scripts.
2. `torno-watch ID|PATH` (unique id prefix or a path): print the session so far and, if it is active, follow it (poll the file every 500 ms, read only appended complete lines, handle a partial last line), until the session ends (an `end` line) or Ctrl-C. `--no-follow` prints and exits. Rendering, one block per line type:
   - header: model, cwd, torno version (from `meta`);
   - user message: first 3 lines, then "(+N lines)";
   - assistant: reasoning, if present, dimmed and cut to 4 lines (`--thinking full` shows all, `--thinking off` hides it); text in full;
   - each tool call: `→ tool(args summary)` on one line (bash: the command; read/edit/write: the path; others: compact JSON cut to 100 chars);
   - each tool result: `✓` or `✗` (is_error), `denied` when denied, the first 3 lines and "(+N lines)";
   - compaction: one line with the summary length;
   - a status line after each usage/message: turn N, total cost so far, elapsed since the first line, the last tool; on a terminal it is redrawn in place, otherwise printed only at the end;
   - end: reason, turns, cost, tokens, denials, tool errors.
3. `torno-watch -`: read stream-json from stdin (e.g. `torno -p "..." --output-format stream-json | torno-watch -`) and render it live with the same style: text_delta and reasoning_delta streamed as they come (reasoning dimmed, same --thinking modes), tool_call_start, tool_result, usage_update (status line), compacted, retry, model_fallback, permission_request, error, and the final result (including the T196 metrics: model_ms, tool_ms, tool_calls per tool, num_retries). Exit code: 0 if the result is not an error, 1 if it is, 2 if the stream ends without a result.
4. `-h/--help`, `-V/--version` as in torno-eval. Exit codes: 0 ok, 1 runtime error (message on stderr), 2 usage error.

## Tests (table-driven, no network, no real torno run)
- Session listing from a temp XDG_STATE_HOME with crafted session files: done session fields, an active one (hold an exclusive flock in the test), --since, --active, --json.
- Follow: write lines to a temp session in steps (including a partial line) and assert what is printed; stops on `end`.
- Rendering: golden-style table tests on plain output (NO_COLOR) for each line type and each stream-json event, including unknown fields and types (ignored), truncation rules and --thinking modes.
- stdin mode exit codes 0, 1, 2.
- An import test or `go list -deps` check that no core package imports internal/watch.

## Docs
- docs/cli-contract.md: a short "torno-watch" section (commands, flags, exit codes; its output is for humans and not a stable contract, except --json).
- README.md: two lines under the tools section showing `torno-watch` and `torno -p ... --output-format stream-json | torno-watch -`.
- docs/architecture.md: one line in the package graph text: internal/watch reads sessions and stream-json; nothing in the core imports it.

Done when every item above is covered by tests and `make check` passes.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `feat(watch): ... (T200)` line.

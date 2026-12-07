# Idea: a live viewer for humans at the terminal (backlog, not planned)

Noted 2026-12-07. Not a plan: a concept to weigh when a UX milestone is opened.

Problem: `torno -p` prints the model's Markdown raw (`## Step 2`, `**bold**`, fences). Fine for pipes and scripts, harsh for a human reading in a terminal.

Identity first (docs/design.md §0): torno is a headless core with a stable stdout/stderr/exit-code contract; no TUI. Whatever renders must not change what `torno` writes.

Options, from least to most inside torno:
1. Outside torno, a shell wrapper (`torno-pretty`): if stdout is a TTY, NO_COLOR unset and the run is `-p` text, pipe through `glow -s auto -` (or `bat -l md`); otherwise `exec torno "$@"`. Needs pipefail so the exit code is torno's. Zero code in the repo; lives in dotfiles or the harness. Cost: renders only at EOF; depends on glow/bat being installed.
2. In the repo but outside the core, a companion binary (`cmd/torno-view`) that runs `torno --output-format stream-json`, renders the final `result` with a small stdlib Markdown renderer and sanitizes control bytes (ESC, OSC, lone CR) before styling. Keeps the contract; adds ~400 lines plus tests and a second release artifact.
3. Inside the core (`--render` flag or an output format): rejected. It changes the stable contract and puts presentation in core.

Worth it: option 1 now, for whoever wants it, as it costs nothing to torno. Option 2 only if option 1 gets used and its limits (no streaming, external tool) bite; measure first how much Markdown real answers contain. Either way, model output is untrusted terminal input: sanitize control bytes (glow does not promise this).

## What Edu has in mind (2026-12-07): a live viewer, not only a final render

Watch a run as it happens with good UX: a spinner or heartbeat that shows the process is alive, the model's thinking shown nicely (dim, collapsible, scrolling), the main thread (assistant text, each tool call with a one-line summary and its result status), and live cost and tokens. `-v` already has the information, but it is a log, not something comfortable to read.

No change to torno is needed: `--output-format stream-json` already emits `system` (model, profile, cwd), `reasoning_delta`, `text_delta`, `tool_call_start`, `tool_result` (with `denied`), `usage_update`, `retry`/`model_fallback` (with `discarded`), `compacted`, `error` and the final `result`, and its types are stable (docs/cli-contract.md).

Shape that keeps the identity: an external script, outside the core, e.g. Python with Rich (Live, Spinner, Markdown, Panel), that runs `torno -p ... --output-format stream-json` and draws the events; Ctrl-C forwarded to torno; exit code is torno's. It can live in the harness or in a `contrib/` folder that `make check` and releases do not touch. It must honour `discarded` (drop deltas since the last tool_result/retry/fallback), and it must strip control bytes from model text before drawing.

Next step if wanted: a throwaway prototype script, judged by use, before any decision to keep it in the repo.

## Also (2026-12-07): see what is running

When the lead (or a script) starts an eval or a run-task, Edu has no comfortable way to see it: which evals and tasks are active, and follow one live. The data is there: `scripts/eval-status.sh LOG` for an eval, the session JSONL files under `~/.local/state/torno/sessions/` (one per run, appended live) and the run-task output files. A small `torno-watch`-style script outside the core could list active sessions (recent writes, no `end` record yet) and attach the live viewer above to one of them by tailing its JSONL. Same shape and rules as the viewer; decide when it is worth it (T173).

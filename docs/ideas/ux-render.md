# Idea: readable answers in the terminal (backlog, not planned)

Noted 2026-12-07. Not a plan: a concept to weigh when a UX milestone is opened.

Problem: `torno -p` prints the model's Markdown raw (`## Step 2`, `**bold**`, fences). Fine for pipes and scripts, harsh for a human reading in a terminal.

Identity first (docs/design.md §0): torno is a headless core with a stable stdout/stderr/exit-code contract; no TUI. Whatever renders must not change what `torno` writes.

Options, from least to most inside torno:
1. Outside torno, a shell wrapper (`torno-pretty`): if stdout is a TTY, NO_COLOR unset and the run is `-p` text, pipe through `glow -s auto -` (or `bat -l md`); otherwise `exec torno "$@"`. Needs pipefail so the exit code is torno's. Zero code in the repo; lives in dotfiles or the harness. Cost: renders only at EOF; depends on glow/bat being installed.
2. In the repo but outside the core, a companion binary (`cmd/torno-view`) that runs `torno --output-format stream-json`, renders the final `result` with a small stdlib Markdown renderer and sanitizes control bytes (ESC, OSC, lone CR) before styling. Keeps the contract; adds ~400 lines plus tests and a second release artifact.
3. Inside the core (`--render` flag or an output format): rejected. It changes the stable contract and puts presentation in core.

Worth it: option 1 now, for whoever wants it, as it costs nothing to torno. Option 2 only if option 1 gets used and its limits (no streaming, external tool) bite; measure first how much Markdown real answers contain. Either way, model output is untrusted terminal input: sanitize control bytes (glow does not promise this).

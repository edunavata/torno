paths: internal/watch/** cmd/torno-watch/** docs/cli-contract.md README.md
T202 torno-watch UX (Edu, 2026-12-08: "not bad, but the UX can improve a lot"). Implement these improvements; keep everything read-only and the --json output backwards compatible (add fields only).
Listing (`torno-watch`):
1. A header row and aligned columns (compute widths; plain spaces, no tabs). Columns: STATE, ID, AGE, MODEL (short: drop the provider prefix, e.g. deepseek-v4.1-flash), TITLE, TURNS, COST, END.
2. TITLE: for every session, the first non-empty line of the first user message, stripped of leading '#' and spaces, cut to 50 chars with "…". Keep the cwd only in a `--wide` mode (adds a CWD column, ~-shortened) and in --json (add "title").
3. Grouping: sessions whose cwd is a torno-eval temp dir (base name matches torno-eval-<digits>) and that started within 2 minutes of the previous one of the same group are shown under one group header line "eval batch, N runs, P passed?/unknown, $total" — do not guess pass/fail: show the end reasons count instead, e.g. "8 stop, 4 max_turns". Other sessions are grouped by cwd base name when it matches torno-t<digits> ("task t196"). Ungrouped sessions are listed after, newest first. `--flat` disables grouping.
4. ACTIVE sessions first, before any group, and highlighted (bold green on a terminal; plain "ACTIVE" otherwise).
5. END for an error ending: the end reason plus a short hint from the last tool result or assistant message marked as error, cut to 40 chars.
6. A footer line: N sessions, M active, total cost.
Showing (`torno-watch ID`):
7. Accept flags before or after the ID/PATH/- argument (reorder os.Args so the flag package sees flags first; `--` still ends flags).
8. A header block at the start: title, model, cwd, started, and for a finished session the end line (reason, turns, cost, duration).
Help: update --help for the new flags (--wide, --flat), and docs/cli-contract.md torno-watch section and README if they list flags.
Tests: table tests on plain output (NO_COLOR) for header and alignment, title extraction (with a '#' heading, an empty first line, a long line), grouping of eval batches by time gap and of task worktrees, active-first order, error hint, footer, --flat, --wide, --json new fields, and flags after the ID.
Done when every item is covered and `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `feat(watch): ... (T202)` line.

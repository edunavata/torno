# Session log statistics (reference, unreviewed)

These are the python scripts that produced the log metrics in docs/plan-core-polish.md §2.1 on 2026-12-07. A design-session subagent wrote them and nobody has reviewed them. They are kept so that the comparison can be repeated, not maintained. T142 replaces them with a reviewed tool that reads the typed `end` record (D-039).

- Run: `python3 -I an.py` (`load.py` is imported by the others; it reads `~/.local/state/torno/sessions/*/*.jsonl`).
- Cut point used: a session starting at or after 2026-12-07 01:00Z counts as "after".
- `cost.py` (T189) reads the torno-eval result JSONL files, not the session logs, and prints
  cost per passed run: `python3 -I cost.py --by-scenario <t162-*.jsonl>...`.

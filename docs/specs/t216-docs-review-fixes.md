paths: docs/design.md docs/architecture.md docs/plan-measurement.md TASKS.md docs/decisions.md
T216 docs: fix what an outside review (Codex) found stale.
1. docs/design.md: do not rewrite it. Where it contradicts the code, add one short line right after the stale sentence: "> Changed: <what is true now> (D-0NN)." Known cases: backups described as required (D-038: no file backups, git and the worktree are the undo); sandbox networking described as future (D-060 to D-065: egress proxy with network_allow). Search for other clear contradictions in §2, §3 and §4 and mark them the same way, only when docs/decisions.md or docs/architecture.md proves the change.
2. docs/architecture.md: remove the commit hash from the package graph header (it goes stale on every commit); keep the date-free wording "as of the current main".
3. docs/plan-measurement.md and TASKS.md: T207 is done (docs/ideas/eval-strategy.md); mark it [x] and say so in the plan.
4. docs/decisions.md: append
## D-074 2026-12-08 eval: protocol for decisions and the study's recommendations (T207) (Edu)
- Context: the study docs/ideas/eval-strategy.md showed that D-072's 10/18 vs 7/18 is noise (p about 0.5) and that only 3 scenarios separated models.
- Decision: features that change model behaviour, and default models, are decided by the protocol of eval-strategy.md section 5 (scenario as the unit, at least 15 discriminating scenarios, 3 reps, bootstrap CI, pre-registered rule); "inconclusive" is an accepted result and keeps the simpler or cheaper option. Order: R1-R3 (labels, --reps, compare), R5 and R4 (Exercism as smoke tier, about 20 discriminating scenarios, a calibration pilot of about $4), then R7 and R8; R6 (replay of real tasks) is the next milestone; R10 (LLM judge) parked; R9 (read the worst transcripts after each eval) starts now.
- Correction to D-072: the budget note stays because it is cheap and harmless, not because the A/B proved it; it will be re-run by the protocol.
- Alternatives: keep deciding on small samples (decisions by noise); an LLM judge for pass/fail (not reliable).
- Reversible: yes.
Follow AGENTS.md. Do not edit other files. When `make check` passes and the items are covered, write the summary and stop. Finish with one `docs: ... (T216)` line.

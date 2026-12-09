paths: docs/decisions.md, TASKS.md, docs/plan-v05-close.md

# Decisions of the v0.5.0 security wave (T289)

Exception for this task only: you DO edit TASKS.md and docs/decisions.md. English, plain, no em dash. Format of the existing entries ("## D-0NN 2026-12-09 area: title", then Context / Decision / Alternatives / Why / Reversible lines, 5 to 8 lines). Continue numbering after the last entry (D-096).

Entries:
- security: eval verify.sh runs in the sandbox; $HOME and its ancestors are refused as a sandbox root; project config is read from the repo root (T283). Inside a torno sandbox verify.sh runs directly, detected from the kernel (user namespace and read-only root), with no environment marker. eval/mutate stays on the host: it only mutates the user's own module.
- security: gate paths are NUL-safe, grep follows no symlink while walking, verdict runs use a fresh GOCACHE in the sandbox /tmp (about +18 s per call), the sandbox env is an allowlist (T284). Open: the shared cache in interactive torno.
- security: host cleanup never follows symlinks inside the worktree (T285a). Found and reproduced by Edu: a parent replaced by a symlink made the T275 removal delete outside the root. All host code acting on the worktree after a call goes through one os.Root walk.
- security: protected names guarded at any depth, deny rules bind bash (Edu chose both) (T285). Existing nested protected paths and Edit/Write deny paths are bound read-only, Read deny paths hidden, new matches removed after the call through the T285a walk; at most 256 mounts per call, fail closed above. The gate fails on files matching deny rules. Cost about 6 ms per call here, 111 ms on 50k files. Known gaps: hardlinks to a hidden file, directories unreadable at scan time, Grep and Glob rules.
- security: pre-push never runs make check on the host; it refuses when torno-stable is missing and uses a fresh GOCACHE in the sandbox (T288).
- process: --write-scope deferred (Edu approved it for v0.5.0 with conditions; T287 found 11 writes outside paths:, 0 cheating, 6 a paths: line that forgot a needed file). Widen the spec template first (the package's _test.go and testdata by default), then add the flag. Principle kept: torno enforces the scope, the gate re-checks it as redundancy.

TASKS.md: add and mark done T283, T284, T285a, T285, T287, T288; add pending T286 (write scope, after a wider spec template) and the parser simplification (wave 4, needs a paid eval).

docs/plan-v05-close.md: move T285, T287 and the pre-push item to "In main"; keep the rest as left.

Done when: entries are in docs/decisions.md in order; TASKS.md and plan-v05-close.md updated; make check passes.

Follow AGENTS.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `type(scope): ... (Tn)` line.

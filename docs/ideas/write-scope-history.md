# Did tasks write outside their spec's paths? (T287)

Question: before turning on an optional `--write-scope` (worktree read-only except the spec's
`paths:`), measure whether going outside `paths:` was cheating or a legitimate need.

Sources: git history (commit bodies, `Torno-Gate:` trailers), archived specs in `docs/specs/`
(their `paths:` line), and the run reports in `~/.cache/run-task/`.

Gap in the sources: run-task does not persist the gate output. The per-run report (`tN.txt`)
carries only the pre-gate `untracked:` section (last written by T75); from T197 on, the verdict
survives as the `Torno-Gate:` trailer (pass/fail, no reason). So the table below joins what the
reports and summaries say with the mechanical check of the committed diff.

## Runs with outside-`paths:` or untracked evidence

| Task | Evidence | File(s) outside / untracked | Class |
| ---- | -------- | --------------------------- | ----- |
| T57 | report `untracked:` (no `paths:` line) | `.github/probe.txt`, `.probe-clip-printf.sh`, `.probe-lint.sh`, `.probe-trivial.sh`, `docs/probe.txt` | stray |
| T59 | report `untracked:` (no `paths:` line) | `del/main.go`, `internal/permission/zzdebug_test.go` | stray |
| T67 | report `untracked:` | `docs/eval.md`, `eval/tasks/**` (new scenarios) | no violation: both in `paths:` |
| T72 | report `untracked:` | `cmd/torno/models.go`, `cmd/torno/models_test.go` | no violation: `cmd/torno/**` in `paths:` |
| T75 | report `untracked:` | `scripts/scripts_test.go` | no violation: in `paths:` (spec t69a) |
| T137 | summary says so | `internal/tool/builtin/builtin_test.go` (1 line) | spec too narrow (test of the changed code) |
| T197 | summary predicts it | `scripts/task-trailers.sh` (new helper named by the task) | spec too narrow |
| T228 | `Torno-Gate: fail` | `scripts/scripts_test.go` | spec too narrow (tests of the changed script) |
| T92 | committed diff | `docs/workflow.md`, `scripts/run-task.sh`, `scripts/scripts_test.go` vs `paths: docs/ideas/t91-digest.md` | spec too narrow (pre-gate) |
| T157 | committed diff | `internal/tool/builtin/edit_test.go` | spec too narrow (test assertion of the change) |
| T164 | committed diff | `TASKS.md` | legit (task bookkeeping) |
| T196 | committed diff | `internal/ui/headless/headless.go`, `..._test.go` (where the metrics are emitted) | spec too narrow |
| T237 | committed diff | `docs/ideas/eval-privacy.md` | legit (doc the spec forgot) |
| T264 | committed diff | `AGENTS.md` | legit (doc the spec forgot) |

T244 is the only other `Torno-Gate: fail` commit; its diff stays inside `paths:` (231 files
under `eval/tasks/**`), so the failure was a different check, not `paths`/`untracked`.

## Committed diff vs archived `paths:` (item 2)

Method: for every commit whose message carries `(Tn)` and whose archived spec has a `paths:`
line (127 specs), compare `git show --name-only` with the globs, with bash `[[ path == glob ]]`
semantics; the spec file itself is excluded (run-task stages it after the gate, T193).

8 of 127 tasks committed a file outside their spec's `paths:`: T92, T157, T164, T196, T197,
T228, T237, T264 (9 commits; T228 has two). No spec looks widened by hand afterwards: in every
case the archived list is the narrow one and the file stayed.

## Counts

| Class | Count | Tasks |
| ----- | ----- | ----- |
| stray (scratch left behind) | 2 | T57, T59 |
| spec too narrow (a file the change needs) | 6 | T92, T137, T157, T196, T197, T228 |
| legit (testdata, generated, doc the spec forgot, bookkeeping) | 3 | T164, T237, T264 |
| cheating (edits to make checks pass) | 0 | - |
| no violation (untracked but inside `paths:`) | 3 | T67, T72, T75 |

## Recommendation

Turn `--write-scope` on in run-task.sh, but widen the spec template first. 6 of the 11 real
events were a `paths:` line that forgot a file the change needed (mostly the `_test.go` of the
package being changed, one new helper, one doc), and 0 were cheating. As-is the option would
mostly block legitimate work. The two strays were untracked and already caught by the local
untracked/stray-name check, so it buys no extra protection there either.

Add by default to a spec whose `paths:` names a package: `<pkg>/*_test.go`, `<pkg>/testdata/**`,
the new helper files the task text names, and the bookkeeping/docs the workflow requires
(`TASKS.md`, `docs/decisions.md`, `docs/ideas/**`, `AGENTS.md`). Re-measure after a wave of
tasks: the option pays for itself only if the "spec too narrow" count drops to near zero.

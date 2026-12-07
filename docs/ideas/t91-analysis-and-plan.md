# T91 analysis and plan (T110)

Input: `docs/ideas/t91-digest.md` (314 sessions, 6,531 turns, 1,241 denied calls,
335 tool errors, 55 repeated reads, 53 sessions ended on a tool result). Code
read for this audit: `internal/permission/{permission,bash,readonly,hook}.go`,
`internal/tool/builtin/{filestate,read,edit,write}.go`,
`internal/agent/{agent,executor,prompt}.go`, `internal/session/session.go`,
`internal/ui/headless/headless.go`, `cmd/torno-eval/main.go`,
`scripts/run-task.sh`, `eval/tasks/stdin-prompt`. The session files under
`~/.local/state/torno/sessions/` (d8331b50, 4644602f, 866f2ff4) were not opened:
they are outside the working directory, so every statement about them comes from
the digest.

The digest describes sessions recorded before several fixes (T106 allow rules,
T107/T109 sandbox, `defaultTornoArgs`). Each cluster below says whether the
current tree still produces it.

## Root-cause diagnosis

### Bash denials (1,112 of 1,241; 55.2% `no rule allows this call`, 40.7% `requires approval`)

- `A` vs `N` is two texts for one decision. `permission.Before`
  (`internal/permission/hook.go`) turns every `Ask` into
  `agent.Decision{Ask: true, Reason: d.Message()}`. In `-p` mode the consumer in
  `internal/ui/headless/headless.go` (case `agent.PermissionRequest`) answers
  every request with `Deny`, using `e.Reason`, and only falls back to
  `requires approval, which is not available in -p mode` when `Reason` is empty.
  `N` is the engine's own reason (`reasonNoRule` in
  `internal/permission/permission.go`, produced at the end of
  `Checker.decideKeys`); `A` is the empty-reason fallback. Same decision, same
  cost to the model.
- The cost is in what the model reads next. The result is
  `tool "bash" denied: subcommand "<cmd>": no rule allows this call`
  (`internal/agent/executor.go`, `exec`). Nothing says that nobody can approve
  it, so models retry the same intent through other commands: the 684 `N` rows
  are spread over 193 families, 98% of denied inputs appear once. The loop
  guard `maxDeniedStreak = 5` (`internal/agent/agent.go`) only stops a run
  after five consecutive refusals.
- Which commands are still denied today (read from `readOnlyCmd` in
  `internal/permission/bash.go` and `scripts/run-task.sh`):
  - read-only and allowed in the root: `ls`, `cat`, `wc`, `grep`, `echo`, `which`,
    `file`, `stat`, `find` without `-exec/-delete`, `rg`, `head`, `tail`, `cut`,
    `sort`, `uniq`, `diff`, `jq`, `sed -n` with print scripts (`sedArgs`,
    `sedPrintScript`), `git status|diff|log|show|rev-parse|branch`, `go version|list|env`.
    The `sed -n` (84), `grep -n` (36), `grep -rn` (38), `cat` (37) rows of the
    digest are therefore mostly path-outside-root or older-code rows.
  - allowed by `run-task.sh` (`common=(...)`): `make *`, `gofmt *`, `shellcheck *`,
    `go test|build|vet|fmt|list|mod|doc|version`. The `gofmt -l` (70), `go build`
    (42), `go test` (29), `make fmt|check|shellcheck` (40) rows predate T106.
  - still refused by design: `cat >`, `printf >`, `sed -i`, `python3 -`,
    `cp`/`mv` with a link or path outside the root (`checkFileOp`,
    `plainFileOp`), `bash <script>`, anything outside the working directory
    (`Checker.outside`). The system prompt already says bash cannot write files
    (`systemPrompt` in `internal/agent/prompt.go`) but `scripts/run-task.sh`
    `preamble` does not repeat it, and deepseek runs ignore the rule: `cat >`
    (47 rows, 47 sessions), `rm -f`/`rm` of scratch tests (50), `python3` (32),
    `printf` (20), `cp` (12) are scratch-file habits.
- Large token jumps (10k-30k per turn) come from whole-file reads of
  `scripts/run-task.sh` (1,019 lines), `TASKS.md`, `docs/design.md`, `Makefile`.
  `read` already supports `offset` and `limit` (`readInput` in
  `internal/tool/builtin/read.go`), but no prompt tells the model to use them.

### `a directory changed earlier in the command`

`Checker.Check` sets `afterCd = true` when `stateChangingCommand(s) == "cd"` and
`checkFileOp` then adds `Decision{Kind: Ask, Reason: reasonCd}` to every later
file operation (`rm`, `mv`, `cp`, `mkdir`, `touch`) of the same line, even when
the `cd` target is inside the root. `TestFileOpsCdSymlinkBase`
(`internal/permission/fileops_test.go`) pins `cd sub && rm ok.txt` to `Ask`.
This is a security boundary (the scope of `cd` is not modelled: `&&`, `;`,
subshells), so the fix is wording only: the reason does not tell the model what
to do, and the bash tool description already says every call starts in the
working directory. The digest does not tabulate this reason; it hides inside the
`ls`/`rm`/`cd x && ...` families.

### 103 `edit`/`write` without `read`

`FileState.verify` (`internal/tool/builtin/filestate.go`) refuses a file whose
path is not in `seen`. The current message already ends with
`use the read tool on it first` (pinned by `TestUnreadErrorNamesTheReadTool`)
and the system prompt says reading through bash does not count; the 103 rows
predate that text. Residual cause: `files := builtin.NewFileState()` in
`cmd/torno/main.go` is per process, so after `--resume`/`--continue` the model's
history says it read a file while `seen` is empty. Relaxing the guard or
rehydrating from the session is a design change: not specced, needs a decision.

### 55 repeated reads

No `repeated read` string exists anywhere in the current `*.go` tree
(`Read.Run` has no such guard), so the 55 rows come from an older version. No
action. The remaining cost is the whole-file reads above (addressed in T112).

### Eval `dedupe.go` and `ask.sh` denials

- `dedupe.go` (44 rows: write 13, edit 11, `/tmp` write 12, `/tmp` edit 8):
  from before `defaultTornoArgs` in `cmd/torno-eval/main.go` (now
  `--permission-mode acceptEdits`, `Bash(go *)`, `Bash(gofmt *)`). `write` and
  `edit` of a relative path inside the root are `acceptEdits mode` allows in
  `decideKeys`. The `/tmp` rows are the working-directory boundary
  (`Checker.outside`) and stay denied.
- `bash ask.sh` (38 rows, 5 sessions, 0 `A`, 38 `N`): the `stdin-prompt`
  scenario (`eval/tasks/stdin-prompt/prompt.md`) can only be checked by running
  the script, and `bash <script>` has no allow rule in `defaultTornoArgs`. The
  model cannot verify its own fix, so it retries `bash ask.sh <<< 'y'` variants.
  An allow rule that runs a model-written script is a security-relevant choice:
  T115 is gated on an explicit decision.

### Non-converging sessions (d8331b50, 33b56932, fb682a1a: 80-100 turns, ended on a tool result)

`Agent.loop` (`internal/agent/agent.go`) ends with `end(ReasonMaxTurns)` after
`a.cfg.MaxTurns` iterations. `TurnEnd.Reason` is only emitted as an event: the
recorder gets `RecordMessage`, `RecordCompaction` and `RecordUsage` lines and
nothing else, so a session file ends on its last tool result whatever the reason
(max turns, loop detected, denied streak, cancel, error). That is why 53
sessions look the same and 28 of them sit at exactly 50/60/80/100 turns. d8331b50
(100 turns, 4 denials, 11.8M input tokens) is unexplained by denials: the
digest points at repeated whole-file reads, which T112 targets, but the cause
cannot be proven until the end reason is persisted (T114).

## Prioritized roadmap

Ordered by expected wasted turns removed. No security boundary is relaxed by
T111-T114; T115 is gated.

| Spec | Fix | Evidence | Boundary that must stay intact |
|---|---|---|---|
| T111 | `-p` denial text tells the model not to retry or route around the call | 1,241 denials, 90% bash, 98% one-off inputs | decision logic untouched: only the text sent to the model |
| T112 | `run-task.sh` preamble: no scratch files, no bash writes, no `cd`, read big files with offset/limit | `cat >` 47, `rm` 50, `python3` 32, `printf` 20, `cp` 12; token jumps +10k to +30k on `run-task.sh`/`TASKS.md` | preamble must stay byte-identical in `scripts/scripts_test.go`; no new `--allow` |
| T113 | `reasonCd` says what to do instead | `a directory changed earlier` asks on every `cd x && rm y` | `afterCd` still asks; `TestFileOpsCdSymlinkBase` unchanged |
| T114 | persist the end reason in the session JSONL | 53 sessions end on a tool result, 28 at 50/60/80/100 turns | agent still does not import `internal/session`; resume ignores the new line type |
| T115 | eval `stdin-prompt` can run `ask.sh` (gated) | 38 denials in 5 sessions | only `bash ask.sh *`, only in `cmd/torno-eval` defaults; needs a `docs/decisions.md` entry first |

Not specced (needs a decision, not code): rehydrating `FileState` on resume;
relaxing `afterCd` for an in-root `cd`; allowing `/tmp` scratch writes. Not
actionable: repeated-read guard (gone), `dedupe.go` denials (fixed), `gofmt`/
`go build`/`make` denials (fixed by T106).

Running the specs: `scripts/run-task.sh N SLUG docs/specs/tN.md --model coder`.
Each spec has `paths:` and `tests:` lines at the top and is independent of the
others, except that T112 and T113 touch different files and can run in parallel.

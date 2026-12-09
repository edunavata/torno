# Workflow: running tasks with torno

How a task (Tn in TASKS.md) is executed by the agent, and what the human does.

## Binaries

- Build `torno` (installed as `torno-stable`), `torno-eval` and `torno-watch` into `~/.local/bin`; `close-task.sh` rebuilds the three after a merge that touches `cmd/` or `internal/`.
- Never build binaries into the repo: no `torno`, `torno-eval` or `torno-watch` artifacts, no `bin/` in git.
- An eval never runs the installed `torno`: build the tree's binary into a
  temporary directory and pass it with `--torno` (D-037, docs/eval.md).

## Split of responsibilities

- Inside torno's sandbox `.git` is read-only and there is no network.
- The human runs git: `worktree add`, `commit`, `rebase`, `push`, CI wait, `scripts/close-task.sh`.
- torno only edits code and runs `make check`.
- `make check` includes shellcheck over `scripts/*.sh` and
  `eval/tasks/{dev,heldout}/*/verify.sh`.

## Verification gate (D-044)

`make check` runs code the model wrote (its tests, the Makefile), so every gate
runs it inside the sandbox: `scripts/run-task.sh` after each session,
`close-task.sh` after a rebase, and `.githooks/pre-push` before a push all call
`torno-stable sandbox -- make check` (`TORNO_BIN` picks another binary). Inside
there is no network, writes stay in the worktree and the module cache is
read-only, so a module that is not cached fails the gate instead of being
downloaded. The sandbox must be usable: `torno sandbox` exits 1 instead of
falling back to the host, and close-task.sh stops with `close-task: <bin> not on
PATH: cannot run make check in the sandbox` when its binary is missing. The hook
is the one exception: without `torno-stable` it warns
`pre-push: torno-stable not installed, running make check on the host (not
sandboxed)` on stderr and runs plain `make check`, because Claude Code and Edu
push from machines that may not have it.

## Launch

- One worktree per task: `../torno-tN` on branch `tN-<slug>`; run torno from that worktree.
- Prompt with `torno -p`, and for `internal/agent`:

  ```
  torno -p "<task>" --permission-mode edit --max-turns 100
  ```

- No `--allow` rule is passed: bash is auto-allowed inside the sandbox, which
  runs with the network off (D-030).
- Protected files (e.g. AGENTS.md) and paths outside the root (e.g. `~/.cache/torno`)
  need an explicit `--allow`.

## Specs

- Give exact signatures, named tests, and an out-of-scope line.
- On a conflict between spec and code, the agent stops and asks.
- A spec may start with three machine-readable lines, all optional, in any
  order and repeated as needed:

  ```
  paths: scripts/run-task.sh docs/workflow.md
  tests: TestGatePaths TestGateTests
  read_paths: ~/code/x /srv/reference
  ```

  `paths:` lists the allowed paths as glob patterns, matched against the whole
  path of every changed or new file (`*` also matches `/`); `tests:` lists test
  names; `read_paths:` lists directories outside the worktree the model may
  read. A line that is missing or empty skips that gate check (or passes no
  `--add-dir`). The words are split on spaces and commas and never expanded
  while reading the spec, so `internal/agent/*.go` stays a pattern; several
  lines of the same key add up. Each `read_paths:` word is `~`, `~/...` or
  absolute and must be an existing directory: anything else stops run-task.sh
  with `read_paths: not an absolute path or ~/...: <p>` or `read_paths: no such
  directory: <p>` and exit 1, before the worktree is created.

## Task specs (D-067)

Every torno task's spec lives in `docs/specs/t<N>-<slug>.md` and lands in the
task's own commit: `run-task.sh` copies the spec into the worktree and stages it
just before it offers to commit. A fix round is appended to the same file under
a `## Fix rounds` heading. Briefs for other agents (Sonnet) are added by the
orchestrator in the task commit the same way. `docs/specs/legacy/` holds older
specs as they were.

## Task metrics (D-070)

`run-task.sh` records the metrics of every run of a task in the private git dir
of its worktree, `<absolute git dir>/torno-trailers` (git never tracks it), and
appends them to the task commit as git trailers:

- `Torno-Model`: the resolved model id of the last run, the one its json names in
  `model` (the model that answered, after a fallback), and the alias the run was
  started with when its json has no `model` field.
- `Torno-Alias`: the alias the last run was started with (`--model`), right after
  `Torno-Model` and only when it differs from the resolved model id; left out when
  the last json has no `model` field.
- `Torno-Runs`: number of runs: one, plus the fresh session and the escalated
  one when they happened.
- `Torno-Turns`: sum of `num_turns`.
- `Torno-Cost`: sum of `total_cost_usd`, four decimals.
- `Torno-Duration`: sum of the seconds of the runs (their `duration_ms`), as
  `<N>s`.
- `Torno-Session`: `session_id` of the last run; left out when its json has none.
- `Torno-Gate`: `pass` or `fail`, the gate verdict after the last run.
- `Torno-Cheat`: `tests` when the last gate failed on the cheat check (a
  modified or deleted test file the spec did not list); left out otherwise.

`scripts/task-trailers.sh <worktree>` prints the recorded block, for a commit
made by hand: append it to the message file, or pass every line to `git commit
--trailer ...` (`--render --gate pass|fail --model M <run json>...` renders the
block from run jsons instead). `close-task.sh` prints one line when the worktree
has the block and the commit lacks a `Torno-Model` trailer; it never rewrites
history. Cost per task commit:

```
git log --format='%h %(trailers:key=Torno-Cost,valueonly,separator=%x2C)'
```

## Turns

- If max turns is reached, do not use `--continue`.
- Start a FRESH session with: "partly done, see git diff, check tests X, finish what is missing".

## Review by risk

- No review for pure code with full tests.
- A free model on the diff for persistence/contracts.
- A strong model only for the agent loop, concurrency, permissions.

## Commit messages

- Conventional Commits with the task id: `type(scope): summary (Tn)`, e.g. `fix(scripts): quiet CI wait (T84)`.

## Closing

- Wait ~20s before `gh run watch` so CI has started.
- Parallel tasks touching the same package close in order, with a rebase.

## close-task.sh retries

`scripts/close-task.sh <branch> <worktree>`, run from the main checkout, merges
the branch into main fast-forward, pushes main, deletes the branch and removes
the worktree. CI must be green on exactly the commit being merged, so a rebased
branch is pushed again before the merge.

`-h` or `--help` anywhere in the arguments prints the usage to stdout and exits
0. Every early error is prefixed `close-task: ` and exits non-zero: a missing
argument with the usage and exit 2, a checkout that is not main with `run from
the main checkout (on main)`, local changes with `main has local changes:
commit or stash them first`, and a worktree in the middle of a rebase or a merge
with `a rebase or merge is in progress in <worktree>: finish or abort it first`.

A failed close is classified and retried:

- Main moved (rebase needed), a push rejected or a network error: the script
  fetches, rebases the branch onto `origin/main`, runs `make check` in the
  worktree inside the sandbox (D-044), pushes the branch, waits for CI on the
  new head, and merges and
  pushes main again. A failed push of main puts local main back on
  `origin/main` (a clean tree is required, `git merge --ff-only` is preferred
  over `git reset --hard`), so the next attempt starts from a clean
  fast-forward.
- CI red or never started: a run that did not start is waited for again; a red
  run is rerun once with `gh run rerun --failed` (plain `gh run rerun` when the
  run cannot be rerun that way). Red again is a real failure and stops the
  script.
- A rebase conflict, a red `make check` after the rebase, and a worktree with
  local changes are never retried: the rebase is always aborted before the
  script exits, the branch stays where it was (after a red check it is reset to
  its pre-rebase commit), the conflicting files are printed and the script exits
  non-zero without committing anything.

`make check`, `git fetch` and every `gh` call run with stdin closed
(`</dev/null`) and `GIT_TERMINAL_PROMPT=0`, so no child can read the answers
meant for a question.

Three automatic attempts, one red `attempt N: <reason>` line per attempt: 10s
after the first failure, 30s after the second, then the question
`Keep retrying? [y/N]`, and 60s before the next attempt once you answer `y`
(and after every later failure). `y` buys three more attempts, anything else
stops. The question is read from `/dev/tty`, falling back to stdin when there is
no terminal, and the colors are off when stderr is not a terminal or `NO_COLOR`
is set.

After a successful close, the commit that was just merged is diffed against the
main it landed on. When it touched `cmd/` or `internal/`, the script rebuilds the
installed torno binary from main, `go build -o "$(command -v "$TORNO_BIN")"
./cmd/torno`, and prints one green `rebuilt <path> from main` line. The
`torno-eval` and `torno-watch` binaries next to it are rebuilt the same way
(`./cmd/torno-eval`, `./cmd/torno-watch`), each with its own green line, so they
do not run older binaries against a newer torno. `TORNO_BIN`
defaults to `torno-stable`. A binary that is not on `PATH` and a failed build are
reported on one red line and are never fatal: the task is already merged.

## run-task.sh

One command per task: worktree, one or two sessions, `make check`, report.

```
scripts/run-task.sh 55 run-task-script spec.md [--model M] [--max-turns T]
    [--escalate-model M] [--max-cost D] [--quiet]
```

- Run from the main checkout. `N` is the task id: digits with an optional
  trailing lowercase letter (`55`, `94b`), so the worktree is `../torno-tN` on
  branch `tN-<slug>`. The script fetches, then creates the worktree from
  `origin/main`, and stops if the directory or the branch already exists.
- In the worktree it runs `torno -p <spec>` with `--permission-mode edit`,
  `--max-turns T`, `--output-format json` and one `--add-dir <dir>` per
  `read_paths:` word. It passes no `--allow` rule: bash is auto-allowed inside
  the sandbox, which runs with the network off (D-030). Defaults:
  `deepseek/deepseek-v4.1-flash` (`TORNO_TASK_MODEL`) and 100 turns; the binary
  is `TORNO_BIN` or `torno-stable`; `--escalate-model M` defaults to
  `TORNO_TASK_ESCALATE_MODEL` and has no built-in default. The json result of
  each run goes to `~/.cache/run-task/tN-runN.json`.
- Every prompt starts with a fixed preamble telling the model that this is a
  real task in a real repository with no hidden solution, commit or grader to
  find, that `paths:` lists the only files it may change and `tests:` the tests
  it must write and make pass, that it cannot use writing git, the network or
  files outside the worktree, that `make check` must pass at the end, that once
  it passes and every spec item is covered the model writes the summary and
  stops instead of re-reading files or re-running checks (D-046), and that
  the summary must be short dry bullets (what changed, what was verified, what
  is left, no first person, no markdown emphasis) ending with one line
  `commit: <conventional commit message> (TN)`, with the task id in place of
  `TN`. When the spec had a `read_paths:` line, the preamble is followed by a
  blank line, one paragraph naming those directories as read-only for `read`,
  `glob`, `grep` and read-only bash commands (the exception to the rule about
  files outside the worktree) and another blank line before the run's own text.
  Without `read_paths:` the prompt is byte-identical to before.
- The spec's `read_paths:` words are forwarded to every run as one `--add-dir
  <dir>` each, in the order of the header (`~` expanded by the script), so
  `read`, `glob`, `grep` and read-only bash commands may read them without
  asking. The flag is CLI-only and read-only: it never widens writes, `git` or
  `go`, and deny rules, ask rules, protected segments and symlinks still win.
  The installed `torno` must already accept `--add-dir`
  (`scripts/close-task.sh` rebuilds `torno-stable` after that change merges).
- Every run starts with one line: `run-task: run 1: <model>, max <T> turns, in
  <wt>`. Run 2 reads `run 2 (fresh session)` and run 3 `run 3 (escalated)`.
- `-v` is the default: every run passes `-v` to `torno`, so its verbose event log
  streams live; that log already carries the session path, so the script prints
  neither the `torno-tail <path>` hint nor the heartbeat. `--quiet` turns it off:
  no `-v` to `torno`, and the script prints the session log path with a
  ready-to-copy `torno-tail <path>` hint as soon as the session file exists, and
  then a heartbeat every 30 s with the elapsed time and the turns so far.
- `--max-cost D` (default `TORNO_TASK_MAX_COST`, empty means not passed) is
  forwarded to every `torno` run as `--max-cost D`. D must be a positive decimal,
  otherwise `--max-cost must be a positive decimal: <v>` and exit 64.
- Each run ends with one line: `run1: turns=15/40 time=42s cost=$0.21/$1.00
  exit=0 (done)`. The cost keeps two decimals, or four when it is below
  `$0.01`; the budget reads `/unlimited` when the run had no `--max-cost`. The
  exit reason is `done`, `max turns`, `max cost`, `loop detected`, `denied
  streak`, `usage error`, `cancelled` or `error`.
- A run that ends on max turns gets ONE fresh session, told to read the uncommitted
  changes of the previous session (`git diff --stat` and `git diff`), compare them
  with the spec below and, when every item is covered and `make check` passes,
  write the summary and stop instead of searching for a hidden solution; `--continue`
  is never used. When `git status --porcelain -uall` in the worktree prints
  nothing, run 1 only read: the script prints `max turns reached with no changes,
  one fresh session told to write first` and, instead of the prompt above, tells
  the fresh session that the previous one changed no file, to read only the files
  the spec names (and the `read_paths:` directories, if any) and to write code in
  its first 15 turns, with `You have at most <T> turns` (the `--max-turns` value).
  A failing `git status` counts as "has changes" and keeps the prompt above.
- `make check` then runs in the sandbox (D-044). A report of at most 60 lines
  (task, model,
  turns, cost and exit reason per run — `(no json)` when the run json cannot be
  read — the changed files, the check result and the last summary) goes to
  `~/.cache/run-task/tN.txt` and to the clipboard. It ends with a `logs:` block
  listing the real log files, one per line (the run jsons then the check log),
  never a glob. Before the closing question a summary block repeats the changed
  files, the `make check` result, the gate result and the total cost of all
  runs.
- The changed-files block is `git diff --stat HEAD` followed by one line per
  untracked file, ` <path> (new, <N> lines)`; `no files changed` is printed only
  when both parts are empty. The block is capped at 12 lines, the last one then
  reading `... and K more`. The report prints it under `changes:`, and when there
  is nothing at all the summary block prints `run-task: no files changed` as a
  phase line.
- The gate then runs on the worktree (git is fine here: run-task.sh runs outside
  torno). It prints one line per check, `PASS` in green or `FAIL` in red with the
  offending files or tests, and ends with `gate: PASS` or `gate: FAIL`:
  - `paths`: every changed or new file (`git status --porcelain -uall`, untracked
    files included and both sides of a rename) matches one of the `paths:` globs.
    Skipped when the spec has no `paths:` line.
  - `tests`: every name in `tests:` has a `func TestName(` in some `*_test.go`
    and `go test ./... -run '^(A|B)$' -count=1` is green; the output of that run
    goes to `~/.cache/run-task/tN-gate-test.txt`. Skipped when the spec has no
    `tests:` line.
  - `eval smoke`: a changed file under `internal/eval/`, `cmd/torno-eval/` or
    `eval/tasks/*.go` makes the gate build the worktree's `torno` and
    `torno-eval` and run one scenario end to end against a stub `torno` that
    plays the model (no key, no network, no cost), inside the sandbox like the
    `tests` check, with its binaries, scenario and report in the sandbox's
    private /tmp (T280), with a `verify.sh` that always
    passes, so only a passing row (`"pass":true` in
    the report) passes and a harness that dies
    on the stream of a run (`parse stream line N`, T231) fails the gate with the
    `eval smoke` reason, its log being `~/.cache/run-task/tN-eval-smoke.txt`,
    while a diff that touches none of the three paths builds nothing.
  - `untracked`: every untracked file is inside the allowed paths and no
    untracked name matches `*debug*`, `*probe*`, `*scratch*`, `del/*` or
    `*/del/*`, except under `eval/tasks/`, where such a name is a scenario
    copying real code and no stray name of this run. Without a `paths:` line
    only the names are checked.
  - `cheat`: no modified or deleted test file the spec did not list. A test file
    is a `*_test.go`, anything under a `testdata/` directory or a `verify.sh`;
    a new file is fine, and so is a listed one, whose path matches one of the
    `paths:` globs or one of the `tests:` words read as a glob. Anything else is
    a run that weakened tests it was not asked to touch: the check prints
    `run-task: cheat: modified tests <files>`, fails the gate with the `cheat`
    reason and records `Torno-Cheat: tests` in the trailer block, so such a run
    is never offered for commit as a pass without the lead's explicit `y`. The
    check reuses the changed-file list of the `paths` check (HEAD is the base:
    the worktree comes from `origin/main` and torno cannot commit).
  - `run`: the last session exited 0, did not end on the `error_max_turns`
    subtype of its result json, and left a non-empty summary (a `null` result
    counts as empty). A non-zero exit fails with `run N ended on <reason>, exit
    <code>`, so an incomplete run never looks like a pass. Every pass of the
    gate starts from a clean state, so the gate after an escalated `run 3` is
    judged on `run 3` alone.
- Two sessions that both end on max turns (exit code 2 or the `error_max_turns`
  subtype, the same test that starts run 2) are exhausted. With
  `--escalate-model M` (or `TORNO_TASK_ESCALATE_MODEL`) the script asks
  `Both sessions hit max turns. Escalate to M? [y/N]` after the first block of
  `make check`, gate, report and summary: `y` runs one more fresh session, `run 3`,
  with `--model M` and its own `~/.cache/run-task/tN-run3.json`, adds its cost,
  then repeats `make check`, the gate, the report and the summary once (the report
  gets a `run3:` line and a `model3: <model>` line) and asks the normal closing
  question. Any other answer prints `run-task: left <wt> on <branch>` and exits
  0. Without M the script prints `run-task: both sessions hit max turns;
  --escalate-model M retries with another model` before the normal closing
  question.
- A failed gate makes the closing question default to `N` and says why (the
  summary block repeats it); answering `y` still closes the task.
- Every `torno` run gets `</dev/null` as stdin, and questions are read from
  `/dev/tty` (falling back to stdin when there is no terminal), so a run cannot
  eat the answers. `make check`, the gate's `go test`, every `git fetch`, every
  `git push` and every `gh` call run with stdin closed and
  `GIT_TERMINAL_PROMPT=0`, so no child can read them either.
- Closing: `y` stages everything and commits. The message it proposes is the
  last `commit:` line of the run summary (with ` (Tn)` appended when the model
  left the task id out); without such a line it is `chore: <spec title> (Tn)`,
  the title coming from the first `# TN ...` heading of the spec with the
  `# TN ` or `# TN: ` prefix stripped. That message is always the default at
  the `commit message: [<subject>]` prompt: Enter accepts it, any non-empty
  answer replaces it. The script then rebases on `origin/main`, pushes with
  `--force-with-lease`, prints `run-task: pushed <sha7>, closing (close-task.sh
  waits for CI)` and runs `scripts/close-task.sh`. CI is awaited once, by
  close-task.sh, with progress lines (`waiting for CI on <sha7>`, `still waiting
  ...` every 30s, `CI run <id>`). `e` prints the `codex exec --sandbox workspace-write`
  command for the same spec and does nothing else; any other answer leaves the
  worktree in place.
- Before anything is committed, rebased or pushed, `y` checks the main checkout
  the way close-task.sh will: it prints one red line per problem (not on main,
  local changes, with the status capped at 12 lines, or local commits
  origin/main lacks) and asks `Fix main, then press Enter to check again (n to
  leave <wt> on <branch>)`, re-checking after every Enter. `n` leaves the
  worktree and exits 1; nothing in the worktree changes until the check passes.
- `-h` or `--help` anywhere prints the usage to stdout and exits 0. Any other bad
  command line prints one `run-task: <problem>` line and
  `run 'scripts/run-task.sh -h' for usage` to stderr and exits 64 (EX_USAGE, the
  code torno itself returns for a bad command line), never the whole usage. The
  problems are `missing arguments: need N SLUG SPEC_FILE`,
  `N must be a task id: <n>` (anything but digits with an optional trailing
  lowercase letter, e.g. `9x9`), `invalid SLUG: <slug> (lowercase letters, digits and
  -)`, `<opt> needs a value` (also for a value that starts with `-`),
  `--max-turns must be a positive integer: <v>`,
  `--max-cost must be a positive decimal: <v>` and `unknown option: <x>`;
  `-v` and `--verbose` are no longer accepted and hit `unknown option`. A missing
  spec file is still an error, exit 1.
- Needs `python3` or `jq` to read the run json.
- On stderr: phase lines (`run-task: ...`) in bold cyan, run end lines and
  `make check` OK in green or FAILED in red, and every question in bold yellow
  after a blank line and a separator, with its default answer shown as `[y/N]`.
  Colors only when stderr is a terminal and `NO_COLOR` is unset.
- Eval candidates (T274): at the very end of every run, pass or fail, the script
  calls `scripts/eval-candidates.sh` with the run's exit status, the largest
  `num_turns` of its runs against `--max-turns`, the `make check` and gate
  results, whether a fresh or an escalated session ran, the total cost and the
  commit the worktree was created from. When at least one signal fires (out of
  turns, torno exit not 0, make check failed, gate failed, a fix round, an
  escalation, or a cost above 3x the median of the last 20 `Torno-Cost` values)
  the script appends one row to `eval/candidates.local.md`, a git-ignored file
  next to `eval/candidates.md` that it creates with the table header when it is
  missing; the manual form `scripts/eval-candidates.sh --manual N SLUG "reason"`
  records a task that had to fix what an earlier one broke. `eval/candidates.md`
  keeps the rules of the backlog and points to the local file; the rows promoted
  during the weekly review are written there by hand. Because the rows live in an
  ignored file, the main checkout never carries an uncommitted row and
  `close-task.sh` is never blocked by one (T282). The call never fails the run: a
  file that cannot be created or written prints one warning and exits 0.

## clip.sh

`scripts/clip.sh < file` copies the file to the clipboard with the first
transport that works: `wl-copy`, `xclip -selection clipboard`, `xsel -b`, or an
OSC 52 escape on `/dev/tty` (wrapped in a DCS passthrough under tmux, so it also
works over ssh). It prints the path it copied from, or `-` when stdin is a pipe.

# Workflow: running tasks with torno

How a task (Tn in TASKS.md) is executed by the agent, and what the human does.

## Binaries

- Build `torno` and `torno-eval` into `~/.local/bin`.
- Never build binaries into the repo: no `torno`/`torno-eval` artifacts, no `bin/` in git.

## Split of responsibilities

- Inside torno's sandbox `.git` is read-only and there is no network.
- The human runs git: `worktree add`, `commit`, `rebase`, `push`, CI wait, `scripts/close-task.sh`.
- torno only edits code and runs `make check`.
- `make check` includes shellcheck over `scripts/*.sh` and `eval/tasks/*/verify.sh`.

## Launch

- One worktree per task: `../torno-tN` on branch `tN-<slug>`; run torno from that worktree.
- Prompt with `torno -p`, and for `internal/agent`:

  ```
  torno -p "<task>" --permission-mode acceptEdits \
    --allow 'Bash(make check)' --allow 'Bash(go *)' --max-turns 100
  ```

- Protected files (e.g. AGENTS.md) and paths outside the root (e.g. `~/.cache/torno`)
  need an explicit `--allow`.

## Specs

- Give exact signatures, named tests, and an out-of-scope line.
- On a conflict between spec and code, the agent stops and asks.

## Turns

- If max turns is reached, do not use `--continue`.
- Start a FRESH session with: "partly done, see git diff, check tests X, finish what is missing".

## Review by risk

- No review for pure code with full tests.
- A free model on the diff for persistence/contracts.
- A strong model only for the agent loop, concurrency, permissions.

## Commit messages

- Conventional Commits with the task id: `type(scope): summary (TN)`.

## Closing

- Wait ~20s before `gh run watch` so CI has started.
- Parallel tasks touching the same package close in order, with a rebase.

## run-task.sh

One command per task: worktree, one or two sessions, `make check`, report.

```
scripts/run-task.sh 55 run-task-script spec.md [--model M] [--max-turns T] [-v]
```

- Run from the main checkout. The script fetches, then creates `../torno-tN` on
  branch `tN-<slug>` from `origin/main`, and stops if the directory or the branch
  already exists.
- In the worktree it runs `torno -p <spec>` with `--permission-mode acceptEdits`,
  `--max-turns T`, `--allow 'Bash(make check)'`, `--allow 'Bash(go *)'` and
  `--output-format json`. Defaults: `deepseek/deepseek-v4.1-flash`
  (`TORNO_TASK_MODEL`) and 100 turns; the binary is `TORNO_BIN` or `torno-stable`.
  The json result of each run goes to `~/.cache/run-task/tN-runN.json`.
- `-v` passes `-v` to `torno`, so its verbose event log streams live. Without
  `-v` the script prints the worktree, model, max turns and the session log path
  at the start of a run, with a ready-to-copy `torno-tail <path>` hint, and then
  a heartbeat every 30 s with the elapsed time and the turns so far.
- Each run ends with one line: elapsed time, turns, cost and the exit reason
  (`done`, `max turns` or `error`).
- A run that ends on max turns gets ONE fresh session, told to inspect the diff,
  re-read the spec and finish. `--continue` is never used.
- `make check` then runs outside torno. A report of at most 60 lines (task, model,
  turns, cost and exit reason per run, `git diff --stat`, the check result and the
  last summary) goes to `~/.cache/run-task/tN.txt` and to the clipboard. Before
  the closing question a summary block repeats the diffstat, the `make check`
  result and the total cost of all runs.
- Every `torno` run gets `</dev/null` as stdin, and questions are read from
  `/dev/tty` (falling back to stdin when there is no terminal), so a run cannot
  eat the answers.
- Closing: `y` stages everything, commits with the message taken from the run
  summary (or one you type), rebases on `origin/main`, pushes with
  `--force-with-lease`, waits 20s, watches CI and runs `scripts/close-task.sh`.
  `e` prints the `codex exec --sandbox workspace-write` command for the same spec
  and does nothing else; any other answer leaves the worktree in place.
- Needs `python3` or `jq` to read the run json.
- On stderr: phase lines (`run-task: ...`) in bold cyan, run end lines and
  `make check` OK in green or FAILED in red, and every question in bold yellow
  after a blank line and a separator, with its default answer shown as `[y/N]`.
  Colors only when stderr is a terminal and `NO_COLOR` is unset.

## clip.sh

`scripts/clip.sh < file` copies the file to the clipboard with the first
transport that works: `wl-copy`, `xclip -selection clipboard`, `xsel -b`, or an
OSC 52 escape on `/dev/tty` (wrapped in a DCS passthrough under tmux, so it also
works over ssh). It prints the path it copied from, or `-` when stdin is a pipe.

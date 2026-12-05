# Workflow: running tasks with torno

How a task (Tn in TASKS.md) is executed by the agent, and what the human does.

## Binaries

- Build `torno` and `torno-eval` into `~/.local/bin`.
- Never build binaries into the repo: no `torno`/`torno-eval` artifacts, no `bin/` in git.

## Split of responsibilities

- Inside torno's sandbox `.git` is read-only and there is no network.
- The human runs git: `worktree add`, `commit`, `rebase`, `push`, CI wait, `scripts/close-task.sh`.
- torno only edits code and runs `make check`.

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

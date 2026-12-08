# torno

Coding agent in Go (personal project). Design: docs/design.md. Do not read it all:
open only the relevant section (§2 architecture and interfaces, §3 scope, §4 milestones).
The code as it is: docs/architecture.md. External contract (flags, exit codes, JSON, stdout/stderr): docs/cli-contract.md;
any change to it updates that file in the same commit. Current milestone: docs/plan-improvement.md.
Tasks in TASKS.md. Do only the task you are asked to do.

<!-- Note for the maintainer: keep this file short (<100 lines). It is loaded on every request. -->

## Rules
1. Robust core before features.
2. Do not invent design: if something is not in docs/design.md or the task, stop and ask.
3. No "just in case" abstractions. Only the interfaces from the design.
4. No future milestones, not even sketched out.
5. Git: follow the section below for your agent type.

## If you are torno (sandboxed run)
- `.git` is read-only, and there is no network unless the user config allows hosts (`network_allow`).
- Never run git commands that write, and never push.
- Change files with the edit and write tools; use bash for commands such as `go test` and `make check`.
- Finish with a short summary and ONE line `commit: type(scope): summary (Tn)`, or `blocked: <what is missing>` if you cannot complete the task.
- The human or `scripts/run-task.sh` does all git.

## Other agents (Claude Code, Codex, ...)
- After `git pull`, re-read AGENTS.md before starting.
- Starting task Tn: `git pull --ff-only` on main, then a worktree `../torno-tn` on branch `tn-<slug>`.
- Work only in that worktree. When done: `make check`, summary, proposed commit, then WAIT for OK.
- With OK: commit, push, `gh run watch`. If CI is green: rebase on main if needed.
- Close a task only with `scripts/close-task.sh <branch> <worktree>`, run from the main checkout.
- Mark the task [x] in TASKS.md in the task's own commit.
- Commit messages follow Conventional Commits: `type(scope): summary (Tn)`, e.g. `fix(scripts): quiet CI wait (T84)`.
- Task runs with torno: see docs/workflow.md. Every task spec is committed in its task commit as docs/specs/t<N>-<slug>.md (D-067).
- Force-push is forbidden on main. On your own task branch, after a rebase, use --force-with-lease.
- Never rewrite main, never merge with red CI.
- The pre-push hook (`make check`) stays on.
- In parallel batches the orchestrator marks tasks [x] in one chore commit per wave instead of in each task commit.
- Implementers ask the orchestrator, not the maintainer. The orchestrator decides technical questions by engineering standard and the most conservative security option, logs each decision in docs/decisions.md, and escalates to the maintainer only important technical or strategic decisions.

## Commands
- Everything, same as CI: `make check` (gofmt, vet, build, test -race)
- Single test: `go test -race -run TestName ./internal/package`
- Format: `make fmt`
- Run: `go run ./cmd/torno -p "task"`

A task is not finished until `make check` passes.

## Package dependencies
- cmd/torno: flags and wiring only, no logic.
- internal/agent must not import internal/ui or internal/llm/openai.
- internal/llm/openai is the only package that speaks HTTP with the model.
- internal/ui/* only consumes events from agent; never the reverse.

## Go
- Go 1.27. Standard library by default.
- Allowed dependencies: github.com/BurntSushi/toml, mvdan.cc/sh/v3.
  Anything else: ask first and explain why.
- Every blocking function takes context.Context as its first parameter and respects it.
- No goroutine without a clear way to terminate.
- Wrap errors with `fmt.Errorf("...: %w", err)`. No panic outside main.
- A tool failure returns to the model as `Result{IsError: true}`; it does not stop the loop.
- Log with log/slog. Never log API keys or Authorization headers.
- Package and exported type comments in English, concise.

## Tests
- Table-driven tests. No network in `go test`: test the provider with httptest and
  recorded SSE responses in testdata/.
- Tests against live OpenRouter: `live` build tag, require OPENROUTER_API_KEY,
  and never run by default.
- Every handled provider error (429, 5xx, mid-stream error, invalid JSON) has
  its own test with a recorded response.
- Run tests without `-v`: that way only failures are printed.

## When finished
Summarize in a few lines: what you did, what you left out, and any questions you have.

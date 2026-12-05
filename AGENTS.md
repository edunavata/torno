# torno

Coding agent in Go (personal project). Design: docs/design.md. Do not read it all:
open only the relevant section (§2 architecture and interfaces, §3 scope, §4 milestones).
Tasks in TASKS.md. Do only the task you are asked to do.

<!-- Note for Edu: keep this file short (<100 lines). It is loaded on every request. -->

## Rules
1. Robust core before features.
2. Do not invent design: if something is not in docs/design.md or the task, stop and ask.
3. No "just in case" abstractions. Only the interfaces from the design.
4. No future milestones, not even sketched out.
5. Git: follow the Git workflow section.

## Git workflow
- Starting task Tn: `git pull --ff-only` on main, then a worktree `../torno-tn` on branch `tn-<slug>`.
- Work only in that worktree. When done: `make check`, summary, proposed commit, then WAIT for OK.
- With OK: commit, push, `gh run watch`. If CI is green: rebase on main if needed.
- Closing is ONE chain joined with `&&`, never `;`, in this order: `git merge --ff-only tn-<slug>`,
  `git push origin main`, check `origin/main` == the branch (`git rev-parse`), and only then
  `git push origin --delete tn-<slug>`, `git worktree remove ../torno-tn`, `git branch -d tn-<slug>`.
  If main has local changes, stop and ask.
- Never force-push, never rewrite main, never merge with red CI.
- The pre-push hook (`make check`) stays on.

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
- Allowed dependencies: github.com/BurntSushi/toml, mvdan.cc/sh/v3, and from the
  TUI milestone onward, charm.land/bubbletea/v2, lipgloss/v2, and bubbles/v2.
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

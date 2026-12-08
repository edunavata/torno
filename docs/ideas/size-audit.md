# Size and dead code audit (T209)

Pillar 4, now "small and understandable" (D-075). Scope: production and test Go
of the module (`cmd/`, `internal/`, `eval/mutate`, `eval/tasks`), plus the
scenario copies under `eval/tasks` counted apart. Nothing here is changed in
this task.

Method: `go list ./...` + `wc -l`; `go vet ./...`; `staticcheck` and `deadcode`
are not installed and nothing was installed, so unexported dead code was found
by grep: for every unexported func, type, const and var declared in a package,
count `\bname\b` over that package's files (build-tagged ones included) and split
production from `_test.go` references. Exported symbols were checked the same
way repo-wide, then read by hand for indirection (method values, interfaces).
Struct fields and unreachable branches were not audited.

## 1. Lines of Go per package (production vs tests)

| package | prod | test | prod files |
|---|---:|---:|---:|
| `internal/permission` | 2581 | 2475 | 5 |
| `internal/tool/builtin` | 2226 | 2188 | 10 |
| `internal/eval` | 2106 | 2293 | 4 |
| `cmd/torno` | 1758 | 2371 | 4 |
| `internal/watch` | 1688 | 1197 | 8 |
| `internal/agent` | 1593 | 3358 | 9 |
| `internal/netproxy` | 1175 | 1552 | 7 |
| `eval/mutate` | 1151 | 756 | 7 |
| `internal/shell` | 1098 | 1986 | 9 |
| `cmd/torno-eval` | 1046 | 2232 | 1 |
| `internal/llm/openai` | 762 | 945 | 4 |
| `internal/ui/headless` | 649 | 1458 | 3 |
| `internal/session` | 448 | 1214 | 3 |
| `internal/config` | 412 | 801 | 1 |
| `cmd/torno-watch` | 330 | 76 | 1 |
| `internal/compact` | 257 | 649 | 4 |
| `internal/llm/catalog` | 248 | 226 | 2 |
| `internal/llm` | 186 | 76 | 3 |
| `internal/scratch` | 158 | 231 | 1 |
| `internal/instructions` | 96 | 125 | 1 |
| `internal/tool` | 93 | 61 | 2 |
| `eval/tasks` | 92 | 380 | 1 |
| `internal/llm/backoff` | 23 | 16 | 1 |
| `internal/id` | 16 | 18 | 1 |
| `scripts` | 0 | 3070 | 0 |
| **total** | **20192** | **29754** | 92 |

- `cmd/` + `internal/` alone: 18949 production / 25548 tests. D-075 recorded
  16k / 22k, so about 3k production lines arrived after that decision.
- `scripts` is a zero-production package: a Go test harness for the shell
  scripts (`scripts/*_test.go`), 3070 lines.
- Scenario copies, not built by `go build ./...`: 42 scenarios, 84 `repo` +
  `solved` directories, 165 Go files, 15837 lines. They are fixtures, not
  product code.

## 2. Dead code

`go vet ./...` is clean. No `staticcheck`/`deadcode` offline, so the grep method
above was used. Result: every unexported func, type, const and var has at least
one production reference (build-tagged files included), and every test helper is
referenced. Four exported candidates came out:

| symbol | location | production callers | verdict |
|---|---|---|---|
| `netproxy.Allow.Allows` | `internal/netproxy/allow.go:90` | 0; `Dialer` calls `matches` at `dial.go:113` | really unused in production, tests only |
| `session.Messages` | `internal/session/session.go:273` | 0; `cmd/torno/session.go:204` resumes with `MessagesWithIDs` | really unused in production, tests only |
| `session.Writer.AppendCompaction` | `internal/session/session.go:207` | 0; the agent writes compaction with `Recorder.Append(RecordCompaction, …)` | really unused in production, tests only |
| `llm.StreamError.Unwrap` | `internal/llm/llm.go:63` | 0 direct | not dead: it satisfies the `errors.Unwrap` interface |

`WriteCompare`, `WriteCompareJSON`, `backoff.Delay` and `netproxy.Server.Serve`
look uncalled to a `Name(` grep but are live via method values
(`cmd/torno-eval/main.go:137-139`, `agent.go:293`, `bwrap_linux.go:234`).

## 3. Duplication

| cluster | locations | duplicated | removable |
|---|---|---:|---:|
| `parseError` + `flagToken` | `torno/main.go:338-375`, `watch/main.go:207-245`, `eval/main.go:810-848` | 113 | 76 |
| `versionLine` (+`buildVersion`) | `torno/main.go:298-336`, `watch/main.go:266-296`, `eval/main.go:778-809` | 102 | 63 |
| `isTTY`/`useColor` | `torno/main.go:385-390` + `models.go:526-538`, `watch/main.go:247-264`, `eval/main.go:652-670` | 56 | 37 |
| usage error text (`badUsage`/`usageError`) | `torno/main.go:377-383`, `watch/main.go:199-205`, `eval/main.go:948-953` | 20 | 13 |
| XDG state dir resolution | `cmd/torno/session.go:20-31`, `watch/watch.go:92-106`, `eval/main.go:1012-1033` | 49 | 34 |
| `firstLine` | `internal/eval/eval.go:384-389`, `cmd/torno-eval/main.go:622-627` | 14 | 8 |
| `plural` | `internal/eval/report.go:263-269`, `cmd/torno-eval/main.go:552-558` | 14 | 7 |
| truncation/ellipsis (`cut`, `shorten`, `clip`, `cutDoc`, `tool.Truncate`) | `watch/render.go:58-63`, `eval/main.go:505-510`, `headless/verbose.go:235-241`, `builtin/outline.go:182-187`, `tool/truncate.go:18` | 40 | 20 |
| atomic write | `builtin/filestate.go:90-105`, `catalog/catalog.go:156-173` | 34 | 15 |
| ANSI palettes | `eval/main.go:74-77`, `eval/report.go:19-20`, `headless/verbose.go:23-29`, `watch/render.go:15-22`, `torno/models.go:50-54` | 26 | 15 |
| session record schema (`agent` mirrors `session`) | `agent/agent.go:154-210` vs `session/session.go:32-90` | 40 | 0 (documented contract, keep) |
| test fixtures (`requireTools`, `readLines`, `writeFile`, `writeScenario`) | `internal/eval/eval_test.go:744-850`, `cmd/torno-eval/main_test.go:1771-1986` | ~100 | 45 (test) |

The four duplicated lines of `parseError`/`flagToken`/`versionLine`/`isTTY` are
the largest real win: the three binaries are one family and must print the same
text, but each carries its own copy with the program name pasted in.

## 4. Packages with more than one job, and single-caller API

| package | jobs |
|---|---|
| `internal/eval` | scenario loading + runner (`eval.go` 801), JSONL/report (`report.go` 268), comparison + paired bootstrap + its two renderers (`compare.go` 897), green measurement (`green.go` 140) |
| `internal/permission` | policy engine (`permission.go` 929), bash AST inspection (`bash.go` 919), read-only command tables (`readonly.go` 441), `--add-dir` path resolution (`adddir.go` 269) |
| `internal/tool/builtin` | ten tools + Go AST outline (517) + closest-match `similar.go` (425) |
| `cmd/torno` | flags and wiring, but `main.go` 771 also holds `build`, `pickShell`, `wireSandbox`, `setupLogging`; `models.go` 634 is a whole subcommand (catalog fetch, tables, JSON, config view), against the AGENTS.md "no logic" rule |
| `internal/shell`, `internal/netproxy`, `internal/watch` | one job each (run commands behind an OS sandbox; allowlist + CONNECT proxy; read-only viewer of two formats) |

Exported API with exactly one production call site is the norm for a binary:
`agent.SystemPrompt`, `agent.ResolveModels`, `session.Repair`, `session.TotalUsage`,
`shell.GoDirs`, `netproxy.NewServer`, `permission.SetScratch`, `scratch.Wrap`,
`config.Chain`, `compact.Observe`, `catalog.Refresh`, `watch.FindSession` and the
`builtin.New*` constructors are each wired once by `cmd/torno`. That is normal and
needs no action; the only API with zero production callers is the table in §2.

## 5. Recommendations (ranked by lines saved and risk)

| # | change | lines saved | risk |
|---|---|---:|---|
| 1 | one `internal/cli` with `parseError`, `flagToken`, `isTTY`/`useColor`, `versionLine` and the usage-error template, parameterised by program name | ~190 (291 copies → ~102 shared) | low: pure functions, table tests already exist per binary |
| 2 | delete the three test-only exports (`Allows`, `Messages`, `AppendCompaction`) or route tests through the generic `Append` | ~15 | low |
| 3 | one XDG state-dir resolver shared by `cmd/torno`, `internal/watch` and `cmd/torno-eval` | ~20 | low-medium: it is a path contract |
| 4 | one truncation/ellipsis helper for `cut`, `shorten`, `clip`, `cutDoc` | ~20 | low |
| 5 | dedupe `firstLine` and `plural` between `internal/eval` and `cmd/torno-eval` | ~15 | low |
| 6 | one ANSI palette instead of five | ~15 | low |
| 7 | share `writeAtomic` between `builtin` and `catalog` | ~15 | low |
| 8 | move `build`/`pickShell`/`wireSandbox`/`setupLogging` out of `cmd/torno/main.go` | 0 (moves ~300) | medium: touches startup wiring |
| 9 | split `internal/eval/compare.go` (comparison + bootstrap + two renderers) into its own package | 0 | medium: mostly moves |
| 10 | dedupe the Go test fixtures (`requireTools`, `readLines`, `writeFile`, `writeScenario`) across `internal/eval` and `cmd/torno-eval` | ~45 (test) | low |
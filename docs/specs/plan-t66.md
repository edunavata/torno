paths: docs/specs/t66a.md docs/specs/t66b.md

# Plan T66a and T66b specs

Design the first phase (low-complexity pieces) of milestone H6 (T66) in `torno` and write two atomic, ready-to-run specs for `coder`:

1. `docs/specs/t66a.md` — `outline <file>` tool:
   - Read-only tool in `internal/tool/builtin` returning functions, methods (with receiver), types/structs/interfaces, first docstring line, and `Lstart-Lend` line ranges.
   - For `.go` files: use stdlib `go/parser` + `go/ast` + `token.FileSet` (zero cgo, zero external deps).
   - For other languages (Python, TS/JS, Rust, Shell): compact regex heuristic.
   - Must respect `Read(...)` permissions, protected paths, outside-cwd rules, and work in `plan` mode.

2. `docs/specs/t66b.md` — Read by symbol:
   - Allow reading the exact source of a symbol by name (either optional `symbol` parameter on `read` or a mode on `outline`, integrating cleanly with `FileState` so `coder` can jump straight from `outline` to reading a symbol and editing it).

Before writing the files, read:
- `docs/design.md` (H6 section)
- `docs/specs/t114.md` (exact `paths:` and `tests:` header format and atomic style for `coder`)
- `internal/tool/builtin/read.go` and `internal/tool/builtin/filestate.go`
- `internal/tool/builtin/` (tool registration)
- `internal/permission/permission.go` (how read-only tools and `Read(...)` rules work)
- `internal/agent/` (system prompt / builtin tool guidance)

Write `docs/specs/t66a.md` and `docs/specs/t66b.md`. Each spec MUST start on line 1 with `paths:` and `tests:` headers (no preamble or outer markdown code fences), name exact files and black-box tests, and stay small enough for a single `coder` session.

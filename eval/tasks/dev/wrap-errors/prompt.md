# Wrap the errors of package store

`store.go` has an in-memory store whose error paths return the sentinel errors
`ErrNotFound` and `ErrClosed` directly, so a caller that gets an error back
does not know which key or which operation failed. The package comment in
`doc.go` describes the convention the rest of the codebase follows.

Rewrite the error paths so that:

- A sentinel is never returned bare. Wrap it with the operation and the subject
  it failed on, `fmt.Errorf("<operation> <subject>: %w", err)`, so that
  `errors.Is` keeps working:
  - `Get` on an unknown key must return an error that wraps `ErrNotFound` and
    names the key, for example `get "a.txt": not found`.
  - `Get` or `Put` on a closed store must return an error that wraps
    `ErrClosed` and names the operation, for example `put "a.txt": closed`.
- `Open("")` must return a plain error that is neither `ErrNotFound` nor
  `ErrClosed`, and whose message names the empty directory, for example
  `open store: dir is empty`.
- Everything else stays as it is: the stored data, the exported sentinels and
  their text, `Close` being idempotent and always returning nil, and the happy
  paths of `Open`, `Put` and `Get`.

Keep the module building with `go build ./...` and add no dependencies.

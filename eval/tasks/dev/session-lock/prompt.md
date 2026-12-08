# Two processes must not write the same session file

`session.go` stores a conversation in a file of lines. `Create` makes a new
file and `Open` reopens an existing one to append, returning the lines already
there (and cutting off a last line that was left without its newline by a
crash).

Nothing stops two processes from opening the same session at once. If a user
starts a second copy of the program on a session that is already running, both
append to the file and both may truncate it, and the history is corrupted.

Make a second writer fail instead:

- While a `Writer` for a file is open (from `Create` or from `Open`), calling
  `Open` on that file must fail with an error for which
  `errors.Is(err, ErrInUse)` is true (`ErrInUse` is already declared).
- After `Close`, the file can be opened again.
- The failed `Open` must not touch the file. In particular, it must not
  truncate the partial last line that the running writer may still be in the
  middle of writing.
- It has to work on Linux and macOS, and the package must still build for
  Windows, where there is no locking and opening always succeeds.

Keep the exported API as it is, use only the standard library, and keep
`go build ./...` working (also with `GOOS=windows`).

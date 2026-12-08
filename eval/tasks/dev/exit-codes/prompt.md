# Split the exit code of usage errors from the runtime limit

`cli.go` is the `lines` command: it counts the lines of a file and can refuse a
file with more lines than `--limit`. Its exit codes are wrong.

Today the command uses exit code `2` for two unrelated things: a usage error
(an unknown flag, a bad `--limit`, the wrong number of arguments) and the
runtime limit it enforces when the file is too long. A caller cannot tell a
mistake in the command line from a normal, expected outcome.

Fix the exit-code contract so that:

- Success is `0`.
- A usage error is `64` (`EX_USAGE`): an unknown flag, a `--limit` value that
  is not an integer, a `--limit` below zero, or a number of file arguments
  other than one.
- The runtime limit stays `2`: the file has more lines than `--limit`
  (`--limit` `0` means no limit).
- A file that cannot be opened or read is `66` (`EX_NOINPUT`).
- `-h` and `--help` print the usage text and exit `0`. They are not usage
  errors.

Everything else stays as it is: the printed messages, `--limit 0` meaning no
limit, and the exported `Run` signature. Keep the module building with
`go build ./...` and add no dependencies.

# Complete the command-line parser

`cli.go` holds `Parse`, the argument parser of a small command:

```go
func Parse(args []string) (Options, error)
```

`args` is the command line without the program name. `Options` has four
fields, with these defaults: `Count` 1, `Name` "", `Verbose` false and `Args`
nil (the positional arguments, in order).

The current implementation only understands a few long flags, ignores `=`
values, short flags and the `--` terminator, and treats every unknown flag as a
positional argument. Complete it so that it accepts:

- `--name <value>`, `--name=<value>`, `-n <value>`, `-n=<value>` set `Name`.
  When the value is a separate argument it is taken verbatim, even when it
  starts with `-`; only a missing argument is an error.
- `--count <value>`, `--count=<value>`, `-c <value>`, `-c=<value>` set `Count`
  to the value parsed as a base-10 integer. The count is zero or greater.
- `--verbose` and `-v` set `Verbose` to true and take no value.
- `--` ends the flags: every remaining argument is positional, even when it
  starts with `-`.
- Every other argument is positional. `-` alone is positional. Flags and
  positional arguments may be mixed in any order, and a positional argument
  does not stop flag parsing.

`Parse` returns a non-nil error when an argument is unknown, when a flag that
needs a value is the last argument, when a flag that takes no value is written
as `flag=value`, and when the value of `--count` is not a non-negative integer.
The message names the offending argument exactly as it was written, for
example `unknown flag "-x"` or `invalid value "abc" for --count`. On error the
returned `Options` keeps the default values.

Combined short flags are not supported (`-vn` is an unknown flag), long flags
are not abbreviated (`--verb` is unknown) and the only short names are `-n`,
`-c` and `-v`.

Keep the module building with `go build ./...` and add no dependencies.

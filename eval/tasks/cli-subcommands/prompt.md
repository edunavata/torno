# Split the flat flags of the todo command into subcommands

`run` in `run.go` is the whole `todo` command:

```go
func run(args []string, stdout, stderr io.Writer) int
```

`args` is the command line without the program name and the returned int is the
process exit code. `main.go` only calls
`os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))`. The tests of the module call
`run` directly, so keep it in the root package with exactly this signature.

Today a single flat flag set does everything. Replace it with three
subcommands, each with its own flag set:

```
todo add --file FILE --title TITLE
todo list [--file FILE]
todo done [--file FILE] ID
```

`--file` names the todo file, is accepted by all three subcommands and defaults
to `todo.txt`, as today. A file that does not exist yet is an empty list.

`add` keeps the behaviour of the old flat `--title`: it appends one task and
prints `added <id>: <title>` on stdout. The id is one greater than the highest
id of the file, so a new task gets the next id even after tasks were marked
done. A missing or empty `--title` is a usage error, and `add` takes no
positional arguments.

`list` prints one line per task, in id order: `<id> [ ] <title>` when the task
is not done and `<id> [x] <title>` when it is. An empty list prints nothing, and
`list` takes no positional arguments.

`done` marks the task with the given id done and prints `done <id>: <title>`.
Marking a task that is already done succeeds again. The id is the only
positional argument and follows the flags. When no task has that id, `done`
writes `todo: no task <id>` on stderr, returns 1 and leaves the file unchanged.

Exit codes:

- 0 on success, including `list` of an empty file.
- 1 when `done` names a task that is not in the file.
- 2 for every usage error, with nothing on stdout and an explanation on stderr:
  no subcommand at all, an unknown subcommand, `add` without `--title` or with
  an empty one, an unknown flag or a flag without its value, a positional
  argument where the subcommand takes none, and a missing, extra or
  non-positive id for `done`. A usage error never writes the file.

The top-level flat flags are gone: `todo --title x` is an unknown subcommand.

With no arguments at all, and with an unknown subcommand, the usage message is
written to stderr before returning 2. It starts with the line

```
usage: todo <command> [flags]
```

and names `add`, `list` and `done`; an unknown subcommand is also named in the
message (for example `todo: unknown subcommand "nope"`). `-h` and `--help`
print that same usage message on stdout and return 0.

Keep the module building with `go build ./...` and add no dependencies.

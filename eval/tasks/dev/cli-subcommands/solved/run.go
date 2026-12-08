package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"example.com/todo/internal/store"
)

// Exit codes of the todo command.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

const usageText = `usage: todo <command> [flags]

Commands:
  add   add a task (--title TITLE)
  list  list the tasks (--json)
  done  mark a task done (ID)

`

// run dispatches the todo command on its first argument and returns the
// process exit code.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return exitUsage
	}

	switch args[0] {
	case "add":
		return runAdd(args[1:], stdout, stderr)
	case "list":
		return runList(args[1:], stdout, stderr)
	case "done":
		return runDone(args[1:], stdout, stderr)
	case "-h", "--help":
		fmt.Fprint(stdout, usageText)
		return exitOK
	default:
		fmt.Fprintf(stderr, "todo: unknown subcommand %q\n", args[0])
		fmt.Fprint(stderr, usageText)
		return exitUsage
	}
}

// newFlagSet returns the flag set of a subcommand. It writes the flag errors
// and the usage message to stderr.
func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usageText) }
	return fs
}

// parseArgs parses the flags of fs wherever they appear in args and returns the
// positional arguments. A "--" ends the flags: the arguments after it are
// positional even when they start with "-".
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var flagArgs, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			positional = append(positional, args[i+1:]...)
			return positional, fs.Parse(flagArgs)
		case len(arg) < 2 || arg[0] != '-':
			positional = append(positional, arg)
		default:
			name, _, hasValue := strings.Cut(arg, "=")
			f := fs.Lookup(strings.TrimLeft(name, "-"))
			if f == nil {
				return nil, fmt.Errorf("flag provided but not defined: %s", name)
			}
			flagArgs = append(flagArgs, arg)
			if hasValue || isBoolFlag(f) {
				continue
			}
			if i+1 >= len(args) {
				return nil, fmt.Errorf("flag needs an argument: %s", name)
			}
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}
	return positional, fs.Parse(flagArgs)
}

// isBoolFlag reports whether the flag f takes no value.
func isBoolFlag(f *flag.Flag) bool {
	type boolFlag interface{ IsBoolFlag() bool }
	b, ok := f.Value.(boolFlag)
	return ok && b.IsBoolFlag()
}

// usageError writes err and the usage message to stderr and returns the usage
// exit code.
func usageError(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "todo: %v\n", err)
	fmt.Fprint(stderr, usageText)
	return exitUsage
}

// runAdd runs the add subcommand: it appends a task with the given title.
func runAdd(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("todo add", stderr)
	file := fs.String("file", "todo.txt", "path of the todo file")
	title := fs.String("title", "", "title of the task to add")

	positional, err := parseArgs(fs, args)
	if err != nil {
		return usageError(stderr, err)
	}
	if len(positional) > 0 {
		return usageError(stderr, errors.New("add takes no arguments"))
	}
	return addTask(store.Open(*file), *title, stdout, stderr)
}

// runList runs the list subcommand: it prints the tasks of the file.
func runList(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("todo list", stderr)
	file := fs.String("file", "todo.txt", "path of the todo file")
	asJSON := fs.Bool("json", false, "print the tasks as JSON")

	positional, err := parseArgs(fs, args)
	if err != nil {
		return usageError(stderr, err)
	}
	if len(positional) > 0 {
		return usageError(stderr, errors.New("list takes no arguments"))
	}
	return listTasks(store.Open(*file), *asJSON, stdout, stderr)
}

// runDone runs the done subcommand: it marks the task with the given id done.
func runDone(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("todo done", stderr)
	file := fs.String("file", "todo.txt", "path of the todo file")

	positional, err := parseArgs(fs, args)
	if err != nil {
		return usageError(stderr, err)
	}
	if len(positional) != 1 {
		return usageError(stderr, errors.New("done takes one task id"))
	}
	id, err := strconv.Atoi(positional[0])
	if err != nil || id < 1 {
		return usageError(stderr, fmt.Errorf("invalid task id %q", positional[0]))
	}
	return markDone(store.Open(*file), id, stdout, stderr)
}

// addTask appends a task with title to the file and prints the new task.
func addTask(s *store.Store, title string, stdout, stderr io.Writer) int {
	if title == "" {
		fmt.Fprintln(stderr, "todo: the title must not be empty")
		return exitUsage
	}
	task, err := s.Add(title)
	if err != nil {
		fmt.Fprintf(stderr, "todo: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "added %d: %s\n", task.ID, task.Title)
	return exitOK
}

// listTasks prints the tasks of the file, one line each, oldest first, or as
// JSON when asJSON is set.
func listTasks(s *store.Store, asJSON bool, stdout, stderr io.Writer) int {
	tasks, err := s.Tasks()
	if err != nil {
		fmt.Fprintf(stderr, "todo: %v\n", err)
		return exitError
	}
	if asJSON {
		return writeJSON(tasks, stdout, stderr)
	}
	for _, task := range tasks {
		fmt.Fprintln(stdout, formatTask(task))
	}
	return exitOK
}

// taskJSON is one task as list --json writes it.
type taskJSON struct {
	ID    int    `json:"id"`
	Done  bool   `json:"done"`
	Title string `json:"title"`
}

// writeJSON writes the tasks as one line of JSON, an empty array when there is
// none.
func writeJSON(tasks []store.Task, stdout, stderr io.Writer) int {
	out := make([]taskJSON, 0, len(tasks))
	for _, task := range tasks {
		out = append(out, taskJSON{ID: task.ID, Done: task.Done, Title: task.Title})
	}
	data, err := json.Marshal(out)
	if err != nil {
		fmt.Fprintf(stderr, "todo: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "%s\n", data)
	return exitOK
}

// markDone marks the task with id done and prints it.
func markDone(s *store.Store, id int, stdout, stderr io.Writer) int {
	task, err := s.Done(id)
	if errors.Is(err, store.ErrNoTask) {
		fmt.Fprintf(stderr, "todo: no task %d\n", id)
		return exitError
	}
	if err != nil {
		fmt.Fprintf(stderr, "todo: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "done %d: %s\n", task.ID, task.Title)
	return exitOK
}

// formatTask formats one task as it is printed by the list command.
func formatTask(task store.Task) string {
	mark := " "
	if task.Done {
		mark = "x"
	}
	return fmt.Sprintf("%d [%s] %s", task.ID, mark, task.Title)
}

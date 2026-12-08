package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"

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
  list  list the tasks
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

// runAdd runs the add subcommand: it appends a task with the given title.
func runAdd(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("todo add", stderr)
	file := fs.String("file", "todo.txt", "path of the todo file")
	title := fs.String("title", "", "title of the task to add")

	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return exitUsage
	}
	return addTask(store.Open(*file), *title, stdout, stderr)
}

// runList runs the list subcommand: it prints the tasks of the file.
func runList(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("todo list", stderr)
	file := fs.String("file", "todo.txt", "path of the todo file")

	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return exitUsage
	}
	return listTasks(store.Open(*file), stdout, stderr)
}

// runDone runs the done subcommand: it marks the task with the given id done.
func runDone(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("todo done", stderr)
	file := fs.String("file", "todo.txt", "path of the todo file")

	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return exitUsage
	}
	id, err := strconv.Atoi(fs.Arg(0))
	if err != nil || id < 1 {
		fmt.Fprintf(stderr, "todo: invalid task id %q\n", fs.Arg(0))
		fs.Usage()
		return exitUsage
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

// listTasks prints the tasks of the file, one line each, oldest first.
func listTasks(s *store.Store, stdout, stderr io.Writer) int {
	tasks, err := s.Tasks()
	if err != nil {
		fmt.Fprintf(stderr, "todo: %v\n", err)
		return exitError
	}
	for _, task := range tasks {
		fmt.Fprintln(stdout, formatTask(task))
	}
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

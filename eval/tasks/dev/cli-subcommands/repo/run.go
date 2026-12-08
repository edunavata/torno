package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"example.com/todo/internal/store"
)

// Exit codes of the todo command.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

const usageText = `usage: todo [--file FILE] (--title TITLE | --list | --done ID)

Adds a task, lists the tasks or marks a task done.
`

// run runs the todo command with args, the command line without the program
// name, and returns the process exit code.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("todo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usageText) }

	file := fs.String("file", "todo.txt", "path of the todo file")
	title := fs.String("title", "", "title of the task to add")
	list := fs.Bool("list", false, "list the tasks")
	done := fs.Int("done", 0, "id of the task to mark done")

	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return exitUsage
	}

	set := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	switch {
	case *list:
		return listTasks(store.Open(*file), stdout, stderr)
	case *done > 0:
		return markDone(store.Open(*file), *done, stdout, stderr)
	case set["title"]:
		return addTask(store.Open(*file), *title, stdout, stderr)
	default:
		fmt.Fprintln(stderr, "todo: nothing to do")
		fs.Usage()
		return exitUsage
	}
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

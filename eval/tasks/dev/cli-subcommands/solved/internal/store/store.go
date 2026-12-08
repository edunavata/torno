// Package store keeps the tasks of the todo command in a text file, one task
// per line.
package store

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// ErrNoTask is returned when the file has no task with the requested id.
var ErrNoTask = errors.New("no such task")

// Task is one entry of the todo list.
type Task struct {
	// ID is the task number, starting at 1.
	ID int
	// Title is the text of the task.
	Title string
	// Done reports whether the task was marked done.
	Done bool
}

// Store is the todo file at Path. A store whose file does not exist yet is an
// empty list.
type Store struct {
	// Path is the path of the file that holds the tasks.
	Path string
}

// Open returns the store backed by the file at path, which does not have to
// exist yet.
func Open(path string) *Store {
	return &Store{Path: path}
}

// Tasks returns the tasks of the file, oldest first. A file that does not
// exist is an empty list.
func (s *Store) Tasks() ([]Task, error) {
	f, err := os.Open(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", s.Path, err)
	}
	defer f.Close()

	var tasks []Task
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}
		task, err := parseLine(line)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.Path, err)
		}
		tasks = append(tasks, task)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", s.Path, err)
	}
	return tasks, nil
}

// Add appends a task with the given title to the file, gives it the next id
// and returns it.
func (s *Store) Add(title string) (Task, error) {
	tasks, err := s.Tasks()
	if err != nil {
		return Task{}, err
	}

	next := 1
	for _, task := range tasks {
		if task.ID >= next {
			next = task.ID + 1
		}
	}
	task := Task{ID: next, Title: title}
	tasks = append(tasks, task)
	if err := s.write(tasks); err != nil {
		return Task{}, err
	}
	return task, nil
}

// Done marks the task with the given id done and returns it. It returns
// ErrNoTask when the file has no task with that id.
func (s *Store) Done(id int) (Task, error) {
	tasks, err := s.Tasks()
	if err != nil {
		return Task{}, err
	}
	for i, task := range tasks {
		if task.ID == id {
			tasks[i].Done = true
			if err := s.write(tasks); err != nil {
				return Task{}, err
			}
			return tasks[i], nil
		}
	}
	return Task{}, ErrNoTask
}

// write rewrites the file with tasks, one per line.
func (s *Store) write(tasks []Task) error {
	var b strings.Builder
	for _, task := range tasks {
		fmt.Fprintf(&b, "%d\t%d\t%s\n", task.ID, boolToInt(task.Done), task.Title)
	}
	if err := os.WriteFile(s.Path, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", s.Path, err)
	}
	return nil
}

// parseLine parses one line of the file: the id, the done flag and the title,
// separated by tabs.
func parseLine(line string) (Task, error) {
	parts := strings.SplitN(line, "\t", 3)
	if len(parts) != 3 {
		return Task{}, fmt.Errorf("bad line %q", line)
	}
	id, err := strconv.Atoi(parts[0])
	if err != nil {
		return Task{}, fmt.Errorf("bad id in %q: %w", line, err)
	}
	return Task{ID: id, Title: parts[2], Done: parts[1] == "1"}, nil
}

// boolToInt returns 1 for true and 0 for false.
func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Package session stores a conversation as a file of lines, one per entry.
package session

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// ErrInUse means another writer holds the session file.
var ErrInUse = errors.New("session in use")

// Writer appends lines to one session file.
type Writer struct {
	f *os.File
}

// Create makes a new session file dir/id.jsonl holding the header line. It
// fails if the file already exists.
func Create(dir, id, header string) (*Writer, error) {
	f, err := os.OpenFile(filepath.Join(dir, id+".jsonl"), os.O_RDWR|os.O_CREATE|os.O_EXCL|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create session file: %w", err)
	}
	if err := lock(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("lock session file: %w", err)
	}
	w := &Writer{f: f}
	if err := w.Append(header); err != nil {
		f.Close()
		return nil, err
	}
	return w, nil
}

// Open reopens an existing session file for appending and returns the lines
// already in it. A last line without its newline is a write cut short by a
// crash: it is dropped from the result and truncated off the file.
func Open(path string) (*Writer, []string, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open session: %w", err)
	}
	if err := lock(f); err != nil { // before read/truncate: the other writer may be mid-line
		f.Close()
		return nil, nil, fmt.Errorf("lock session %s: %w", path, err)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		f.Close()
		return nil, nil, fmt.Errorf("read session %s: %w", path, err)
	}
	good := int64(bytes.LastIndexByte(data, '\n') + 1)
	if err := f.Truncate(good); err != nil {
		f.Close()
		return nil, nil, fmt.Errorf("truncate session %s: %w", path, err)
	}
	var lines []string
	for _, l := range bytes.Split(data[:good], []byte{'\n'}) {
		if len(l) > 0 {
			lines = append(lines, string(l))
		}
	}
	return &Writer{f: f}, lines, nil
}

// Append writes one line.
func (w *Writer) Append(line string) error {
	if _, err := w.f.WriteString(line + "\n"); err != nil {
		return fmt.Errorf("append to session: %w", err)
	}
	return nil
}

// Close closes the file and releases the lock.
func (w *Writer) Close() error { return w.f.Close() }

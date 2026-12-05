// Package session stores a conversation as an append-only, versioned JSONL file.
package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/edunavata/torno/internal/id"
)

// Version is the line format version written by this package.
const Version = 1

// Line types.
const (
	TypeMeta    = "meta"
	TypeMessage = "message" // Data is an llm.Message
)

// Line is one JSONL record. ParentID links it to the line it follows.
type Line struct {
	V        int             `json:"v"`
	Type     string          `json:"type"`
	ID       string          `json:"id"`
	ParentID string          `json:"parent_id,omitempty"`
	Time     time.Time       `json:"time"`
	Data     json.RawMessage `json:"data,omitempty"`
}

// Meta is the data of the first line of a session.
type Meta struct {
	Torno  string `json:"torno"`
	Model  string `json:"model"`
	CWD    string `json:"cwd"`
	Branch string `json:"branch,omitempty"`
}

// Dir returns the per-project session directory under root for cwd.
func Dir(root, cwd string) string {
	return filepath.Join(root, strings.NewReplacer("/", "-", `\`, "-", ":", "-").Replace(cwd))
}

// Writer appends lines to a session file. It is safe for concurrent use.
type Writer struct {
	mu   sync.Mutex
	f    *os.File
	last string
}

// Create starts a new session file <dir>/<id>.jsonl with a meta line.
func Create(dir, id string, m Meta) (*Writer, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create session dir: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, id+".jsonl"), os.O_WRONLY|os.O_CREATE|os.O_EXCL|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create session file: %w", err)
	}
	w := &Writer{f: f}
	if _, err := w.Append(TypeMeta, m); err != nil {
		f.Close()
		return nil, err
	}
	return w, nil
}

// Open reopens an existing session for appending and returns its lines.
// A partial last line left by a crash is cut off.
func Open(path string) (*Writer, []Line, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open session: %w", err)
	}
	lines, good, err := read(f)
	if err == nil {
		err = f.Truncate(good)
	}
	if err != nil {
		f.Close()
		return nil, nil, fmt.Errorf("open session %s: %w", path, err)
	}
	w := &Writer{f: f}
	if n := len(lines); n > 0 {
		w.last = lines[n-1].ID
	}
	return w, lines, nil
}

// Append writes one line of the given type, chained to the previous line, and syncs it.
func (w *Writer) Append(typ string, v any) (Line, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return Line{}, fmt.Errorf("marshal %s: %w", typ, err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	l := Line{V: Version, Type: typ, ID: id.New(), ParentID: w.last, Time: time.Now().UTC(), Data: data}
	b, err := json.Marshal(l)
	if err != nil {
		return Line{}, fmt.Errorf("marshal line: %w", err)
	}
	if _, err := w.f.Write(append(b, '\n')); err != nil {
		return Line{}, fmt.Errorf("write session: %w", err)
	}
	if err := w.f.Sync(); err != nil {
		return Line{}, fmt.Errorf("sync session: %w", err)
	}
	w.last = l.ID
	return l, nil
}

// Close closes the file.
func (w *Writer) Close() error { return w.f.Close() }

// Read returns the lines of a session file. Lines from a newer format version
// are skipped, a partial last line is ignored, and a corrupt line elsewhere is an error.
func Read(path string) ([]Line, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read session: %w", err)
	}
	defer f.Close()
	lines, _, err := read(f)
	if err != nil {
		return nil, fmt.Errorf("read session %s: %w", path, err)
	}
	return lines, nil
}

// read parses r and returns the lines plus the byte length of the valid prefix.
func read(r io.Reader) ([]Line, int64, error) {
	br := bufio.NewReader(r)
	var lines []Line
	var good int64
	for n := 1; ; n++ {
		b, err := br.ReadBytes('\n')
		if err != nil {
			if errors.Is(err, io.EOF) { // no trailing newline: partial write
				return lines, good, nil
			}
			return nil, 0, err
		}
		good += int64(len(b))
		if len(bytes.TrimSpace(b)) == 0 {
			continue
		}
		var l Line
		if err := json.Unmarshal(b, &l); err != nil {
			return nil, 0, fmt.Errorf("line %d: %w", n, err)
		}
		if l.V > Version {
			slog.Warn("skipping session line from newer version", "line", n, "v", l.V)
			continue
		}
		lines = append(lines, l)
	}
}

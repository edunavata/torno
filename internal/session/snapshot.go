package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/edunavata/torno/internal/checkpoint"
)

// ErrNoCheckpoint is returned by RestoreTo for a checkpoint with no snapshots.
// Checkpoints are known once Begin or Snapshot has seen them.
var ErrNoCheckpoint = errors.New("no snapshots for checkpoint")

// entry is one line of index.jsonl. Absent means the file did not exist yet.
// An entry with an empty Path is a Begin marker: it only fixes checkpoint order.
type entry struct {
	Checkpoint string      `json:"cp"`
	Path       string      `json:"path,omitempty"`
	N          int         `json:"n,omitempty"`
	Absent     bool        `json:"absent,omitempty"`
	Mode       os.FileMode `json:"mode,omitempty"`
}

// Snapshots keeps file backups for one session in a directory, grouped by
// checkpoint (the ID of a user message line). It is safe for concurrent use.
type Snapshots struct {
	mu      sync.Mutex
	dir     string
	entries []entry
}

// NewSnapshots opens (or starts) the backup directory dir, loading its index.
func NewSnapshots(dir string) (*Snapshots, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create backup dir: %w", err)
	}
	s := &Snapshots{dir: dir}
	f, err := os.Open(filepath.Join(dir, "index.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open backup index: %w", err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("read backup index: %w", err)
	}
	var good int
	for off := 0; off < len(b); {
		rel := bytes.IndexByte(b[off:], '\n')
		if rel < 0 {
			break // partial final line
		}
		end := off + rel + 1
		var e entry
		if err := json.Unmarshal(b[off:end], &e); err != nil {
			if end == len(b) {
				break // corrupt final line may have been interrupted during write
			}
			return nil, fmt.Errorf("read backup index line %d: %w", len(s.entries)+1, err)
		}
		s.entries = append(s.entries, e)
		good, off = end, end
	}
	if good != len(b) {
		if err := os.Truncate(filepath.Join(dir, "index.jsonl"), int64(good)); err != nil {
			return nil, fmt.Errorf("truncate backup index: %w", err)
		}
	}
	return s, nil
}

// Begin marks the start of checkpoint's turn, fixing its place in the order
// even if the turn touches no file. It is idempotent.
func (s *Snapshots) Begin(checkpoint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.begin(checkpoint)
}

func (s *Snapshots) begin(checkpoint string) error {
	if s.first(checkpoint) >= 0 {
		return nil
	}
	return s.append(entry{Checkpoint: checkpoint})
}

func (s *Snapshots) first(checkpoint string) int {
	for i, e := range s.entries {
		if e.Checkpoint == checkpoint {
			return i
		}
	}
	return -1
}

// Snapshot records the state of path before checkpoint's turn changes it. Only
// the first snapshot of a path per checkpoint is kept. A missing file is
// recorded as absent so RestoreTo deletes it again.
func (s *Snapshots) Snapshot(path, checkpoint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.begin(checkpoint); err != nil {
		return err
	}
	for i := len(s.entries) - 1; i >= 0 && s.entries[i].Checkpoint == checkpoint; i-- {
		if s.entries[i].Path == path {
			return nil
		}
	}
	e := entry{Checkpoint: checkpoint, Path: path}
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		e.Absent = true
	case err != nil:
		return fmt.Errorf("stat %s: %w", path, err)
	default:
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		e.N, e.Mode = len(s.entries)+1, info.Mode().Perm()
		if err := writeFileSync(filepath.Join(s.dir, strconv.Itoa(e.N)), data, 0o600); err != nil {
			return fmt.Errorf("write backup of %s: %w", path, err)
		}
	}
	return s.append(e)
}

func (s *Snapshots) append(e entry) error {
	line, _ := json.Marshal(e)
	f, err := os.OpenFile(filepath.Join(s.dir, "index.jsonl"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open backup index: %w", err)
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return fmt.Errorf("append backup index: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("sync backup index: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close backup index: %w", err)
	}
	s.entries = append(s.entries, e)
	return nil
}

// Tool returns a builtin.Snapshotter that reads the checkpoint from the context
// (see package checkpoint), so no mutable state is shared between turns.
func (s *Snapshots) Tool() ToolSnapshotter { return ToolSnapshotter{s} }

// ToolSnapshotter adapts Snapshots to the tools' Snapshotter interface.
type ToolSnapshotter struct{ s *Snapshots }

// Snapshot saves path under the checkpoint carried by ctx. Without one it fails,
// so a change that could not be undone is never made.
func (t ToolSnapshotter) Snapshot(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	id := checkpoint.ID(ctx)
	if id == "" {
		return errors.New("no checkpoint in context")
	}
	return t.s.Snapshot(path, id)
}

// RestoreTo puts every file touched since checkpoint (inclusive) back as it was
// before checkpoint's turn: restored, or deleted if it did not exist. Each file
// is replaced atomically. Directories created along the way are not removed. It keeps going after a failure and returns all errors.
func (s *Snapshots) RestoreTo(checkpoint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	start := s.first(checkpoint)
	if start < 0 {
		return fmt.Errorf("%w %q", ErrNoCheckpoint, checkpoint)
	}
	var errs []error
	done := map[string]bool{}
	for _, e := range s.entries[start:] {
		if e.Path == "" || done[e.Path] {
			continue // the earliest snapshot holds the state before the rewind point
		}
		done[e.Path] = true
		if err := s.restore(e); err != nil {
			errs = append(errs, fmt.Errorf("restore %s: %w", e.Path, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Snapshots) restore(e entry) error {
	if e.Absent {
		if err := os.Remove(e.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := os.ReadFile(filepath.Join(s.dir, strconv.Itoa(e.N)))
	if err != nil {
		return err
	}
	tmp := e.Path + ".torno-restore"
	if err := writeFileSync(tmp, data, e.Mode); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, e.Path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func writeFileSync(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

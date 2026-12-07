package builtin

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// FileState remembers the content hash of every file the session has read, so
// edit and write refuse to overwrite a file that was never read or that changed
// on disk since. Keep one per agent; it is safe for concurrent use.
type FileState struct {
	mu   sync.Mutex
	seen map[string][sha256.Size]byte
}

// NewFileState returns an empty FileState.
func NewFileState() *FileState { return &FileState{seen: map[string][sha256.Size]byte{}} }

// record notes the hash of what was read or written at path. A nil state ignores it.
func (s *FileState) record(path string, hash []byte) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen[path] = [sha256.Size]byte(hash)
}

func (s *FileState) recordData(path string, data []byte) {
	sum := sha256.Sum256(data)
	s.record(path, sum[:])
}

// verify checks that data, the current content of path, is what the session last
// saw. On failure the error names the reason and then ends with data under a
// header saying the file is now marked as read, so the model can retry the change
// without another read call; the file is recorded with the hash of data.
func (s *FileState) verify(path string, data []byte) error {
	var want [sha256.Size]byte
	ok := false
	if s != nil {
		s.mu.Lock()
		want, ok = s.seen[path]
		s.mu.Unlock()
		if ok && sha256.Sum256(data) == want {
			return nil
		}
	}
	s.recordData(path, data)
	const header = "Current content (now marked as read; retry the change without reading it again):"
	if ok {
		return fmt.Errorf("%s changed on disk since it was read; read it again before changing it\n%s\n%s", path, header, readContent(data))
	}
	return fmt.Errorf("%s has not been read in this session; read it before changing it\n%s\n%s", path, header, readContent(data))
}

// realFile follows symlinks so state and writes use the file that really exists.
// A path that does not exist is returned unchanged.
func realFile(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// isCRLF reports whether CRLF is the file's dominant line ending.
func isCRLF(data []byte) bool {
	crlf := bytes.Count(data, []byte("\r\n"))
	return crlf > bytes.Count(data, []byte("\n"))-crlf
}

// toStyle converts the line endings of s to CRLF or LF.
func toStyle(s string, crlf bool) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if crlf {
		s = strings.ReplaceAll(s, "\n", "\r\n")
	}
	return s
}

// writeAtomic writes data to file through a temp file in the same directory and
// a rename, so a crash never leaves a half-written file.
// shortcut: owner and extended attributes of an existing file are not preserved.
func writeAtomic(file string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(file), ".torno-*.tmp")
	if err != nil {
		return err
	}
	err = errors.Join(writeSync(tmp, data), tmp.Chmod(mode))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), file)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

func writeSync(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

// commit writes data atomically and records it in state.
func commit(file string, data []byte, mode os.FileMode, state *FileState) error {
	if err := writeAtomic(file, data, mode); err != nil {
		return err
	}
	state.recordData(file, data)
	return nil
}

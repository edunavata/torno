//go:build unix

package watch

import (
	"errors"
	"os"
	"syscall"
)

// sessionActive reports whether another process holds path open for writing. A
// writer holds an exclusive flock for the whole session, so a shared,
// non-blocking flock on our own O_RDONLY descriptor fails while it is open. The
// lock, if taken, is released at once. The second result is false on platforms
// without flock, where activity cannot be told.
func sessionActive(path string) (active, known bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return false, true, err
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	switch {
	case err == nil:
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		return false, true, nil
	case errors.Is(err, syscall.EWOULDBLOCK):
		return true, true, nil
	default:
		return false, true, nil
	}
}

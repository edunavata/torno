//go:build unix

package session

import (
	"errors"
	"os"
	"syscall"
)

// lock takes an exclusive, non-blocking flock on f. The lock goes away when f is closed.
func lock(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrInUse
	}
	return err
}

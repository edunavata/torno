//go:build !linux

package shell

import (
	"context"
	"errors"

	"github.com/edunavata/torno/internal/netproxy"
)

var errNoSandbox = errors.New("OS sandbox not available on this platform")

// Bwrap is the Linux sandbox; here it only exists so callers compile.
type Bwrap struct {
	Strip        []string
	Root         string
	Network      bool
	Egress       *netproxy.Allow
	ReadDirs     []string
	ReadOnlyRoot bool
	Scratch      string
	Denies       PathDenies
}

// Run always fails: there is no sandbox on this platform.
func (Bwrap) Run(context.Context, Cmd) (Result, error) { return Result{}, errNoSandbox }

// BwrapUsable always fails: there is no sandbox on this platform.
func BwrapUsable(context.Context) error { return errNoSandbox }

// CheckRoot has nothing to check: there is no sandbox on this platform.
func CheckRoot(string) error { return nil }

// InSandbox is always false: there is no sandbox on this platform.
func InSandbox() bool { return false }

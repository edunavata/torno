//go:build !linux

package shell

import (
	"context"
	"errors"
)

var errNoSandbox = errors.New("OS sandbox not available on this platform")

// Bwrap is the Linux sandbox; here it only exists so callers compile.
type Bwrap struct {
	Strip        []string
	Root         string
	Network      bool
	ReadDirs     []string
	ReadOnlyRoot bool
	Scratch      string
}

// Run always fails: there is no sandbox on this platform.
func (Bwrap) Run(context.Context, Cmd) (Result, error) { return Result{}, errNoSandbox }

// BwrapUsable always fails: there is no sandbox on this platform.
func BwrapUsable(context.Context) error { return errNoSandbox }

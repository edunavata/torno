//go:build !linux

package netproxy

import (
	"context"
	"os"
)

// The fd transport needs SCM_RIGHTS and the Linux sandbox; elsewhere there is
// no sandbox network to serve.

// NewSocketpair is not supported on this platform.
func NewSocketpair() (host, sandbox *os.File, err error) { return nil, nil, errUnsupported }

// Receive is not supported on this platform.
func Receive(ctx context.Context, sock *os.File, serve ServeFunc) error { return errUnsupported }

// Relay is not supported on this platform.
func Relay(ctx context.Context, fd int, addr string) error { return errUnsupported }

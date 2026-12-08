//go:build linux

package shell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"github.com/edunavata/torno/internal/netproxy"
)

// sandboxExe is where the torno binary is bound, read-only, inside the sandbox
// in proxy mode (under /run, an empty tmpfs). RunRelay refuses to run anywhere
// else, which is how it tells it is inside a sandbox.
const sandboxExe = "/run/torno"

// RunRelay is the hidden `torno __relay FD CMD [ARG...]` subcommand, the only
// process of the proxy mode that runs in the sandbox besides the command (D-061).
// FD is the inherited socketpair end. It listens on netproxy.RelayAddr, hands the
// listener to netproxy.RelayListener, then runs CMD as its child with
// stdin, stdout and stderr passed through, so the relay lives exactly as long
// as the command. It returns the exit status bwrap would report for CMD: its
// exit code, or 128+n when signal n ended it. Both run under the same seccomp
// filter. It only relays an inherited descriptor, but it still refuses to run
// outside the sandbox (exit 2).
func RunRelay(args []string, stderr io.Writer) int {
	if exe, err := os.Executable(); err != nil || exe != sandboxExe {
		fmt.Fprintln(stderr, "torno __relay: internal command, only runs inside the bash sandbox")
		return 2
	}
	fd := -1
	if len(args) >= 2 {
		fd, _ = strconv.Atoi(args[0])
	}
	if fd < 3 {
		fmt.Fprintln(stderr, "torno __relay: usage: __relay FD CMD [ARG...]")
		return 2
	}
	// The descriptor must not reach CMD (or anything it execs): the relay's own
	// copy is the only one that stays open in this process.
	syscall.CloseOnExec(fd)

	// Listen before the command starts, so its first connection cannot be refused.
	l, err := net.Listen("tcp", netproxy.RelayAddr)
	if err != nil {
		fmt.Fprintf(stderr, "torno __relay: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := netproxy.RelayListener(ctx, fd, l); err != nil {
			fmt.Fprintf(stderr, "torno __relay: %v\n", err)
		}
	}()
	defer func() { cancel(); <-done }() // the goroutine ends when ctx does

	cmd := exec.Command(args[1], args[2:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee):
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	default:
		fmt.Fprintf(stderr, "torno __relay: %v\n", err)
		return 127
	}
}

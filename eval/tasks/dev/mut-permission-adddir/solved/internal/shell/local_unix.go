//go:build unix

package shell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// nonInteractive stops tools from waiting for input nobody can give.
var nonInteractive = []string{"GIT_PAGER=cat", "PAGER=cat", "GIT_TERMINAL_PROMPT=0"}

// Run runs c in its own process group; on timeout or cancel the whole group is
// killed. Stdin is /dev/null. A cancelled ctx returns its error. A command
// that ran and failed is a Result, not an error. With Cmd.Stream the combined
// output goes there as it arrives and Result.Output stays empty.
func (l Local) Run(ctx context.Context, c Cmd) (Result, error) {
	rctx := ctx
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		rctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	var out io.Writer
	var kept *capped
	if c.Stream != nil {
		out = c.Stream
	} else {
		kept = &capped{limit: MaxOutput}
		out = kept
	}
	cmd := exec.CommandContext(rctx, "bash", "-c", c.Command)
	cmd.Dir = c.Dir
	cmd.ExtraFiles = c.ExtraFiles
	cmd.Env = append(append(l.environ(os.Environ()), nonInteractive...), c.Env...)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killGroup(cmd) }
	cmd.WaitDelay = 2 * time.Second // a grandchild holding the pipe must not hang Wait
	err := cmd.Run()
	killGroup(cmd) // leftovers of a command that exited by itself
	if cerr := ctx.Err(); cerr != nil {
		return Result{}, fmt.Errorf("run command: %w", cerr)
	}
	res := Result{TimedOut: rctx.Err() != nil}
	if kept != nil {
		res.Output = kept.String()
	}
	var ee *exec.ExitError
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
	case errors.As(err, &ee):
		res.ExitCode = ee.ExitCode()
	default:
		return Result{}, fmt.Errorf("run command: %w", err)
	}
	return res, nil
}

func killGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

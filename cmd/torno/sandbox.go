package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/edunavata/torno/internal/config"
	"github.com/edunavata/torno/internal/shell"
	"github.com/edunavata/torno/internal/ui/headless"
)

// sandboxUsage is the usage of `torno sandbox`.
const sandboxUsage = `usage:
  torno sandbox -- CMD [ARG...]

Runs one command inside the same bubblewrap sandbox the bash tool gets: the
working directory is writable, the rest of the file system is read-only, and
there is no network, whatever sandbox_network says.

CMD and its arguments are passed as argv, with no shell interpretation. stdout
and stderr pass through untruncated and the exit code is the command's.

Flags:
  -h, --help              show this help

The sandbox must be usable: with sandbox = "off" in the user config, or
without bubblewrap, the command does not run and torno exits 1.
`

// errSandboxOff is the reason a command is refused: the sandbox is off, so it
// would run on the host with the user's permissions and network.
var errSandboxOff = errors.New(`bash sandbox is off; set sandbox = "on" in the user config to run commands in it`)

// sandboxCmd runs the `torno sandbox` subcommand: one command in the bash
// sandbox, never on the host.
func sandboxCmd(args []string, stdout, stderr io.Writer) int {
	argv, err := parseSandbox(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(stdout, sandboxUsage)
		return headless.ExitOK
	case err != nil:
		fmt.Fprintf(stderr, "torno sandbox: %v\n", err)
		fmt.Fprintln(stderr, "run 'torno sandbox -h' for usage")
		return headless.ExitUsage
	}

	cwd, err := os.Getwd()
	if err != nil {
		return sandboxFail(stderr, fmt.Errorf("working directory: %w", err))
	}
	cfg, err := config.Load(cwd)
	if err != nil {
		return sandboxFail(stderr, fmt.Errorf("load config: %w", err))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// A script runs without network, whatever the config says.
	local := *cfg
	local.SandboxNetwork = false
	if local.Sandbox == "off" {
		return sandboxFail(stderr, errSandboxOff)
	}
	sh, err := pickShell(ctx, &local, cwd, nil, shell.BwrapUsable)
	if err != nil {
		return sandboxFail(stderr, err)
	}
	b, ok := sh.(shell.Bwrap)
	if !ok {
		// pickShell hands out Local only with the sandbox off; never run there.
		return sandboxFail(stderr, errSandboxOff)
	}
	res, err := b.Run(ctx, shell.Cmd{Command: quoteArgv(argv), Dir: cwd, Stream: stdout})
	if note := shell.RemovedNote(res.Removed); note != "" {
		fmt.Fprintf(stderr, "torno sandbox: %s\n", note)
	}
	if err != nil {
		return sandboxFail(stderr, err)
	}
	if res.ExitCode < 0 {
		return headless.ExitError // killed by a signal
	}
	return res.ExitCode
}

// parseSandbox reads the `torno sandbox` command line and returns CMD with its
// arguments. flag.ErrHelp is returned unchanged; anything else is a usage
// error: only -h/--help is accepted before the required "--".
func parseSandbox(args []string) ([]string, error) {
	i := slices.Index(args, "--")
	head := args
	if i >= 0 {
		head = args[:i]
	}
	for _, a := range head {
		switch {
		case a == "-h" || a == "--help":
			return nil, flag.ErrHelp
		case !strings.HasPrefix(a, "-"):
			if i < 0 {
				return nil, errors.New(`missing "--" before CMD`)
			}
			return nil, fmt.Errorf("unexpected argument %q before %q", a, "--")
		default:
			name, _, _ := strings.Cut(a, "=")
			return nil, fmt.Errorf("unknown flag: %s", name)
		}
	}
	if i < 0 {
		return nil, errors.New(`missing "--" before CMD`)
	}
	if len(args) == i+1 {
		return nil, errors.New(`missing CMD after "--"`)
	}
	return args[i+1:], nil
}

// quoteArgv joins argv into the command string bash -c runs inside the sandbox:
// every argument is POSIX single-quoted, so nothing in it is interpreted.
func quoteArgv(argv []string) string {
	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}

// sandboxFail reports a setup error of the subcommand and returns its exit code.
func sandboxFail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "torno sandbox: %v\n", err)
	return headless.ExitError
}

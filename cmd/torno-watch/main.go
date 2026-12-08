// Command torno-watch reads torno sessions and stream-json runs and renders
// them for a human: it lists the sessions of the last day, shows one session
// and follows it while it is active, or renders a live stream-json stream read
// from stdin. It is strictly read-only: it never writes a session, locks for
// writing, deletes or renames anything, calls a model or runs torno.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/edunavata/torno/internal/watch"
)

// Exit codes: 0 ok, 1 runtime error, 2 usage error.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// errVersion is the error of parse when --version asked for the version.
var errVersion = errors.New("version requested")

// run parses the command line and dispatches to listing, showing or the stdin
// stream renderer.
func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	opt, err := parse(args, stderr)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(stdout, helpText)
		return exitOK
	case errors.Is(err, errVersion):
		info, ok := debug.ReadBuildInfo()
		fmt.Fprintln(stdout, versionLine(info, ok))
		return exitOK
	case err != nil:
		return exitUsage
	}

	wopt := watch.Options{
		Since:    opt.since,
		Active:   opt.active,
		JSON:     opt.json,
		Wide:     opt.wide,
		Flat:     opt.flat,
		NoFollow: opt.noFollow,
		Thinking: watch.ThinkingMode(opt.thinking),
		Color:    useColor(stdout),
		TTY:      isTTY(stdout),
	}

	switch opt.ref {
	case "":
		err = watch.List(stdout, wopt)
	case "-":
		var code int
		code, err = watch.Stream(stdin, stdout, wopt)
		if err != nil {
			fmt.Fprintf(stderr, "torno-watch: %v\n", err)
			return exitError
		}
		return code
	default:
		var path string
		path, err = watch.FindSession("", opt.ref)
		if err == nil {
			// A follow is interrupted by Ctrl-C: intercept the signal so the
			// viewer stops cleanly between polls. Listing and the stdin stream
			// keep the default handler, which ends the process.
			fctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
			defer stop()
			err = watch.Show(fctx, stdout, path, wopt)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "torno-watch: %v\n", err)
		return exitError
	}
	return exitOK
}

// options is the parsed command line.
type options struct {
	since    time.Duration
	active   bool
	json     bool
	wide     bool
	flat     bool
	noFollow bool
	thinking string
	ref      string
}

// parse reads the command line. -h is flag.ErrHelp and --version is errVersion,
// with nothing written; any other error is a usage error already reported on
// errw.
func parse(args []string, errw io.Writer) (options, error) {
	args = reorderArgs(args)
	fs := flag.NewFlagSet("torno-watch", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var (
		since    = fs.Duration("since", watch.DefaultSince, "")
		active   = fs.Bool("active", false, "")
		jsonOut  = fs.Bool("json", false, "")
		wide     = fs.Bool("wide", false, "")
		flat     = fs.Bool("flat", false, "")
		noFollow = fs.Bool("no-follow", false, "")
		thinking = fs.String("thinking", string(watch.ThinkingShort), "")
		version  = fs.Bool("version", false, "")
	)
	fs.BoolVar(version, "V", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return options{}, err
		}
		return options{}, badUsage(errw, parseError(err, args))
	}
	if *version {
		return options{}, errVersion
	}
	if fs.NArg() > 1 {
		return options{}, badUsage(errw, fmt.Errorf("unexpected argument %q", fs.Arg(1)))
	}
	switch watch.ThinkingMode(*thinking) {
	case watch.ThinkingOff, watch.ThinkingShort, watch.ThinkingFull:
	default:
		return options{}, badUsage(errw, fmt.Errorf("invalid --thinking %q: must be off, short or full", *thinking))
	}
	if *since < 0 {
		return options{}, badUsage(errw, fmt.Errorf("invalid --since %v: must be >= 0", *since))
	}
	return options{
		since:    *since,
		active:   *active,
		json:     *jsonOut,
		wide:     *wide,
		flat:     *flat,
		noFollow: *noFollow,
		thinking: *thinking,
		ref:      fs.Arg(0),
	}, nil
}

// valueFlags are the flags that take their value as the next argument, which
// reorderArgs must keep next to the flag.
var valueFlags = map[string]bool{"since": true, "thinking": true}

// reorderArgs moves the flags before the ID|PATH|- argument, so flag.Parse sees
// them wherever the user wrote them. The "--" terminator still ends the flags,
// and everything after it stays positional.
func reorderArgs(args []string) []string {
	var flags, positional []string
	rest := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if rest {
			positional = append(positional, a)
			continue
		}
		if a == "--" {
			rest = true
			continue
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			positional = append(positional, a)
			continue
		}
		flags = append(flags, a)
		name := strings.TrimLeft(a, "-")
		if i := strings.IndexByte(name, '='); i >= 0 {
			name = name[:i]
		}
		if valueFlags[name] && !strings.Contains(a, "=") && i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	if rest {
		flags = append(flags, "--")
	}
	return append(flags, positional...)
}

// badUsage reports a bad command line on errw and returns err as the error of
// parse.
func badUsage(errw io.Writer, err error) error {
	fmt.Fprintf(errw, "torno-watch: %v\n", err)
	fmt.Fprintln(errw, "run 'torno-watch -h' for usage")
	return err
}

// parseError rewrites the flag package's errors the way torno does: it echoes
// the token as typed (--bogus, not -bogus) and says "value" instead of
// "argument".
func parseError(err error, args []string) error {
	msg := err.Error()
	if name, ok := strings.CutPrefix(msg, "flag provided but not defined: -"); ok {
		return fmt.Errorf("unknown flag: %s", flagToken(args, name, false))
	}
	if name, ok := strings.CutPrefix(msg, "flag needs an argument: -"); ok {
		return fmt.Errorf("flag needs a value: %s", flagToken(args, name, true))
	}
	return err
}

// flagToken finds in args the flag token the user typed for name, without any
// "=value". An unknown flag is the first match; a flag missing its value is the
// last argument, so the last match. It falls back to the single-dash form.
func flagToken(args []string, name string, last bool) string {
	found := ""
	for _, a := range args {
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") {
			continue
		}
		tok, _, _ := strings.Cut(a, "=")
		if strings.TrimLeft(tok, "-") == name {
			found = tok
			if !last {
				break
			}
		}
	}
	if found == "" {
		return "-" + name
	}
	return found
}

// isTTY reports whether w is a terminal.
func isTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// useColor reports whether ANSI colors may be written to w: it must be a
// terminal and NO_COLOR must be unset.
func useColor(w io.Writer) bool {
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return false
	}
	return isTTY(w)
}

// versionLine returns the one-line output of --version: the module version
// ("devel" when unknown) and the short vcs revision, marked dirty when the
// tree had local changes.
func versionLine(info *debug.BuildInfo, ok bool) string {
	version := "devel"
	var rev string
	var dirty bool
	if ok && info != nil {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			version = v
		}
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	switch {
	case rev == "":
		return "torno-watch " + version
	case dirty:
		return fmt.Sprintf("torno-watch %s (%s, dirty)", version, rev)
	}
	return fmt.Sprintf("torno-watch %s (%s)", version, rev)
}

// helpText is the usage of torno-watch.
const helpText = `torno-watch: read-only viewer for torno sessions and stream-json runs.

usage:
  torno-watch [flags]             list sessions modified in the last 24h
  torno-watch ID|PATH [flags]     show one session, following it while active
  torno-watch - [flags]           render a stream-json run from stdin
  torno-watch --version

Listing:
  --since DURATION     listing window (default: 24h)
  --wide               add a CWD column
  --flat               do not group sessions

  --active             only active sessions
  --json               one JSON object per session, for scripts

Showing:
  --no-follow          show the session and exit, never follow it
  --thinking MODE      reasoning shown: off, short or full (default: short)

  -V, --version        print the version and exit
  -h, --help           show this help

torno-watch never writes, locks for writing, deletes or renames anything, and
never calls a model or runs torno. Its human output is not a stable contract;
--json is.

Exit codes:
  0    ok
  1    runtime error
  2    usage error, or a stream-json stream that ended without a result
`

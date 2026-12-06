// Package cli implements the lines command and its exit-code contract.
package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

// Exit codes of the lines command.
const (
	exitOK = 0
	// exitUsage is EX_USAGE: a mistake in the command line.
	exitUsage   = 64
	exitLimit   = 2
	exitNoInput = 66
)

const usageText = `usage: lines [--limit N] FILE

Prints the number of lines in FILE.
With --limit N it fails with exit code 2 when FILE has more than N lines.
`

// Run runs the lines command with args and returns its exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("lines", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usageText) }
	limit := fs.Int("limit", 0, "maximum number of lines")

	if err := fs.Parse(args); err != nil {
		// -h and --help are not usage errors: flag prints the usage and
		// returns flag.ErrHelp.
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if *limit < 0 {
		fmt.Fprintf(stderr, "lines: invalid limit %d\n", *limit)
		return exitUsage
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return exitUsage
	}

	f, err := os.Open(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "lines: %v\n", err)
		return exitNoInput
	}
	defer f.Close()

	n, err := countLines(bufio.NewReader(f))
	if err != nil {
		fmt.Fprintf(stderr, "lines: %v\n", err)
		return exitNoInput
	}
	if *limit > 0 && n > *limit {
		fmt.Fprintf(stderr, "lines: %d lines exceeds the limit of %d\n", n, *limit)
		return exitLimit
	}
	fmt.Fprintf(stdout, "%d\n", n)
	return exitOK
}

// countLines returns the number of newline-terminated lines in r.
func countLines(r *bufio.Reader) (int, error) {
	n := 0
	for {
		b, err := r.ReadBytes('\n')
		if len(b) > 0 {
			n++
		}
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return n, err
		}
	}
}

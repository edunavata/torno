//go:build !linux

package shell

import (
	"fmt"
	"io"
)

// RunRelay is the hidden `torno __relay` subcommand; there is no sandbox here.
func RunRelay(args []string, stderr io.Writer) int {
	fmt.Fprintln(stderr, "torno __relay: needs the Linux sandbox")
	return 2
}

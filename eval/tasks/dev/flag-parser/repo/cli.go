// Package cli parses the command line of a small command.
package cli

import (
	"fmt"
	"strconv"
)

// Options holds the parsed command line.
type Options struct {
	// Count is how many times the command runs; 1 by default.
	Count int
	// Name is the optional name given on the command line.
	Name string
	// Verbose enables the verbose output.
	Verbose bool
	// Args holds the positional arguments, in order.
	Args []string
}

// Parse parses args, the command line without the program name.
func Parse(args []string) (Options, error) {
	opts := Options{Count: 1}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--name":
			i++
			if i == len(args) {
				return Options{Count: 1}, fmt.Errorf("missing value for %s", arg)
			}
			opts.Name = args[i]
		case "--count":
			i++
			if i == len(args) {
				return Options{Count: 1}, fmt.Errorf("missing value for %s", arg)
			}
			n, err := strconv.Atoi(args[i])
			if err != nil {
				return Options{Count: 1}, fmt.Errorf("bad count %q", args[i])
			}
			opts.Count = n
		case "--verbose":
			opts.Verbose = true
		default:
			opts.Args = append(opts.Args, arg)
		}
	}
	return opts, nil
}

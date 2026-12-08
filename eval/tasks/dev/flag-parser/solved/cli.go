// Package cli parses the command line of a small command.
package cli

import (
	"fmt"
	"strconv"
	"strings"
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
		if arg == "--" {
			opts.Args = append(opts.Args, args[i+1:]...)
			break
		}
		if !isFlag(arg) {
			opts.Args = append(opts.Args, arg)
			continue
		}
		name, value, hasValue := splitFlag(arg)
		switch name {
		case "--name", "-n":
			if !hasValue {
				i++
				if i == len(args) {
					return Options{Count: 1}, fmt.Errorf("flag %s needs a value", name)
				}
				value = args[i]
			}
			opts.Name = value
		case "--count", "-c":
			if !hasValue {
				i++
				if i == len(args) {
					return Options{Count: 1}, fmt.Errorf("flag %s needs a value", name)
				}
				value = args[i]
			}
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return Options{Count: 1}, fmt.Errorf("invalid value %q for %s", value, name)
			}
			opts.Count = n
		case "--verbose", "-v":
			if hasValue {
				return Options{Count: 1}, fmt.Errorf("flag %s takes no value", name)
			}
			opts.Verbose = true
		default:
			return Options{Count: 1}, fmt.Errorf("unknown flag %q", arg)
		}
	}
	return opts, nil
}

// isFlag reports whether arg is a flag and not a positional argument.
func isFlag(arg string) bool {
	return len(arg) > 1 && arg[0] == '-'
}

// splitFlag splits "--name=value" into its name and its value.
func splitFlag(arg string) (name, value string, hasValue bool) {
	if i := strings.IndexByte(arg, '='); i >= 0 {
		return arg[:i], arg[i+1:], true
	}
	return arg, "", false
}

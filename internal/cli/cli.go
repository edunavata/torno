// Package cli holds the command-line helpers the torno binaries share: the
// rewording of the flag errors, the usage-error template, the terminal colour
// rules and the --version line. The copies they used to carry differed only in
// the program name, which each function here takes as an argument. It imports
// only the standard library.
package cli

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"
)

// ParseError rewrites the flag package's errors for the user: it echoes the
// token as typed (--bogus, not -bogus) and says "value" instead of "argument".
func ParseError(err error, args []string) error {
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

// UsageError reports a bad command line: one error line naming prog and the
// hint to -h, both to w.
func UsageError(w io.Writer, prog string, err error) {
	fmt.Fprintf(w, "%s: %v\n", prog, err)
	fmt.Fprintf(w, "run '%s -h' for usage\n", prog)
}

// IsTTY reports whether w is a terminal, so colored output is allowed there.
// Colors are never sent to a pipe or a file.
func IsTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// UseColor reports whether ANSI colors may be written to w: it must be a
// terminal and NO_COLOR must be unset.
func UseColor(w io.Writer) bool {
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return false
	}
	return IsTTY(w)
}

// Version returns the module version of this build: "devel" when it carries
// none.
func Version(info *debug.BuildInfo, ok bool) string {
	if ok && info != nil {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			return v
		}
	}
	return "devel"
}

// VersionLine returns the one-line output of --version: prog, the module
// version ("devel" when unknown) and the short vcs revision, marked dirty when
// the tree had local changes.
func VersionLine(prog string, info *debug.BuildInfo, ok bool) string {
	version := Version(info, ok)
	var rev string
	var dirty bool
	if ok && info != nil {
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
		return prog + " " + version
	case dirty:
		return fmt.Sprintf("%s %s (%s, dirty)", prog, version, rev)
	}
	return fmt.Sprintf("%s %s (%s)", prog, version, rev)
}

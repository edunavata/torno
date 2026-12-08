package permission

import (
	"slices"
	"strings"
)

// Argument checks for the read-only commands that have options able to write
// files or run programs (sed, jq, sort, uniq, diff), and for those that take
// option values (cut, head, tail). Each accepts only the forms it can read
// exactly; every option value must be a non-empty literal; everything else is
// not read-only and asks.

// scriptArgs returns the indexes in lits[1:] of the script or filter of a
// read-only sed or jq call: they are program text, not paths.
func scriptArgs(lits []string) []int {
	switch lits[0] {
	case "sed":
		if ok, idx := sedArgs(lits[1:]); ok {
			return idx
		}
	case "jq":
		if ok, idx := jqArgs(lits[1:]); ok {
			if idx >= 0 {
				return []int{idx}
			}
		}
	}
	return nil
}

// grepOptions lists the short and long options patternArgs understands: short
// letters that take no value, and long options that take none.
var grepOptions = map[string]struct {
	short string
	long  []string
}{
	"grep": {
		short: "rRnHhiIvwxlLcsoqEFGPaUzZ",
		long: []string{"--recursive", "--line-number", "--ignore-case", "--invert-match",
			"--word-regexp", "--line-regexp", "--files-with-matches", "--files-without-match",
			"--count", "--no-messages", "--only-matching", "--quiet", "--silent",
			"--extended-regexp", "--fixed-strings", "--perl-regexp", "--with-filename",
			"--no-filename", "--text"},
	},
	"rg": {
		short: "nisSFwxvlcuHIN.",
		long: []string{"--no-heading", "--hidden", "--smart-case", "--fixed-strings",
			"--files-with-matches", "--line-number", "--ignore-case", "--word-regexp", "--count"},
	},
}

// patternArgs returns the indexes in args of the pattern words of a grep or rg
// call, or nil when the options are not all understood. The words are program
// text, not paths, so checkPaths must not decide them.
func patternArgs(name string, args []string) []int {
	opts, ok := grepOptions[name]
	if !ok {
		return nil
	}
	var patterns []int
	haveE, operand, done := false, false, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case done:
			if !haveE && !operand {
				patterns = append(patterns, i)
				operand = true
			}
		case a == "--":
			done = true
		case strings.HasPrefix(a, "--"):
			long, _, hasValue := strings.Cut(a, "=")
			switch {
			case hasValue && long == "--file":
				// a keyword file, never a pattern: its value is checked as a path
			case hasValue && long == "--regexp":
				patterns = append(patterns, i)
				haveE = true
			case hasValue:
				// an option value that is not a pattern, never a path either
			case slices.Contains(opts.long, a):
			default:
				return nil
			}
		case isShortCluster(a, opts.short):
		case a == "-e":
			if i+1 >= len(args) {
				return nil
			}
			i++
			patterns = append(patterns, i)
			haveE = true
		case isOption(a):
			return nil
		default:
			if !haveE && !operand {
				patterns = append(patterns, i)
				operand = true
			}
		}
	}
	return patterns
}

// isOption reports whether a looks like an option: it starts with - and is not
// the lone - (standard input).
func isOption(a string) bool { return a != "-" && strings.HasPrefix(a, "-") }

// isShortCluster reports whether a is a single-dash option cluster whose
// letters are all in letters.
func isShortCluster(a, letters string) bool {
	if len(a) < 2 || a[0] != '-' || a[1] == '-' {
		return false
	}
	for _, r := range a[1:] {
		if !strings.ContainsRune(letters, r) {
			return false
		}
	}
	return true
}

// sedArgs accepts `sed -n SCRIPT [FILE...]` (also -e SCRIPT, -E, -r) where every
// script only prints: lines selected by addresses, then p. scripts are the
// indexes in args of the script words.
func sedArgs(args []string) (ok bool, scripts []int) {
	quiet, haveE := false, false
	var positional []int
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case len(positional) > 0 && isOption(a): // getopt stops at the first operand (BSD/macOS)
			return false, nil
		case a == "-e":
			if i+1 >= len(args) || !plainValue(args[i+1]) || !sedPrintScript(args[i+1]) {
				return false, nil
			}
			i++
			scripts = append(scripts, i)
			haveE = true
		case isShortCluster(a, "nEr"):
			quiet = quiet || strings.Contains(a, "n")
		case a == "--quiet" || a == "--silent":
			quiet = true
		case a == "--regexp-extended":
		case a != "-" && strings.HasPrefix(a, "-"): // -i, -f, -s, --in-place, --file, --, ...
			return false, nil
		default:
			positional = append(positional, i)
		}
	}
	if !quiet {
		return false, nil
	}
	if !haveE {
		if len(positional) == 0 || !plainValue(args[positional[0]]) || !sedPrintScript(args[positional[0]]) {
			return false, nil
		}
		scripts = append(scripts, positional[0])
	}
	return true, scripts
}

// sedPrintScript reports whether s is one or more print commands separated by
// ; or newlines, each `[addr[,addr]][!]p` with addr a line number, first~step, $,
// or /regex/ (with I or M), and a second address that may be +N or ~N.
func sedPrintScript(s string) bool {
	i, n, commands := 0, len(s), 0
	space := func() {
		for i < n && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
	}
	digits := func() bool {
		start := i
		for i < n && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i > start
	}
	address := func(second bool) bool {
		switch {
		case i < n && s[i] == '$':
			i++
		case i < n && s[i] == '/':
			i++
			for {
				if i >= n {
					return false
				}
				c := s[i]
				switch {
				case c == '\\':
					if i+1 >= n || s[i+1] == '\n' {
						return false
					}
					i += 2
					continue
				case c == '[' || c == '\n': // bracket expressions may hold a /; not modelled
					return false
				}
				i++
				if c == '/' {
					break
				}
			}
			for i < n && (s[i] == 'I' || s[i] == 'M') {
				i++
			}
		case second && i < n && (s[i] == '+' || s[i] == '~'):
			i++
			return digits()
		default:
			if !digits() {
				return false
			}
			if !second && i < n && s[i] == '~' {
				i++
				return digits()
			}
		}
		return true
	}
	for {
		space()
		for i < n && (s[i] == ';' || s[i] == '\n') {
			i++
			space()
		}
		if i >= n {
			return commands > 0
		}
		if s[i] == '$' || s[i] == '/' || (s[i] >= '0' && s[i] <= '9') {
			if !address(false) {
				return false
			}
			space()
			if i < n && s[i] == ',' {
				i++
				space()
				if !address(true) {
					return false
				}
			}
			space()
		}
		if i < n && s[i] == '!' {
			i++
			space()
		}
		if i >= n || s[i] != 'p' {
			return false
		}
		i++
		commands++
		space()
		if i < n && s[i] != ';' && s[i] != '\n' {
			return false
		}
	}
}

// jqForbidden are words a jq filter may not contain: modules read files, env and
// $ENV expose the environment.
var jqForbidden = []string{"import", "include", "modulemeta", "get_search_list", "env", "ENV", "$__prog_args"}

// jqArgs accepts jq with output/input flags that take no value, and a filter
// free of modules and environment access. filter is the index of the filter in
// args.
func jqArgs(args []string) (ok bool, filter int) {
	filter = -1
	flags := []string{"--compact-output", "--raw-output", "--slurp", "--null-input", "--exit-status",
		"--sort-keys", "--color-output", "--monochrome-output", "--ascii-output", "--join-output",
		"--raw-input", "--tab", "--raw-output0"}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case filter >= 0 && isOption(a): // getopt stops at the first operand (BSD/macOS)
			return false, -1
		case isShortCluster(a, "crsneSCMajR") || slices.Contains(flags, a):
		case a != "-" && strings.HasPrefix(a, "-"): // -f, -L, --from-file, --arg, --argjson, --indent, --rawfile, --slurpfile, --args, ...
			return false, -1
		case filter < 0:
			filter = i
			if !plainValue(a) || slices.ContainsFunc(jqForbidden, func(w string) bool { return strings.Contains(a, w) }) {
				return false, -1
			}
		}
	}
	return filter >= 0, filter
}

// sortOpts lists the only options sort may have; everything else asks, notably
// -o/--output (write a file), --compress-program (runs a program), -T,
// --files0-from, --random-source, -c, -m, --debug and abbreviated long options.
var sortOpts = optSpec{
	flags:  "bdfgiMhnRrsuVz",
	values: "ktS",
	long: []string{"--ignore-leading-blanks", "--dictionary-order", "--ignore-case", "--general-numeric-sort",
		"--ignore-nonprinting", "--month-sort", "--human-numeric-sort", "--numeric-sort", "--random-sort",
		"--reverse", "--stable", "--unique", "--version-sort", "--zero-terminated"},
	longNext: []string{"--key", "--field-separator", "--buffer-size"},
}

func sortArgs(args []string) bool { return sortOpts.parse(args) }

// plainValue reports whether v can be an option value: a non-empty literal.
func plainValue(v string) bool {
	return v != "" && !strings.Contains(v, dynamic)
}

// nextValue returns the argument after args[i], which must be a plain value.
func nextValue(args []string, i int) (string, bool) {
	if i+1 >= len(args) || !plainValue(args[i+1]) {
		return "", false
	}
	return args[i+1], true
}

// uniqArgs accepts uniq with its flags and at most one file: a second file
// argument is the output file. The value of -f, -s and -w must be a non-empty literal.
func uniqArgs(args []string) bool {
	files := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case files > 0 && isOption(a): // getopt stops at the first operand (BSD/macOS)
			return false
		case slices.Contains([]string{"--count", "--repeated", "--unique", "--ignore-case", "--zero-terminated"}, a):
		case a != "-" && strings.HasPrefix(a, "--"):
			return false
		case a != "-" && strings.HasPrefix(a, "-"):
			for j := 1; j < len(a); j++ {
				switch c := a[j]; {
				case strings.IndexByte("cdDiuz0123456789", c) >= 0:
				case strings.IndexByte("fsw", c) >= 0:
					if j < len(a)-1 {
						if !plainValue(a[j+1:]) {
							return false
						}
					} else if _, ok := nextValue(args, i); ok {
						i++
					} else {
						return false
					}
					j = len(a)
				default:
					return false
				}
			}
		default:
			files++
		}
	}
	return files <= 1
}

// optSpec lists every option a command may have; anything else is rejected.
type optSpec struct {
	flags    string   // short options without a value
	values   string   // short options with a value, attached (-n5) or next argument
	digits   bool     // -NUM is accepted (head -5)
	long     []string // exact long options without a value, "=value" included when fixed
	longEq   []string // long options whose value follows "=" (--unified=3)
	longNext []string // long options whose value follows "=" or is the next argument
}

// parse reports whether args use only options of s, each value a non-empty literal.
// Options after the first operand are not accepted: BSD/macOS getopt stops there.
func (s optSpec) parse(args []string) bool {
	operand := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case operand && isOption(a):
			return false
		case a == "--":
			return true
		case strings.HasPrefix(a, "--"):
			name, val, hasVal := strings.Cut(a, "=")
			switch {
			case slices.Contains(s.long, a):
			case slices.Contains(s.longEq, name):
				if !hasVal || !plainValue(val) {
					return false
				}
			case slices.Contains(s.longNext, name):
				if hasVal {
					if !plainValue(val) {
						return false
					}
				} else if _, ok := nextValue(args, i); ok {
					i++
				} else {
					return false
				}
			default:
				return false
			}
		case isOption(a):
			for j := 1; j < len(a); j++ {
				c := a[j]
				switch {
				case strings.IndexByte(s.flags, c) >= 0 || (s.digits && c >= '0' && c <= '9'):
				case strings.IndexByte(s.values, c) >= 0:
					if j < len(a)-1 {
						if !plainValue(a[j+1:]) {
							return false
						}
					} else if _, ok := nextValue(args, i); ok {
						i++
					} else {
						return false
					}
					j = len(a)
				default:
					return false
				}
			}
		default:
			operand = true
		}
	}
	return true
}

var (
	cutOpts  = optSpec{flags: "snz", values: "bcfd", long: []string{"--only-delimited", "--complement", "--zero-terminated"}, longNext: []string{"--bytes", "--characters", "--fields", "--delimiter", "--output-delimiter"}}
	headOpts = optSpec{flags: "qvz", values: "nc", digits: true, long: []string{"--quiet", "--silent", "--verbose", "--zero-terminated"}, longNext: []string{"--lines", "--bytes"}}
	tailOpts = headOpts
	// diff takes only these: -l/--paginate (runs pr), -X/--exclude-from,
	// --from-file, --to-file and everything else are out.
	diffOpts = optSpec{flags: "ucqrNwbBiy", values: "U", long: []string{"--brief", "--color=never"}, longEq: []string{"--unified"}}
)

func cutArgs(args []string) bool  { return cutOpts.parse(args) }
func headArgs(args []string) bool { return headOpts.parse(args) }
func tailArgs(args []string) bool { return tailOpts.parse(args) }
func diffArgs(args []string) bool { return diffOpts.parse(args) }

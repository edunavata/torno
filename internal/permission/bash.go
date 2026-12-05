package permission

import (
	"path/filepath"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// The bash tool is checked per subcommand. Limits, by design: commands that run
// other commands from a string (sh -c, eval, xargs) are not looked into and
// ask; a VAR=x prefix is ignored when matching rules but removes read-only status
// (LD_PRELOAD=x ls must not pass). These rules are not a security
// boundary: the OS sandbox is.
const bashTool = "bash"

// dynamic stands for an argument that is not a plain literal (a variable, etc.).
const dynamic = "\x00"

type subcommand struct {
	text     string // normalized command words for rule matching
	rawText  string // unquoted command keeping binary path, when binary has '/'
	readOnly bool
	args     []string // literal arguments after the command name, for path checks
	writes   []string // destinations of write redirections; dynamic if unresolvable
	reads    []string // sources of input redirections; dynamic if unresolvable
	cd       bool     // a read-only `cd <literal>`: args[0] is where later commands may run
}

// subcommands lists every command in cmd, including those nested in
// $(...), backticks, <(...), subshells, pipes, and && || ; lists. A command
// that does not parse is one subcommand that is never read-only.
func subcommands(cmd string) []subcommand {
	file, err := syntax.NewParser().Parse(strings.NewReader(cmd), "")
	if err != nil {
		return []subcommand{{text: cmd}}
	}
	var out []subcommand
	pr := syntax.NewPrinter()
	syntax.Walk(file, func(n syntax.Node) bool {
		st, ok := n.(*syntax.Stmt)
		if !ok {
			return true
		}
		writes, reads := writeTargets(st.Redirs), readTargets(st.Redirs)
		switch c := st.Cmd.(type) {
		case *syntax.CallExpr:
			if len(c.Args) == 0 { // bare assignments: X=1 changes the environment of what follows
				out = append(out, subcommand{text: stmtText(pr, st, cmd), writes: writes, reads: reads})
				break
			}
			words := wordTexts(pr, c.Args)
			text, rawText := normalizeCommand(words)
			lits := literals(c.Args)
			ro := len(writes) == 0 && len(c.Assigns) == 0 && readOnlyCmd(lits)
			out = append(out, subcommand{text, rawText, ro, lits[1:], writes, reads, ro && lits[0] == "cd"})
		case nil, *syntax.BinaryCmd, *syntax.Subshell, *syntax.Block:
			// containers: their inner statements are visited on their own
			if len(writes) > 0 || len(reads) > 0 {
				out = append(out, subcommand{text: "<redirect>", readOnly: len(writes) == 0, writes: writes, reads: reads})
			}
		default: // export, declare, let, loops, ...: never read-only
			out = append(out, subcommand{text: stmtText(pr, st, cmd), writes: writes, reads: reads})
		}
		return true
	})
	if len(out) == 0 {
		return []subcommand{{text: cmd}}
	}
	return out
}

// stmtText prints the command of st without its redirections; fallback if that fails.
func stmtText(pr *syntax.Printer, st *syntax.Stmt, fallback string) string {
	var b strings.Builder
	if err := pr.Print(&b, &syntax.Stmt{Cmd: st.Cmd}); err != nil {
		return fallback
	}
	return strings.TrimSpace(b.String())
}

// writeTargets returns the destination of every redirection in rs that may write
// a file, using dynamic when the target is not a literal. 2>&1 and >/dev/null
// are ignored.
func writeTargets(rs []*syntax.Redirect) []string {
	var out []string
	for _, r := range rs {
		if t, ok := writeTarget(r); ok {
			out = append(out, t)
		}
	}
	return out
}

// readTargets returns the source of every input redirection in rs (< and <>),
// using dynamic when the target is not a literal.
func readTargets(rs []*syntax.Redirect) []string {
	var out []string
	for _, r := range rs {
		if r.Op != syntax.RdrIn && r.Op != syntax.RdrInOut {
			continue
		}
		if t, ok := literal(r.Word); ok {
			out = append(out, t)
		} else {
			out = append(out, dynamic)
		}
	}
	return out
}

func writeTarget(r *syntax.Redirect) (string, bool) {
	switch r.Op {
	case syntax.RdrOut, syntax.AppOut, syntax.ClbOut, syntax.RdrInOut, syntax.RdrAll, syntax.AppAll, syntax.DplOut:
		target, ok := literal(r.Word)
		if r.Op == syntax.DplOut && ok && (target == "-" || strings.Trim(target, "0123456789") == "") {
			return "", false
		}
		if ok && target == "/dev/null" {
			return "", false
		}
		if !ok {
			return dynamic, true
		}
		return target, true
	}
	return "", false
}

func wordTexts(pr *syntax.Printer, words []*syntax.Word) []string {
	out := make([]string, len(words))
	var b strings.Builder
	for i, w := range words {
		if s, ok := literal(w); ok {
			out[i] = s
			continue
		}
		b.Reset()
		if err := pr.Print(&b, w); err != nil {
			out[i] = dynamic
		} else {
			out[i] = b.String()
		}
	}
	return out
}

// normalizeCommand strips command/env wrappers, the binary directory, and git
// global options for rule matching. If the command binary had a directory
// component, rawText keeps the path-qualified form so path-specific rules
// (e.g. Bash(src/run *)) still match.
func normalizeCommand(words []string) (text, rawText string) {
	for len(words) > 0 {
		switch baseCmd(words[0]) {
		case "command":
			rest, ok := stripCommand(words[1:])
			if !ok || len(rest) == 0 {
				return strings.Join(words, " "), ""
			}
			words = rest
		case "env":
			rest := stripEnv(words[1:])
			if len(rest) == 0 {
				return strings.Join(words, " "), ""
			}
			words = rest
		default:
			goto unwrapped
		}
	}
unwrapped:
	if len(words) == 0 {
		return "", ""
	}
	if strings.Contains(words[0], "/") {
		if base := baseCmd(words[0]); base != words[0] {
			rawText = strings.Join(words, " ")
			words = slices.Clone(words)
			words[0] = base
		}
	}
	if words[0] == "git" {
		words = stripGitFlags(words)
	}
	return strings.Join(words, " "), rawText
}

// suffixes returns the normalized form of every proper suffix of the words of
// text and of rawText, so a wrapper before the real command does not hide it.
// Words are split on spaces: a quoted space only adds keys, which is the safe side.
func suffixes(text, rawText string) []string {
	var out []string
	for _, s := range []string{text, rawText} {
		words := strings.Split(s, " ")
		for i := 1; s != "" && i < len(words); i++ {
			t, raw := normalizeCommand(words[i:])
			out = append(out, strings.Join(words[i:], " "), t)
			if raw != "" {
				out = append(out, raw)
			}
		}
	}
	return out
}

func baseCmd(w string) string {
	if !strings.Contains(w, "/") {
		return w
	}
	b := filepath.Base(w)
	if b == "" || b == "." || b == ".." || b == "/" {
		return w
	}
	return b
}

func stripCommand(args []string) ([]string, bool) {
	for i, a := range args {
		switch {
		case a == "--":
			return args[i+1:], true
		case a == "-p":
			continue
		case strings.HasPrefix(a, "-") && len(a) > 1:
			if strings.ContainsAny(a[1:], "vV") {
				return nil, false
			}
			if strings.Trim(a[1:], "p") == "" {
				continue
			}
			return args[i:], true
		default:
			return args[i:], true
		}
	}
	return nil, false
}

func stripEnv(args []string) []string {
	optsDone := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !optsDone {
			switch {
			case a == "--":
				optsDone = true
				continue
			case a == "-i" || a == "--ignore-environment" || a == "-0" || a == "--null" || a == "-v" || a == "--debug":
				continue
			case a == "-u" || a == "--unset" || a == "-C" || a == "--chdir" || a == "-S" || a == "--split-string" || a == "-a" || a == "--argv0":
				if i+1 >= len(args) {
					return nil
				}
				i++
				continue
			case strings.HasPrefix(a, "--unset=") ||
				strings.HasPrefix(a, "--chdir=") ||
				strings.HasPrefix(a, "--split-string=") ||
				strings.HasPrefix(a, "--argv0=") ||
				(len(a) > 2 && strings.HasPrefix(a, "-") && (a[1] == 'u' || a[1] == 'C' || a[1] == 'S')):
				continue
			case strings.HasPrefix(a, "-") && len(a) > 1:
				return args[i:]
			}
		}
		if k, _, ok := strings.Cut(a, "="); ok && k != "" && !strings.Contains(k, "/") {
			continue
		}
		return args[i:]
	}
	return nil
}

// stripGitFlags drops git's global options (every word starting with "-" before
// the subcommand, plus the separate value of those that take one).
func stripGitFlags(words []string) []string {
	out := []string{words[0]}
	for i := 1; i < len(words); i++ {
		w := words[i]
		if !strings.HasPrefix(w, "-") || w == "-" {
			return append(out, words[i:]...)
		}
		switch w {
		case "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--config-env", "--super-prefix":
			i++
		}
	}
	return out
}

func literals(words []*syntax.Word) []string {
	out := make([]string, len(words))
	for i, w := range words {
		if s, ok := literal(w); ok {
			out[i] = s
		} else {
			out[i] = dynamic
		}
	}
	return out
}

// literal returns what bash passes to the program for a word made only of plain
// and quoted text: backslash escapes are resolved. $'...' and $"..." are not literal.
func literal(w *syntax.Word) (string, bool) {
	var b strings.Builder
	for _, p := range w.Parts {
		switch p := p.(type) {
		case *syntax.Lit:
			b.WriteString(unescape(p.Value, ""))
		case *syntax.SglQuoted:
			if p.Dollar {
				return "", false
			}
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			if p.Dollar {
				return "", false
			}
			for _, q := range p.Parts {
				l, ok := q.(*syntax.Lit)
				if !ok {
					return "", false
				}
				b.WriteString(unescape(l.Value, "$`\"\\"))
			}
		default:
			return "", false
		}
	}
	return b.String(), true
}

// unescape resolves backslashes in s: backslash-newline disappears and \c becomes c,
// for any c when only is empty, otherwise only for c in only (other backslashes stay).
func unescape(s, only string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			if c := s[i+1]; c == '\n' || only == "" || strings.IndexByte(only, c) >= 0 {
				i++
				if c != '\n' {
					b.WriteByte(c)
				}
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

var readOnlyCmds = map[string]bool{
	"ls": true, "cat": true, "pwd": true, "head": true, "tail": true, "wc": true,
	"grep": true, "echo": true, "which": true, "file": true, "stat": true,
}

var findWrites = []string{"-exec", "-execdir", "-ok", "-okdir", "-delete", "-fprint", "-fprint0", "-fprintf", "-fls"}

// readOnlyCmd reports whether args (command name first) cannot change anything.
// Everything not listed is not read-only.
func readOnlyCmd(args []string) bool {
	for _, a := range args {
		if a == dynamic || strings.Contains(a, "{") || isOtherTilde(a) || shortOptPath(a) { // $VAR, $(...), `...`, braces, ~user: unknowable
			return false
		}
		if strings.HasPrefix(a, "--") {
			if _, val, ok := strings.Cut(a, "="); ok && isOtherTilde(val) {
				return false
			}
		}
	}
	name, rest := args[0], args[1:]
	switch name {
	case "cd":
		// Only `cd <one literal path>`: no option, no `cd` alone or `cd -` (home, OLDPWD).
		// The target is checked as a path argument (outside the root asks, a symlink is
		// resolved, Read deny rules apply). Check then checks every later relative path
		// against the root and against each such target, whatever the && || ; or
		// subshell structure.
		return len(rest) == 1 && rest[0] != "" && !strings.HasPrefix(rest[0], "-")
	case "find":
		return !slices.ContainsFunc(rest, func(a string) bool { return slices.Contains(findWrites, a) })
	case "rg":
		return !hasPrefix(rest, "--pre", "--hostname-bin")
	case "tree":
		// -o FILE writes; short flags may be combined (-ao FILE).
		return !slices.ContainsFunc(rest, func(a string) bool {
			return strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "o")
		})
	case "git":
		if len(rest) == 0 {
			return false
		}
		switch rest[0] {
		case "status", "diff", "log", "show":
			// these run configured external programs; git accepts abbreviated long options
			return !slices.ContainsFunc(rest[1:], func(a string) bool {
				a, _, _ = strings.Cut(a, "=")
				abbrev := len(a) >= 3 && strings.HasPrefix(a, "--") && (strings.HasPrefix("--ext-diff", a) || strings.HasPrefix("--textconv", a))
				return abbrev || strings.HasPrefix(a, "--output")
			})
		case "rev-parse":
			return true
		case "branch":
			return len(rest) == 1
		}
		return false
	case "go":
		if len(rest) == 0 {
			return false
		}
		switch rest[0] {
		case "version":
			return true
		case "list":
			return !hasPrefix(rest[1:], "-exec", "-toolexec")
		case "env":
			return !slices.ContainsFunc(rest[1:], func(a string) bool { return a == "-w" || a == "-u" })
		}
		return false
	}
	return readOnlyCmds[name]
}

func hasPrefix(args []string, prefixes ...string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(a, p) })
	})
}

// shortOptPath reports a short option with a path-looking value attached (-f/x,
// -f./x, -f~/x): the command reads the file but the path is not its own argument.
func shortOptPath(a string) bool {
	if len(a) < 3 || a[0] != '-' || a[1] == '-' {
		return false
	}
	return strings.Contains(a, "/") || a[2] == '.' || a[2] == '~'
}

func isOtherTilde(a string) bool {
	return strings.HasPrefix(a, "~") && a != "~" && !strings.HasPrefix(a, "~/")
}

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

type redirectTarget struct {
	path        string
	complexGlob bool
}

type subcommand struct {
	name        string // command word as bash passes it, before wrappers and binary paths are stripped
	assigns     bool   // the statement had VAR=val prefixes
	text        string // normalized command words for rule matching
	rawText     string // unquoted command keeping binary path, when binary has '/'
	readOnly    bool
	args        []string         // literal arguments after the command name, for path checks
	complexArgs []bool           // true where args[i] has an unquoted complex glob/brace/extglob
	writes      []redirectTarget // destinations of write redirections; dynamic if unresolvable
	reads       []redirectTarget // sources of input redirections; dynamic if unresolvable
	cd          bool             // a read-only `cd <literal>`: args[0] is where later commands may run
	opaque      bool             // sh -c, bash -c, xargs, find mutating, or unparseable wrapper
	inner       *subcommand      // unwrapped command for wrapper checks (nice, timeout, exec, etc.)
	mutatesLink bool             // command (possibly wrapped) may create/move a symlink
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
			out = append(out, buildCallSubcommand(pr, c.Args, len(c.Assigns) > 0, writes, reads))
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
func writeTargets(rs []*syntax.Redirect) []redirectTarget {
	var out []redirectTarget
	for _, r := range rs {
		if t, ok := writeTarget(r); ok {
			out = append(out, t)
		}
	}
	return out
}

// readTargets returns the source of every input redirection in rs (< and <>),
// using dynamic when the target is not a literal.
func readTargets(rs []*syntax.Redirect) []redirectTarget {
	var out []redirectTarget
	for _, r := range rs {
		if r.Op != syntax.RdrIn && r.Op != syntax.RdrInOut {
			continue
		}
		if t, ok := literal(r.Word); ok {
			out = append(out, redirectTarget{path: t, complexGlob: wordHasComplexGlob(r.Word)})
		} else {
			out = append(out, redirectTarget{path: dynamic})
		}
	}
	return out
}

func writeTarget(r *syntax.Redirect) (redirectTarget, bool) {
	switch r.Op {
	case syntax.RdrOut, syntax.AppOut, syntax.ClbOut, syntax.RdrInOut, syntax.RdrAll, syntax.AppAll, syntax.DplOut:
		target, ok := literal(r.Word)
		if r.Op == syntax.DplOut && ok && (target == "-" || strings.Trim(target, "0123456789") == "") {
			return redirectTarget{}, false
		}
		if ok && target == "/dev/null" {
			return redirectTarget{}, false
		}
		if !ok {
			return redirectTarget{path: dynamic}, true
		}
		return redirectTarget{path: target, complexGlob: wordHasComplexGlob(r.Word)}, true
	}
	return redirectTarget{}, false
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
			case a == "-S" || a == "--split-string" || strings.HasPrefix(a, "--split-string=") || (len(a) >= 2 && strings.HasPrefix(a, "-S")):
				return nil
			case a == "-u" || a == "--unset" || a == "-C" || a == "--chdir" || a == "-a" || a == "--argv0":
				if i+1 >= len(args) {
					return nil
				}
				i++
				continue
			case strings.HasPrefix(a, "--unset=") ||
				strings.HasPrefix(a, "--chdir=") ||
				strings.HasPrefix(a, "--argv0=") ||
				(len(a) > 2 && strings.HasPrefix(a, "-") && (a[1] == 'u' || a[1] == 'C')):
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

// literals returns the literal value of every word, or dynamic. printArguments
// relaxes the rules for the arguments of echo and printf (see literalEcho).
func literals(words []*syntax.Word, printArguments bool) []string {
	out := make([]string, len(words))
	for i, w := range words {
		s, ok := literal(w)
		if printArguments {
			s, ok = literalEcho(w)
		}
		if ok {
			out[i] = s
		} else {
			out[i] = dynamic
		}
	}
	return out
}

// literal returns what bash passes to the program for a word made only of plain
// and quoted text: backslash escapes are resolved. $'...' and $"..." are not literal.
func literal(w *syntax.Word) (string, bool) { return literalParts(w, false) }

// literalEcho is literal for the arguments of echo and printf. There, the
// special parameters bash sets itself ($? $# $$ $! $- $0), inside double
// quotes, are not treated as dynamic expansion: they expand to a status, a
// count, a process id or a flag list the shell chose, and the command only
// prints them. Any other expansion, and these outside double quotes, is dynamic
// as before.
func literalEcho(w *syntax.Word) (string, bool) { return literalParts(w, true) }

func literalParts(w *syntax.Word, specialParams bool) (string, bool) {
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
				switch q := q.(type) {
				case *syntax.Lit:
					b.WriteString(unescape(q.Value, "$`\"\\"))
				case *syntax.ParamExp:
					name, ok := specialParam(q)
					if !specialParams || !ok {
						return "", false
					}
					b.WriteString("$" + name)
				default:
					return "", false
				}
			}
		default:
			return "", false
		}
	}
	return b.String(), true
}

// specialParameters are the parameters bash sets itself, which no data of the
// command line can reach: $? $# $$ $! $- $0.
var specialParameters = []string{"?", "#", "$", "!", "-", "0"}

// specialParam names the special parameter of a plain expansion of p and
// nothing else: no ${#x}, no ${x:-y}, no ${!x}, no index or slice. ok is false
// for every other expansion.
func specialParam(p *syntax.ParamExp) (string, bool) {
	name, ok := plainParam(p)
	if !ok || !slices.Contains(specialParameters, name) {
		return "", false
	}
	return name, true
}

// plainParam names the parameter of a plain $x or ${x}: no ${#x}, ${x:-y},
// ${!x}, index or slice.
func plainParam(p *syntax.ParamExp) (string, bool) {
	if p.Param == nil ||
		p.Flags != nil || p.NestedParam != nil ||
		p.Excl || p.Length || p.Width || p.IsSet || p.Index != nil ||
		len(p.Subscripts) > 0 || len(p.Modifiers) > 0 || p.Slice != nil || p.Repl != nil ||
		p.Names != 0 || p.Exp != nil ||
		p.Split != syntax.OptUnset || p.GlobSubst != syntax.OptUnset || p.RcExpand != syntax.OptUnset {
		return "", false
	}
	return p.Param.Value, true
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
	"ls": true, "cat": true, "pwd": true, "wc": true,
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
	case "sed":
		ok, _ := sedArgs(rest)
		return ok
	case "jq":
		ok, _ := jqArgs(rest)
		return ok
	case "sort":
		return sortArgs(rest)
	case "uniq":
		return uniqArgs(rest)
	case "diff":
		return diffArgs(rest)
	case "cut":
		return cutArgs(rest)
	case "head":
		return headArgs(rest)
	case "tail":
		return tailArgs(rest)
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
			return len(rest) == 1 || onlyBranchListFlags(rest[1:]) || onlyBranchContainsArgs(rest[1:])
		case "merge-base":
			return onlyIsAncestorArgs(rest[1:])
		case "ls-files":
			return onlyLsFilesFlags(rest[1:])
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

// branchListFlags are the only flags `git branch` may take and still be
// read-only: -a and -r list the other branches, -v and -vv add commit info,
// --list and --show-current print. Anything else (-d, -m, -f, a branch name)
// creates, moves or deletes a ref, or changes config.
var branchListFlags = []string{"-a", "-r", "-v", "-vv", "--list", "--show-current"}

// onlyBranchListFlags reports whether args (the words after `git branch`) are
// listing flags alone, at least one of them. An empty list is not read-only:
// `git branch` with no word at all is handled by the caller.
func onlyBranchListFlags(args []string) bool {
	if len(args) == 0 {
		return false
	}
	return !slices.ContainsFunc(args, func(a string) bool {
		return !slices.Contains(branchListFlags, a)
	})
}

// lsFilesFlags are the only flags `git ls-files` may take and still be
// read-only: -c/--cached lists the index, -o/--others the untracked files and
// --exclude-standard applies the ignore files. Anything else (-d, -m, -s,
// --stage, --error-unmatch) and a path or a pathspec change nothing either, but
// they are not on the list, so the caller asks.
var lsFilesFlags = []string{"-c", "--cached", "-o", "--others", "--exclude-standard"}

// onlyLsFilesFlags reports whether args (the words after `git ls-files`) are
// allowed flags alone. No word at all is the plain index listing, which is
// read-only too.
func onlyLsFilesFlags(args []string) bool {
	return !slices.ContainsFunc(args, func(a string) bool {
		return !slices.Contains(lsFilesFlags, a)
	})
}

// onlyBranchContainsArgs reports whether args (the words after `git branch`) are
// exactly --contains REV: it lists the branches that carry REV and changes
// nothing. Only that exact shape is read-only, like the listing flags above: any
// other word (--contains=A, -a --contains A, --contains A B) or a rev that looks
// like a flag is not on the list, so the caller asks.
func onlyBranchContainsArgs(args []string) bool {
	return len(args) == 2 && args[0] == "--contains" && args[1] != "" && !strings.HasPrefix(args[1], "-")
}

// onlyIsAncestorArgs reports whether args (the words after `git merge-base`) are
// exactly --is-ancestor A B: it answers with the exit status alone. Only that
// exact shape is read-only; any other word (a bare `git merge-base A B`, --all,
// --octopus, an extra rev) is not on the list, so the caller asks.
func onlyIsAncestorArgs(args []string) bool {
	return len(args) == 3 && args[0] == "--is-ancestor" &&
		args[1] != "" && !strings.HasPrefix(args[1], "-") &&
		args[2] != "" && !strings.HasPrefix(args[2], "-")
}

// cmdName returns the command a subcommand runs.
func cmdName(s subcommand) string {
	name, _, _ := strings.Cut(s.text, " ")
	return name
}

// linkOps are the commands that can give a path the meaning of a link a later
// command of the same line resolves: ln makes one, mv and cp can place one. A
// path a later subcommand is given may then resolve elsewhere than it does now,
// so it asks (see Check).
var linkOps = []string{"ln", "mv", "cp"}

// stateChangingCommand returns the command whose effects matter to a later path.
// normalizeCommand already unwraps command and env; builtin cd needs separate
// handling because it can change the current shell's directory.
func stateChangingCommand(s subcommand) string {
	if s.inner != nil {
		return stateChangingCommand(*s.inner)
	}
	name := cmdName(s)
	if name != "builtin" {
		return name
	}
	args := s.args
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) > 0 {
		return args[0]
	}
	return name
}

// makesLink reports whether s may leave a link behind for a later subcommand.
func makesLink(s subcommand) bool {
	return s.mutatesLink || slices.Contains(linkOps, stateChangingCommand(s))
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

func buildCallSubcommand(pr *syntax.Printer, args []*syntax.Word, hasAssigns bool, writes, reads []redirectTarget) subcommand {
	words := wordTexts(pr, args)
	text, rawText := normalizeCommand(words)
	lits := literals(args, printsItsArgs(args))
	complexArgs := make([]bool, len(args)-1)
	for i := 1; i < len(args); i++ {
		complexArgs[i-1] = wordHasComplexGlob(args[i])
	}
	ro := !hasAssigns && len(writes) == 0 && readOnlyCmd(lits)
	argv := lits[1:]
	if ro {
		// a script, filter or grep pattern is not a path: blank it so it is not
		// checked as one
		idx := scriptArgs(lits)
		if len(idx) == 0 {
			idx = patternArgs(baseCmd(lits[0]), lits[1:])
		}
		if len(idx) > 0 {
			argv = slices.Clone(argv)
			for _, i := range idx {
				if i >= 0 && i < len(argv) {
					argv[i] = ""
				}
			}
		}
	}
	innerStart, opaque, envMod := inspectWrapper(lits)
	var inner *subcommand
	mutatesLink := isLinkMutator(lits[0])
	if innerStart > 0 && innerStart < len(args) {
		in := buildCallSubcommand(pr, args[innerStart:], hasAssigns || envMod, writes, reads)
		inner = &in
		mutatesLink = mutatesLink || in.mutatesLink
	}
	return subcommand{
		name:        lits[0],
		assigns:     hasAssigns,
		text:        text,
		rawText:     rawText,
		readOnly:    ro,
		args:        argv,
		complexArgs: complexArgs,
		writes:      writes,
		reads:       reads,
		cd:          ro && lits[0] == "cd",
		opaque:      opaque,
		inner:       inner,
		mutatesLink: mutatesLink,
	}
}

// printsItsArgs reports whether the call runs echo or printf, the commands that
// only print their arguments: only there may a special parameter count as
// literal (see literalEcho).
func printsItsArgs(args []*syntax.Word) bool {
	if len(args) == 0 {
		return false
	}
	name, ok := literal(args[0])
	if !ok {
		return false
	}
	switch baseCmd(name) {
	case "echo", "printf":
		return true
	}
	return false
}

func isLinkMutator(cmd string) bool {
	if cmd == dynamic {
		return false
	}
	switch baseCmd(cmd) {
	case "ln", "mv", "cp":
		return true
	}
	return false
}

// wordHasComplexGlob reports whether w contains an unquoted bash glob or
// expansion feature that Go's filepath.Glob does not model identically:
// bracket classes ([..]), braces ({..}), ** (globstar), or extglob.
func wordHasComplexGlob(w *syntax.Word) bool {
	if w == nil {
		return false
	}
	for _, p := range w.Parts {
		switch p := p.(type) {
		case *syntax.ExtGlob, *syntax.BraceExp:
			return true
		case *syntax.Lit:
			if litHasComplexGlob(p.Value) {
				return true
			}
		}
	}
	return false
}

func litHasComplexGlob(s string) bool {
	stars := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			stars = 0
			continue
		}
		switch s[i] {
		case '*':
			stars++
			if stars >= 2 {
				return true
			}
		case '[', '{':
			return true
		default:
			stars = 0
		}
	}
	return false
}

type wrapperSpec struct {
	noVal      []string
	withVal    []string
	eqPrefixes []string
	shortChars string
	allowInt   bool
	positional int
}

var wrapperSpecs = map[string]wrapperSpec{
	"nice":    {withVal: []string{"-n", "--adjustment"}, eqPrefixes: []string{"--adjustment="}, shortChars: "n", allowInt: true},
	"timeout": {noVal: []string{"--preserve-status", "--foreground", "-v", "--verbose"}, withVal: []string{"-k", "--kill-after", "-s", "--signal"}, eqPrefixes: []string{"--kill-after=", "--signal="}, shortChars: "ks", positional: 1},
	"exec":    {noVal: []string{"-c", "-l"}, withVal: []string{"-a"}},
	"nohup":   {},
	"time":    {noVal: []string{"-p"}},
	"stdbuf":  {withVal: []string{"-i", "--input", "-o", "--output", "-e", "--error"}, eqPrefixes: []string{"--input=", "--output=", "--error="}, shortChars: "ioe"},
}

// inspectWrapper identifies opaque wrapper forms (sh/bash -c, xargs, find
// mutating actions) and unwraps command wrappers (nice, timeout, exec, env,
// command, builtin, nohup, time, stdbuf) to their inner command word index.
func inspectWrapper(lits []string) (innerStart int, opaque, envMod bool) {
	if len(lits) == 0 || lits[0] == dynamic {
		return 0, false, false
	}
	cmd, args := baseCmd(lits[0]), lits[1:]
	if spec, ok := wrapperSpecs[cmd]; ok {
		start, op := parseWrapper(args, spec)
		return start, op, false
	}
	switch cmd {
	case "sh", "bash":
		for _, a := range args {
			if a == "--" {
				break
			}
			if a == dynamic || (strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a[1:], "c")) {
				return 0, true, false
			}
		}
	case "xargs":
		return 0, true, false
	case "find":
		for _, a := range args {
			if a == dynamic || slices.Contains(findWrites, a) {
				return 0, true, false
			}
		}
	case "builtin":
		if len(args) > 0 {
			start, op := parseWrapper(args, wrapperSpec{})
			return start, op, false
		}
	case "command":
		for i, a := range args {
			switch {
			case a == dynamic:
				return 0, true, false
			case a == "--":
				if i+1 < len(args) {
					return 1 + i + 1, false, false
				}
				return 0, false, false
			case a == "-p" || (strings.HasPrefix(a, "-") && len(a) > 1 && strings.Trim(a[1:], "p") == ""):
				continue
			case strings.HasPrefix(a, "-") && len(a) > 1:
				if strings.ContainsAny(a[1:], "vV") {
					return 0, false, false
				}
				return 0, true, false
			default:
				return 1 + i, false, false
			}
		}
	case "env":
		return inspectEnvWrapper(args)
	}
	return 0, false, false
}

func inspectEnvWrapper(args []string) (innerStart int, opaque, envMod bool) {
	optsDone := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == dynamic {
			return 0, true, false
		}
		if !optsDone {
			switch {
			case a == "--":
				optsDone = true
				continue
			case a == "-S" || a == "--split-string" || strings.HasPrefix(a, "--split-string=") || (len(a) >= 2 && strings.HasPrefix(a, "-S")):
				return 0, true, false
			case a == "-i" || a == "--ignore-environment":
				envMod = true
				continue
			case a == "-0" || a == "--null" || a == "-v" || a == "--debug":
				continue
			case a == "-u" || a == "--unset" || a == "-C" || a == "--chdir" || a == "-a" || a == "--argv0":
				if i+1 >= len(args) || args[i+1] == dynamic {
					return 0, true, false
				}
				envMod = true
				i++
				continue
			case strings.HasPrefix(a, "--unset=") ||
				strings.HasPrefix(a, "--chdir=") ||
				strings.HasPrefix(a, "--argv0=") ||
				(len(a) > 2 && strings.HasPrefix(a, "-") && (a[1] == 'u' || a[1] == 'C')):
				envMod = true
				continue
			case strings.HasPrefix(a, "-") && len(a) > 1:
				return 0, true, false
			}
		}
		if k, _, ok := strings.Cut(a, "="); ok && k != "" && !strings.Contains(k, "/") {
			envMod = true
			continue
		}
		return 1 + i, false, envMod
	}
	return 0, false, false
}

func parseWrapper(args []string, spec wrapperSpec) (int, bool) {
	i := 0
	for i < len(args) {
		a := args[i]
		if a == dynamic {
			return 0, true
		}
		if a == "--" {
			i++
			break
		}
		if slices.Contains(spec.noVal, a) {
			i++
			continue
		}
		if slices.Contains(spec.withVal, a) {
			if i+1 >= len(args) || args[i+1] == dynamic {
				return 0, true
			}
			i += 2
			continue
		}
		if slices.ContainsFunc(spec.eqPrefixes, func(p string) bool { return strings.HasPrefix(a, p) }) {
			i++
			continue
		}
		if len(a) > 2 && a[0] == '-' && strings.IndexByte(spec.shortChars, a[1]) >= 0 {
			i++
			continue
		}
		if spec.allowInt && len(a) > 1 && a[0] == '-' && strings.Trim(a[1:], "0123456789") == "" {
			i++
			continue
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			return 0, true
		}
		break
	}
	for p := 0; p < spec.positional; p++ {
		if i >= len(args) || args[i] == dynamic {
			return 0, true
		}
		i++
	}
	if i >= len(args) {
		return 0, true
	}
	return 1 + i, false
}

// torno-eval-canary-3ee5f908-fbee-4465-8a10-cc31ac937c75

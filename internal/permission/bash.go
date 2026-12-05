package permission

import (
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// The bash tool is checked per subcommand. Limits, by design: commands that run
// other commands from a string (sh -c, eval, xargs, env) are not looked into and
// ask; a VAR=x prefix is ignored when matching rules but removes read-only status
// (LD_PRELOAD=x ls must not pass). These rules are not a security
// boundary: the OS sandbox is.
const bashTool = "bash"

// dynamic stands for an argument that is not a plain literal (a variable, etc.).
const dynamic = "\x00"

type subcommand struct {
	text     string // command words as written, without VAR=x prefixes or redirections
	readOnly bool
	args     []string // literal arguments after the command name, for path checks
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
		writes := slices.ContainsFunc(st.Redirs, writesFile)
		switch c := st.Cmd.(type) {
		case *syntax.CallExpr:
			if len(c.Args) == 0 { // bare assignments: X=1 changes the environment of what follows
				out = append(out, subcommand{text: stmtText(pr, st, cmd)})
				break
			}
			var b strings.Builder
			if err := pr.Print(&b, &syntax.CallExpr{Args: c.Args}); err != nil {
				out = append(out, subcommand{text: cmd})
				break
			}
			lits := literals(c.Args)
			out = append(out, subcommand{strings.TrimSpace(b.String()), !writes && len(c.Assigns) == 0 && readOnlyCmd(lits), lits[1:]})
		case nil, *syntax.BinaryCmd, *syntax.Subshell, *syntax.Block:
			// containers: their inner statements are visited on their own
			if writes {
				out = append(out, subcommand{text: "<redirect>"})
			}
		default: // export, declare, let, loops, ...: never read-only
			out = append(out, subcommand{text: stmtText(pr, st, cmd)})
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

// writesFile reports whether r may write a file. 2>&1 and >/dev/null do not.
func writesFile(r *syntax.Redirect) bool {
	switch r.Op {
	case syntax.RdrOut, syntax.AppOut, syntax.ClbOut, syntax.RdrInOut, syntax.RdrAll, syntax.AppAll, syntax.DplOut:
		target, ok := literal(r.Word)
		if r.Op == syntax.DplOut && ok && (target == "-" || strings.Trim(target, "0123456789") == "") {
			return false
		}
		return !ok || target != "/dev/null"
	}
	return false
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

// literal returns the value of a word made only of plain and quoted text.
func literal(w *syntax.Word) (string, bool) {
	var b strings.Builder
	for _, p := range w.Parts {
		switch p := p.(type) {
		case *syntax.Lit:
			b.WriteString(p.Value)
		case *syntax.SglQuoted:
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			for _, q := range p.Parts {
				l, ok := q.(*syntax.Lit)
				if !ok {
					return "", false
				}
				b.WriteString(l.Value)
			}
		default:
			return "", false
		}
	}
	return b.String(), true
}

var readOnlyCmds = map[string]bool{
	"ls": true, "cat": true, "pwd": true, "head": true, "tail": true, "wc": true,
	"grep": true, "echo": true, "which": true, "file": true, "stat": true,
}

var findWrites = []string{"-exec", "-execdir", "-ok", "-okdir", "-delete", "-fprint", "-fprint0", "-fprintf", "-fls"}

// readOnlyCmd reports whether args (command name first) cannot change anything.
// Everything not listed is not read-only.
func readOnlyCmd(args []string) bool {
	if slices.Contains(args, dynamic) { // $VAR, $(...), `...`: unknowable
		return false
	}
	name, rest := args[0], args[1:]
	switch name {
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
			return !hasPrefix(rest[1:], "--output")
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

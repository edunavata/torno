// Package permission decides whether a tool call may run: modes plus
// allow/ask/deny rules of the form Tool(pattern).
package permission

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

// Mode sets the default behaviour for calls no rule matches.
type Mode string

const (
	ModeDefault     Mode = "default"     // prompt before edits and non-read-only calls
	ModeAcceptEdits Mode = "acceptEdits" // edit and write run without prompting
	ModePlan        Mode = "plan"        // read-only: anything else is denied
	ModeBypass      Mode = "bypass"      // everything allowed; containers only
)

// ParseMode validates a mode name; the empty string means default.
func ParseMode(s string) (Mode, error) {
	switch m := Mode(s); m {
	case "":
		return ModeDefault, nil
	case ModeDefault, ModeAcceptEdits, ModePlan, ModeBypass:
		return m, nil
	}
	return "", fmt.Errorf("unknown permission mode %q", s)
}

// Kind is the answer of a check.
type Kind int

const (
	Allow Kind = iota
	Ask
	Deny
)

func (k Kind) String() string { return [...]string{"allow", "ask", "deny"}[k] }

// Decision is the answer of Checker.Check.
type Decision struct {
	Kind   Kind
	Reason string
}

// Rules is one config layer. Entries look like "Bash(go test *)" or "Read".
type Rules struct {
	Allow, Ask, Deny []string
}

type rule struct {
	tool, pattern string // pattern "" matches every call of the tool
	src           string
}

func parseRule(s string) (rule, error) {
	s = strings.TrimSpace(s)
	name, rest, hasArgs := strings.Cut(s, "(")
	if name == "" || (hasArgs && !strings.HasSuffix(rest, ")")) {
		return rule{}, fmt.Errorf("invalid permission rule %q: want Tool or Tool(pattern)", s)
	}
	return rule{tool: name, pattern: strings.TrimSuffix(rest, ")"), src: s}, nil
}

func parseAll(list []string) ([]rule, error) {
	out := make([]rule, 0, len(list))
	for _, s := range list {
		r, err := parseRule(s)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// normalize makes the pattern of a path tool rule absolute: relative patterns
// are taken against root and "~/" against the home directory.
func (r *rule) normalize(root string) {
	if r.pattern == "" || !isPathTool(r.tool) {
		return
	}
	switch home, err := os.UserHomeDir(); {
	case r.pattern == "~" || strings.HasPrefix(r.pattern, "~/"):
		if err == nil {
			r.pattern = filepath.Join(home, r.pattern[1:])
		}
	case !filepath.IsAbs(r.pattern):
		r.pattern = filepath.Join(root, r.pattern)
	}
}

// match reports whether the rule applies to a call of tool name with key.
func (r rule) match(name, key string) bool {
	return strings.EqualFold(r.tool, name) && (r.pattern == "" || wildcard(r.pattern, key))
}

// wildcard matches s against p where "*" (or "**") matches any run of
// characters, separators and spaces included.
func wildcard(p, s string) bool {
	for strings.Contains(p, "**") {
		p = strings.ReplaceAll(p, "**", "*")
	}
	pi, si := 0, 0
	star, mark := -1, 0
	for si < len(s) {
		switch {
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, si
			pi++
		case pi < len(p) && p[pi] == s[si]:
			pi++
			si++
		case star >= 0:
			mark++
			pi, si = star+1, mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// Checker evaluates tool calls against a mode and rule layers.
type Checker struct {
	mode            Mode
	tools           *tool.Registry
	root            string // working directory, as given
	realRoot        string // root with symlinks resolved
	allow, ask, den []rule
}

// New builds a Checker for the working directory root. Rules of all layers are
// pooled, so a deny in any layer beats an allow in another. A malformed rule is
// an error.
func New(mode Mode, tools *tool.Registry, root string, layers ...Rules) (*Checker, error) {
	if _, err := ParseMode(string(mode)); err != nil {
		return nil, err
	}
	c := &Checker{mode: mode, tools: tools, root: root, realRoot: realPath(root, 0)}
	for _, l := range layers {
		for _, dst := range []struct {
			to   *[]rule
			from []string
		}{{&c.den, l.Deny}, {&c.ask, l.Ask}, {&c.allow, l.Allow}} {
			rs, err := parseAll(dst.from)
			if err != nil {
				return nil, err
			}
			for i := range rs {
				rs[i].normalize(root)
			}
			*dst.to = append(*dst.to, rs...)
		}
	}
	return c, nil
}

// Check answers Allow, Ask or Deny for call. Bash commands are split into
// subcommands and each one is decided on its own (see bash.go); the strongest
// answer wins. An unknown tool asks: the executor reports it to the model anyway.
func (c *Checker) Check(call llm.ToolCall) Decision {
	t, known := c.tools.Get(call.Name)
	if !known {
		return c.decide(call.Name, "", false)
	}
	key := t.PermissionKey(call.Input)
	if key != "" && !filepath.IsAbs(key) && isPathTool(call.Name) {
		key = filepath.Join(c.root, key)
	}
	if call.Name != bashTool {
		return c.decide(call.Name, key, t.ReadOnly())
	}
	out := Decision{Kind: Allow}
	for _, s := range subcommands(key) {
		d := c.decide(call.Name, s.text, s.readOnly)
		if s.readOnly {
			d = c.checkPaths(d, s.args)
		}
		if d.Kind > out.Kind || out.Reason == "" {
			out = d
		}
	}
	return out
}

// decide order: deny rules, plan mode, protected paths (ask, even in bypass),
// bypass, ask rules, allow rules, outside working directory (ask), then the
// mode default.
func (c *Checker) decide(name, key string, readOnly bool) Decision {
	if r, ok := first(c.den, name, key); ok {
		return Decision{Deny, "denied by rule " + r.src}
	}
	if c.mode == ModePlan && !readOnly {
		return Decision{Deny, "plan mode is read-only"}
	}
	inside, protected := c.where(name, key)
	if protected {
		return Decision{Ask, "writes to a protected path"}
	}
	if c.mode == ModeBypass {
		return Decision{Allow, "bypass mode"}
	}
	if r, ok := first(c.ask, name, key); ok {
		return Decision{Ask, "ask rule " + r.src}
	}
	if r, ok := first(c.allow, name, key); ok {
		return Decision{Allow, "allowed by rule " + r.src}
	}
	if !inside {
		return Decision{Ask, "path is outside the working directory"}
	}
	switch {
	case readOnly:
		return Decision{Allow, "read-only"}
	case c.mode == ModeAcceptEdits && (name == "edit" || name == "write"):
		return Decision{Allow, "acceptEdits mode"}
	}
	return Decision{Ask, "no rule allows this call"}
}

func first(rs []rule, name, key string) (rule, bool) {
	for _, r := range rs {
		if r.match(name, key) {
			return r, true
		}
	}
	return rule{}, false
}

var (
	pathTools      = []string{"read", "glob", "grep", "edit", "write"} // PermissionKey is a path
	writeTools     = []string{"edit", "write"}
	protectedNames = []string{".git", ".torno", ".claude"}
)

func isPathTool(name string) bool {
	return slices.ContainsFunc(pathTools, func(n string) bool { return strings.EqualFold(n, name) })
}

// checkPaths adjusts d, the decision for a read-only bash subcommand, using its
// arguments read as paths (relative ones against the working directory): a deny
// rule for read on any of them, or on where its symlinks lead, denies; a plain
// read-only allow becomes ask if that real path is outside the working directory.
// Rules and bypass mode that decided d are left alone.
func (c *Checker) checkPaths(d Decision, args []string) Decision {
	home, _ := os.UserHomeDir()
	for _, a := range args {
		switch {
		case a == "" || strings.HasPrefix(a, "-"):
			continue
		case a == "~" || strings.HasPrefix(a, "~/"):
			if home == "" {
				continue
			}
			a = filepath.Join(home, a[1:])
		case !filepath.IsAbs(a):
			a = filepath.Join(c.root, a)
		}
		real := realPath(filepath.Clean(a), 0)
		for _, p := range []string{filepath.Clean(a), real} {
			if r, ok := first(c.den, "read", p); ok {
				return Decision{Deny, "denied by rule " + r.src}
			}
		}
		if inside, _ := relTo(c.realRoot, real); !inside && d.Kind == Allow && d.Reason == "read-only" {
			d = Decision{Kind: Ask, Reason: "path is outside the working directory"}
		}
	}
	return d
}

// where reports whether a path tool's key (absolute) is inside the working
// directory and whether it is a write to a protected path. Symlinks are
// resolved first, so a link cannot smuggle a path in or out; the protected check
// looks at both the given and the resolved path. Other tools are "inside".
func (c *Checker) where(name, key string) (inside, protected bool) {
	if key == "" || !isPathTool(name) {
		return true, false
	}
	key = filepath.Clean(key)
	_, rawProtected := relTo(c.root, key)
	inside, resolvedProtected := relTo(c.realRoot, realPath(key, 0))
	write := slices.Contains(writeTools, name)
	return inside, write && (rawProtected || resolvedProtected)
}

// relTo reports whether path is inside root and whether a path segment below
// root (or, outside root, anywhere) is a protected name.
func relTo(root, path string) (inside, protected bool) {
	segs := filepath.ToSlash(path)
	rel, err := filepath.Rel(root, path)
	if inside = err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)); inside {
		segs = filepath.ToSlash(rel)
	}
	protected = slices.ContainsFunc(strings.Split(segs, "/"), func(s string) bool { return slices.Contains(protectedNames, s) })
	return inside, protected
}

const maxLinkDepth = 40

// realPath resolves symlinks in p. If p does not exist, the deepest existing
// ancestor is resolved and the missing tail appended; a dangling symlink is
// followed to where it would point.
func realPath(p string, depth int) string {
	if depth > maxLinkDepth {
		return p
	}
	tail := ""
	for cur := p; ; {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(r, tail)
		}
		if fi, err := os.Lstat(cur); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			if target, err := os.Readlink(cur); err == nil {
				if !filepath.IsAbs(target) {
					target = filepath.Join(filepath.Dir(cur), target)
				}
				return realPath(filepath.Join(target, tail), depth+1)
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		tail = filepath.Join(filepath.Base(cur), tail)
		cur = parent
	}
}

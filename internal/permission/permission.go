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
	alt           string // pattern taken against the resolved root, when it differs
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
// are taken against root (and against realRoot, kept in alt) and "~/" against
// the home directory.
func (r *rule) normalize(root, realRoot string) {
	if r.pattern == "" || !isPathTool(r.tool) {
		return
	}
	switch home, err := os.UserHomeDir(); {
	case r.pattern == "~" || strings.HasPrefix(r.pattern, "~/"):
		if err == nil {
			r.pattern = filepath.Join(home, r.pattern[1:])
		}
	case !filepath.IsAbs(r.pattern):
		if realRoot != root {
			r.alt = filepath.Join(realRoot, r.pattern)
		}
		r.pattern = filepath.Join(root, r.pattern)
	}
}

// match reports whether the rule applies to a call of tool name with key.
func (r rule) match(name, key string) bool {
	return strings.EqualFold(r.tool, name) &&
		(r.pattern == "" || wildcard(r.pattern, key) || (r.alt != "" && wildcard(r.alt, key)))
}

// wildcard matches s against p where "*" (or "**") matches any run of
// characters, separators and spaces included. Patterns ending in " *" also
// match the prefix before " *" with no trailing arguments.
func wildcard(p, s string) bool {
	for strings.Contains(p, "**") {
		p = strings.ReplaceAll(p, "**", "*")
	}
	if strings.HasSuffix(p, " *") && wildcard(strings.TrimSuffix(p, " *"), s) {
		return true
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
				rs[i].normalize(root, c.realRoot)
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
	// A relative path is checked against the root and against every directory a
	// read-only cd seen so far goes to: the scope of cd (&&, ;, subshell) is not modelled.
	bases := []string{c.root}
	for _, s := range subcommands(key) {
		d := c.decideBash(s)
		if s.readOnly {
			d = c.checkPaths(d, s.args, bases)
		}
		if d.Kind > out.Kind || out.Reason == "" {
			out = d
		}
		for _, r := range s.reads {
			if rd := c.decideRedirect("read", r, bases); rd.Kind > out.Kind || out.Reason == "" {
				out = rd
			}
		}
		for _, w := range s.writes {
			wd := c.decideRedirect("write", w, bases)
			if wd.Kind > out.Kind || out.Reason == "" {
				out = wd
			}
		}
		if s.cd {
			bases = append(bases, c.cdDirs(s.args[0], bases)...)
		}
	}
	return out
}

// cdDirs returns where `cd target` may go when run from any of bases (a glob
// target: every directory it matches).
func (c *Checker) cdDirs(target string, bases []string) []string {
	home, _ := os.UserHomeDir()
	var out []string
	for _, base := range bases {
		p, ok, _ := c.resolveArgPath(target, home, base)
		if !ok {
			continue
		}
		if hasGlob(p) {
			m, _ := filepath.Glob(filepath.Clean(p))
			out = append(out, m...)
		} else {
			out = append(out, filepath.Clean(p))
		}
	}
	return out
}

func (c *Checker) decideBash(s subcommand) Decision {
	// allow matches the full command only; deny and ask also see every suffix,
	// so wrappers (exec, timeout 5, nice -n 5, builtin command) cannot hide it.
	allowKey := s.text
	keys := []string{s.text}
	if s.rawText != "" {
		allowKey = s.rawText
		keys = append(keys, s.rawText)
	}
	return c.decideKeys(bashTool, s.readOnly, allowKey, append(keys, suffixes(s.text, s.rawText)...)...)
}

// decideRedirect decides a redirect target (name is "read" or "write") like the
// matching tool. A target with glob characters is decided as the literal path and
// as every path it may expand to (bash expands it when exactly one file matches);
// a glob that cannot be resolved inside the working directory asks.
func (c *Checker) decideRedirect(name, r string, bases []string) Decision {
	out := Decision{Kind: Allow}
	for _, base := range bases {
		if d := c.decideRedirectIn(name, r, base); d.Kind > out.Kind || out.Reason == "" {
			out = d
		}
	}
	return out
}

func (c *Checker) decideRedirectIn(name, r, base string) Decision {
	if r == dynamic {
		return c.unresolved(name, "redirect target cannot be resolved")
	}
	home, _ := os.UserHomeDir()
	t, ok, reason := c.resolveArgPath(r, home, base)
	if !ok {
		return c.unresolved(name, reason)
	}
	targets, resolved := []string{t}, true
	if hasGlob(r) { // r, not t: resolving t already folded a .. after a glob
		targets, resolved = c.globCandidates(t)
		resolved = resolved && !globEscapes(r)
	}
	out := Decision{Kind: Allow}
	for _, p := range targets {
		d := c.decide(name, p, name == "read")
		if d.Kind > out.Kind || out.Reason == "" {
			out = d
		}
	}
	if !resolved && out.Kind < Ask {
		return Decision{Ask, "glob target cannot be resolved inside the working directory"}
	}
	return out
}

// unresolved decides a target that cannot be resolved: ask, or what the mode says.
// A write target asks even in bypass: it could be a protected path.
func (c *Checker) unresolved(name, reason string) Decision {
	d := c.decide(name, "", false)
	if d.Kind < Ask && (c.mode != ModeBypass || name == "write") {
		return Decision{Ask, reason}
	}
	return d
}

// globCandidates returns the glob pattern p, the paths it matches or, when none
// match, those its glob-containing parents match. ok is false if p cannot be resolved.
func (c *Checker) globCandidates(p string) (paths []string, ok bool) {
	clean := filepath.Clean(p)
	paths = []string{clean}
	matches, err := filepath.Glob(clean)
	if err != nil {
		return paths, false
	}
	paths = append(paths, matches...)
	for cur := filepath.Dir(clean); len(matches) == 0 && hasGlob(cur); cur = filepath.Dir(cur) {
		if matches, err = filepath.Glob(cur); err != nil {
			return paths, false
		}
		paths = append(paths, matches...)
		matches = nil
	}
	return paths, true
}

// decide order (deny and ask rules see the given and the symlink-resolved path,
// allow rules only the resolved one): deny rules, plan mode, protected paths (ask, even in bypass),
// bypass, ask rules, allow rules, outside working directory (ask), then the
// mode default.
func (c *Checker) decide(name, key string, readOnly bool) Decision {
	if key == "" || !isPathTool(name) {
		return c.decideKeys(name, readOnly, key, key)
	}
	real := realPath(filepath.Clean(key), 0)
	return c.decideKeys(name, readOnly, real, key, real)
}

// decideKeys decides a call whose deny and ask rules are tried on every key
// (the first is the path for path tools) and whose allow rules on allowKey only.
func (c *Checker) decideKeys(name string, readOnly bool, allowKey string, keys ...string) Decision {
	if r, ok := first(c.den, name, keys...); ok {
		return Decision{Deny, "denied by rule " + r.src}
	}
	if c.mode == ModePlan && !readOnly {
		return Decision{Deny, "plan mode is read-only"}
	}
	inside, protected := c.where(name, keys[0])
	if protected {
		return Decision{Ask, "writes to a protected path"}
	}
	if c.mode == ModeBypass {
		return Decision{Allow, "bypass mode"}
	}
	if r, ok := first(c.ask, name, keys...); ok {
		return Decision{Ask, "ask rule " + r.src}
	}
	// allow matches only allowKey (the path-qualified form for bash when there is
	// one, so ./git does not inherit Bash(git *); the resolved path for path tools).
	if r, ok := first(c.allow, name, allowKey); ok {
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

func first(rs []rule, name string, keys ...string) (rule, bool) {
	for _, r := range rs {
		for _, k := range keys {
			if r.match(name, k) {
				return r, true
			}
		}
	}
	return rule{}, false
}

var (
	pathTools         = []string{"read", "glob", "grep", "edit", "write"} // PermissionKey is a path
	writeTools        = []string{"edit", "write"}
	protectedSegments = []string{".git", ".torno", ".claude", "AGENTS.md", "CLAUDE.md", ".envrc", ".github/workflows", ".vscode"}
)

func isPathTool(name string) bool {
	return slices.ContainsFunc(pathTools, func(n string) bool { return strings.EqualFold(n, name) })
}

// checkPaths adjusts d, the decision for a read-only bash subcommand, using its
// arguments read as paths (relative ones against the working directory): a deny
// rule for read on any of them, or on where its symlinks lead, denies; a plain
// read-only allow becomes ask if that real path is outside the working directory.
// --opt=value arguments check their value as a path. Rules and bypass mode that
// decided d are left alone.
func (c *Checker) checkPaths(d Decision, args, bases []string) Decision {
	home, _ := os.UserHomeDir()
	for _, a := range args {
		if strings.HasPrefix(a, "--") {
			_, val, ok := strings.Cut(a, "=")
			if !ok || val == "" {
				continue
			}
			a = val
		} else if a == "" || strings.HasPrefix(a, "-") {
			continue
		}
		if globEscapes(a) {
			d = askIfReadOnly(d, "glob path cannot be resolved inside the working directory")
			continue
		}
		for _, base := range bases {
			p, ok, reason := c.resolveArgPath(a, home, base)
			if !ok {
				d = askIfReadOnly(d, reason)
				continue
			}
			if hasGlob(p) {
				d = c.checkGlobPath(d, p)
			} else {
				d = c.checkResolvedPath(d, filepath.Clean(p))
			}
			if d.Kind == Deny {
				return d
			}
		}
	}
	return d
}

// resolveArgPath makes a an absolute path; a relative one is taken against base.
func (c *Checker) resolveArgPath(a, home, base string) (string, bool, string) {
	switch {
	case a == "~" || strings.HasPrefix(a, "~/"):
		if home == "" {
			return "", false, "cannot resolve home directory"
		}
		return filepath.Join(home, a[1:]), true, ""
	case isOtherTilde(a):
		return "", false, "path is outside the working directory"
	case !filepath.IsAbs(a):
		return filepath.Join(base, a), true, ""
	}
	return a, true, ""
}

func hasGlob(s string) bool {
	return strings.ContainsAny(s, "*?[")
}

func globEscapes(p string) bool {
	seenGlob := false
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		if seg == ".." && seenGlob {
			return true
		}
		if hasGlob(seg) {
			seenGlob = true
		}
	}
	return false
}

func (c *Checker) checkGlobPath(d Decision, p string) Decision {
	clean := filepath.Clean(p)
	matches, err := filepath.Glob(clean)
	if err != nil {
		d = c.checkResolvedPath(d, clean)
		if d.Kind == Deny {
			return d
		}
		return askIfReadOnly(d, "glob pattern cannot be resolved")
	}
	if len(matches) == 0 {
		if d = c.checkGlobPrefixes(d, clean); d.Kind == Deny {
			return d
		}
		return c.checkResolvedPath(d, clean)
	}
	for _, m := range matches {
		if d = c.checkResolvedPath(d, m); d.Kind == Deny {
			return d
		}
	}
	return d
}

func (c *Checker) checkGlobPrefixes(d Decision, clean string) Decision {
	for cur := filepath.Dir(clean); hasGlob(cur); {
		matches, err := filepath.Glob(cur)
		if err != nil {
			return askIfReadOnly(d, "glob pattern cannot be resolved")
		}
		for _, m := range matches {
			if d = c.checkResolvedPath(d, m); d.Kind == Deny {
				return d
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return d
}

func (c *Checker) checkResolvedPath(d Decision, p string) Decision {
	real := realPath(p, 0)
	for _, candidate := range []string{p, real} {
		if r, ok := first(c.den, "read", candidate); ok {
			return Decision{Deny, "denied by rule " + r.src}
		}
	}
	if inside, _ := relTo(c.realRoot, real); !inside {
		return askIfReadOnly(d, "path is outside the working directory")
	}
	return d
}

func askIfReadOnly(d Decision, reason string) Decision {
	if d.Kind == Allow && d.Reason == "read-only" {
		return Decision{Kind: Ask, Reason: reason}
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
// root (or, outside root, anywhere) is a protected name or segment.
func relTo(root, path string) (inside, protected bool) {
	segs := filepath.ToSlash(path)
	rel, err := filepath.Rel(root, path)
	if inside = err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)); inside {
		segs = filepath.ToSlash(rel)
	}
	padded := "/" + strings.Trim(segs, "/") + "/"
	protected = slices.ContainsFunc(protectedSegments, func(p string) bool {
		return strings.Contains(padded, "/"+p+"/")
	})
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

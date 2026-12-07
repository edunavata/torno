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
	ModeAcceptEdits Mode = "acceptEdits" // edit, write, and the file operations of bash run without prompting
	ModeBypass      Mode = "bypass"      // everything allowed; containers only

	// The profiles of the permission model v2 (D-030): plan, ask and edit. They
	// name an approval policy; the sandbox that goes with it is a separate
	// capability the caller reports to New. The old modes above still work.
	ModePlan Mode = "plan" // read-only: anything else is denied
	ModeAsk  Mode = "ask"  // the default: edits ask, read-only calls run
	ModeEdit Mode = "edit" // edits run inside the working directory
)

// ParseMode validates a profile name: plan, ask or edit. The empty string
// means ask. The old mode names (default, acceptEdits, bypass) are an error
// naming the profiles (D-033).
func ParseMode(s string) (Mode, error) {
	switch m := Mode(s); m {
	case "":
		return ModeAsk, nil
	case ModePlan, ModeAsk, ModeEdit:
		return m, nil
	}
	return "", fmt.Errorf("unknown permission mode %q: use plan, ask or edit", s)
}

// validMode reports whether mode is one New understands: the three profiles of
// the permission model v2 plus the old modes, which still run unchanged until
// T134 deletes them. ParseMode is the user-facing check and rejects those.
func validMode(mode Mode) bool {
	switch mode {
	case "", ModeDefault, ModeAcceptEdits, ModeBypass, ModePlan, ModeAsk, ModeEdit:
		return true
	}
	return false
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
	Reason string // cause of the decision, e.g. "path is outside the working directory"

	// Subcommand is the bash subcommand the Reason is about, as the rules see
	// it. Empty when the call as a whole is at fault.
	Subcommand string

	// Glob is the glob argument the Reason is about, when the pattern itself is
	// the problem. Empty unless the reason is about a glob.
	Glob string
}

// Message is the reason as it is shown to the user and sent to the model: the
// offending subcommand or glob, then the cause.
func (d Decision) Message() string {
	switch {
	case d.Glob != "":
		return fmt.Sprintf("glob %q: %s", d.Glob, d.Reason)
	case d.Subcommand != "":
		return fmt.Sprintf("subcommand %q: %s", d.Subcommand, d.Reason)
	}
	return d.Reason
}

// withSubcommand names the subcommand a reason is about, unless the reason
// already names something more precise (a glob argument).
func (d Decision) withSubcommand(text string) Decision {
	if d.Subcommand == "" && d.Glob == "" && text != "" {
		d.Subcommand = text
	}
	return d
}

// withGlob names the glob argument a reason is about, so the message points at
// the pattern instead of the whole command.
func (d Decision) withGlob(pattern string) Decision {
	if d.Subcommand == "" && d.Glob == "" {
		d.Glob = pattern
	}
	return d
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
	sandboxed       bool // bash runs in a sandbox with its network off
	tools           *tool.Registry
	root            string   // working directory, as given
	realRoot        string   // root with symlinks resolved
	readDirs        []string // --add-dir roots, absolute and symlink-free
	allow, ask, den []rule
}

// New builds a Checker for the working directory root. Rules of all layers are
// pooled, so a deny in any layer beats an allow in another. A malformed rule is
// an error. sandboxed says a bash command runs in a sandbox whose network is
// off, where the sandbox and not the parser is the boundary.
func New(mode Mode, sandboxed bool, tools *tool.Registry, root string, layers ...Rules) (*Checker, error) {
	if !validMode(mode) {
		return nil, fmt.Errorf("unknown permission mode %q", mode)
	}
	c := &Checker{mode: mode, sandboxed: sandboxed, tools: tools, root: root, realRoot: realPath(root, 0)}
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
// answer wins. Under a profile whose sandbox is the barrier (see autoBash) only
// deny and ask rules decide a subcommand. An unknown tool asks: the executor
// reports it to the model anyway.
func (c *Checker) Check(call llm.ToolCall) Decision {
	t, known := c.tools.Get(call.Name)
	if !known {
		return c.decide(call.Name, "", false)
	}
	// outline shows no content, but it does read a path, so it is decided
	// exactly as read. There is no Outline(...) rule: Read(...) governs it.
	name := call.Name
	if strings.EqualFold(name, "outline") {
		name = "read"
	}
	key := t.PermissionKey(call.Input)
	if key != "" && !filepath.IsAbs(key) && isPathTool(name) {
		key = joinRaw(c.root, key)
	}
	if call.Name != bashTool {
		return c.decide(name, key, t.ReadOnly())
	}
	if c.autoBash() {
		return c.checkBashSandboxed(key)
	}
	// A profile whose sandbox does not auto-allow the call falls back to the ask
	// profile's bash rules (today's default mode); the copy carries that mode into
	// the path checks, which ask c.mode what to do. Profile plan is left alone so
	// its read-only deny still applies.
	bc := c
	if m := c.bashMode(); m != c.mode {
		cp := *c
		cp.mode = m
		bc = &cp
	}
	out := Decision{Kind: Allow}
	// A relative path is checked against the root and against every directory a
	// read-only cd seen so far goes to: the scope of cd (&&, ;, subshell) is not modelled.
	bases := []string{bc.root}
	// afterLink: an earlier subcommand can leave a link that makes a path a later
	// one is given resolve elsewhere than it does now, so those paths ask. It also
	// reaches the path arguments of a read-only command: a symlink mv, cp or ln put
	// in place is not there at check time, so we cannot decide it.
	afterLink := false
	// afterCd: an earlier cd may have changed the shell's working directory, so a
	// later file operation asks. Direct literal cd targets also add bases below.
	afterCd := false
	for _, s := range subcommands(key) {
		d := bc.checkSubcommand(s, bases, afterLink, afterCd)
		// A write redirect names the edit where the command's own plain mode
		// default ("no rule allows this call") does not, so it replaces that
		// default when the two ask alike: `echo x > f` asks for the write.
		plain, own := modeDefault(d), false
		if d = d.withSubcommand(s.text); d.Kind > out.Kind || out.Reason == "" {
			out, own = d, true
		}
		for _, r := range s.reads {
			if rd := bc.decideRedirect("read", r, bases, afterLink).withSubcommand(s.text); rd.Kind > out.Kind || out.Reason == "" {
				out = rd
			}
		}
		for _, w := range s.writes {
			wd := bc.decideRedirect("write", w, bases, afterLink).withSubcommand(s.text)
			if wd.Kind > out.Kind || out.Reason == "" || (own && plain && wd.Kind == out.Kind) {
				out = wd
			}
		}
		if makesLink(s) {
			afterLink = true
		}
		if s.cd && !afterLink {
			bases = append(bases, bc.cdDirs(s.args[0], bases)...)
		}
		if stateChangingCommand(s) == "cd" {
			afterCd = true
		}
	}
	return out
}

// autoBash reports whether a bash call runs without asking because the sandbox
// is the barrier: the sandbox is on with its network off and the profile is plan
// or edit. The parser only matches deny and ask rules then.
func (c *Checker) autoBash() bool {
	return c.sandboxed && (c.mode == ModePlan || c.mode == ModeEdit)
}

// bashMode is the mode that decides a bash call the sandbox does not
// auto-allow: the ask profile's rules, which are today's default mode. Profile
// plan keeps its own mode so its read-only deny still applies.
func (c *Checker) bashMode() Mode {
	switch c.mode {
	case ModeAsk, ModeEdit:
		return ModeDefault
	}
	return c.mode
}

// checkBashSandboxed decides a bash command under a profile whose sandbox is the
// barrier: every subcommand is allowed unless a deny or an ask rule matches it,
// and the strongest answer wins. The read-only list, the path and redirect
// checks and the plan read-only rule do not apply: the sandbox, not the parser,
// bounds what the command can do.
func (c *Checker) checkBashSandboxed(key string) Decision {
	out := Decision{}
	for _, s := range subcommands(key) {
		if d := c.decideBashSandboxed(s); d.Kind > out.Kind {
			out = d
		}
	}
	if out.Reason == "" {
		return Decision{Kind: Allow, Reason: reasonSandbox}
	}
	return out
}

// decideBashSandboxed decides one subcommand when the sandbox is the barrier:
// the deny and ask rules see the same keys as anywhere else, and nothing else
// can change the answer.
func (c *Checker) decideBashSandboxed(s subcommand) Decision {
	_, keys := bashRuleKeys(s)
	if r, ok := first(c.den, bashTool, keys...); ok {
		return Decision{Kind: Deny, Reason: "denied by rule " + r.src}.withSubcommand(s.text)
	}
	if r, ok := first(c.ask, bashTool, keys...); ok {
		return Decision{Kind: Ask, Reason: "ask rule " + r.src}.withSubcommand(s.text)
	}
	return Decision{Kind: Allow, Reason: reasonSandbox}
}

func (c *Checker) checkSubcommand(s subcommand, bases []string, afterLink, afterCd bool) Decision {
	d := c.decideBash(s)
	if s.readOnly {
		d = c.checkPaths(d, s.args, s.complexArgs, bases, afterLink)
	}
	if op, ok := fileOp(s); ok {
		d = c.checkFileOp(d, s, op, bases, afterLink, afterCd)
	}
	if d.Kind == Deny {
		return d.withSubcommand(s.text)
	}
	d = c.gitGoAddDir(d, s, bases)
	// Commands that follow symlinks can read a file the check never saw when
	// they touch an --add-dir. Bypass stays as it is: a container opt-in.
	if c.mode != ModeBypass && s.readOnly && d.Kind == Allow &&
		c.touchesAddDir(s, bases) && followsSymlinks(s) {
		d = Decision{Kind: Ask, Reason: reasonFollow}
	}
	if s.opaque && d.Kind == Allow && c.mode != ModeBypass {
		d = Decision{Kind: Ask, Reason: "command cannot be checked statically"}
	}
	if s.inner != nil && c.mode != ModeBypass {
		innerD := c.checkSubcommand(*s.inner, bases, afterLink, afterCd)
		if innerD.Kind == Deny || (d.Kind == Allow && innerD.Kind != Allow) {
			d = innerD
		}
	}
	return d.withSubcommand(s.text)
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
			m, _ := filepath.Glob(p)
			out = append(out, m...)
		} else {
			out = append(out, realPath(p, 0))
		}
	}
	return out
}

func (c *Checker) decideBash(s subcommand) Decision {
	allowKey, keys := bashRuleKeys(s)
	return c.decideKeys(bashTool, s.readOnly, allowKey, keys...)
}

// bashRuleKeys returns the key an allow rule must match (the full command, or
// its path-qualified form) and the keys deny and ask rules see: the command and
// every word suffix of it, so wrappers (exec, timeout 5, nice -n 5, builtin
// command) cannot hide the real command.
func bashRuleKeys(s subcommand) (allowKey string, keys []string) {
	allowKey = s.text
	keys = []string{s.text}
	if s.rawText != "" {
		allowKey = s.rawText
		keys = append(keys, s.rawText)
	}
	return allowKey, append(keys, suffixes(s.text, s.rawText)...)
}

// decideRedirect decides a redirect target (name is "read" or "write") like the
// matching tool.
func (c *Checker) decideRedirect(name string, r redirectTarget, bases []string, afterLink bool) Decision {
	return c.decideTarget(name, r, bases, false, afterLink)
}

// decideFileArg decides one path argument of a bash file operation: like the
// target of a write, but a glob matching nothing asks too, because the shell
// decides at run time whether it removes the pattern itself or the files.
func (c *Checker) decideFileArg(r string, bases []string) Decision {
	return c.decideTarget("write", redirectTarget{path: r}, bases, true, false)
}

// decideFileArgWithBashAllow lets an explicit Bash allow replace only the
// default-mode ask for an otherwise plain in-root write path. Path rules,
// protected paths, and the working-directory boundary still take precedence.
func (c *Checker) decideFileArgWithBashAllow(r string, bases []string, explicitBashAllow bool) Decision {
	if !explicitBashAllow || !plainPath(r) {
		return c.decideFileArg(r, bases)
	}
	out := Decision{Kind: Allow}
	for _, base := range bases {
		d := c.decideTargetIn("write", redirectTarget{path: r}, base, true, false)
		if modeDefault(d) {
			d = Decision{Kind: Allow, Reason: "explicit Bash allow"}
		}
		out = stronger(out, d)
	}
	return out
}

// checkFileOp folds the decision for a bash file operation into d: the command
// writes every path it is given, so those paths decide it, and the mode default
// of the bash command itself does not apply to them (rm in acceptEdits is
// allowed like the write it is).
//
// The automatic allowance is deliberately narrow. It is only granted to a
// plain operation (see plainFileOp): a bare command word, plain literal paths,
// no recursive or dereferencing flag, and no earlier command of the line that
// may have changed what a path means (ln, mv, cp, cd). An explicit Bash allow
// keeps its normal effect. In either case, paths are still decided first, so a
// protected path or one outside the working directory keeps its own reason,
// and a deny rule still wins. Bypass mode is not narrowed: it is not a security
// decision, only a container opt-in.
func (c *Checker) checkFileOp(d Decision, s subcommand, op string, bases []string, afterLink, afterCd bool) Decision {
	implicitBashDecision := d.Reason == reasonNoRule
	explicitBashAllow := c.mode == ModeDefault && d.Kind == Allow && strings.HasPrefix(d.Reason, "allowed by rule ")
	if implicitBashDecision {
		d = Decision{} // the mode default of the command does not apply to its paths
	}
	fd := c.decideFileOp(op, s.args, bases, explicitBashAllow)
	if afterLink {
		fd = stronger(fd, Decision{Kind: Ask, Reason: reasonLink})
	}
	if afterCd {
		fd = stronger(fd, Decision{Kind: Ask, Reason: reasonCd})
	}
	if c.mode != ModeBypass && implicitBashDecision {
		if ok, why := plainFileOp(op, s); !ok {
			fd = stronger(fd, Decision{Kind: Ask, Reason: why})
		}
	}
	return stronger(d, fd)
}

// decideFileOp decides the path arguments of a file operation run by bash (rm,
// mv, cp, mkdir, touch): each one is decided like the path of a write tool and
// the strongest answer wins, so a command touching one path outside the working
// directory, a protected path or an unresolvable one asks. mv and cp are decided
// on their source and their destination, and on where each source lands when the
// destination is an existing directory. rm with no path asks, and so does rm of
// the working directory itself: recursing there would remove everything the run
// owns.
func (c *Checker) decideFileOp(op string, args, bases []string, explicitBashAllow bool) Decision {
	paths := fileOpPaths(op, args)
	if len(paths) == 0 {
		return Decision{Kind: Ask, Reason: op + " without a path argument"}
	}
	out := Decision{Kind: Allow}
	for _, a := range paths {
		if op == "rm" && c.namesRoot(a, bases) {
			return Decision{Kind: Ask, Reason: "rm of the working directory"}
		}
		out = stronger(out, c.decideFileArgWithBashAllow(a, bases, explicitBashAllow))
	}
	if op == "mv" || op == "cp" {
		if srcs, dst, ok := fileOpSources(op, args); ok {
			out = stronger(out, c.decideLanding(srcs, dst, bases, explicitBashAllow))
		}
	}
	return out
}

// decideLanding decides where each source of mv or cp lands when the destination
// names an existing directory: dst/basename(src), the path the command actually
// writes. A link at that path (or at dst) is resolved like any other path, so
// copying into a directory is not a way around the checks.
func (c *Checker) decideLanding(srcs []string, dst string, bases []string, explicitBashAllow bool) Decision {
	home, _ := os.UserHomeDir()
	out := Decision{Kind: Allow}
	for _, base := range bases {
		dir, ok, _ := c.resolveArgPath(dst, home, base)
		if !ok {
			continue
		}
		if fi, err := os.Stat(realPath(dir, 0)); err != nil || !fi.IsDir() {
			continue
		}
		for _, src := range srcs {
			if src == dynamic || hasGlob(src) {
				continue // the name it lands under is decided by the shell
			}
			out = stronger(out, c.decideFileArgWithBashAllow(joinRaw(dir, filepath.Base(src)), bases, explicitBashAllow))
		}
	}
	return out
}

// namesRoot reports whether a path argument of rm names the working directory
// itself when run from any of bases.
func (c *Checker) namesRoot(a string, bases []string) bool {
	if a == dynamic || hasGlob(a) {
		return false
	}
	home, _ := os.UserHomeDir()
	for _, base := range bases {
		p, ok, _ := c.resolveArgPath(a, home, base)
		if !ok {
			continue
		}
		if realPath(p, 0) == c.realRoot || filepath.Clean(p) == c.root || filepath.Clean(p) == c.realRoot {
			return true
		}
	}
	return false
}

// decideTarget decides r as the path tool name when it is run from any of bases.
// A target with glob characters is decided as the literal path and as every path
// it may expand to (bash expands it when exactly one file matches); a glob that
// cannot be resolved inside the working directory asks. With globMustMatch a glob
// matching nothing asks as well.
func (c *Checker) decideTarget(name string, r redirectTarget, bases []string, globMustMatch, afterLink bool) Decision {
	out := Decision{Kind: Allow}
	for _, base := range bases {
		if d := c.decideTargetIn(name, r, base, globMustMatch, afterLink); d.Kind > out.Kind || out.Reason == "" {
			out = d
		}
	}
	return out
}

func (c *Checker) decideTargetIn(name string, r redirectTarget, base string, globMustMatch, afterLink bool) Decision {
	if r.path == dynamic {
		return c.unresolved(name, "target cannot be resolved")
	}
	home, _ := os.UserHomeDir()
	t, ok, reason := c.resolveArgPath(r.path, home, base)
	if !ok {
		return c.unresolved(name, reason)
	}
	targets, resolved := []string{t}, true
	if hasGlob(r.path) { // r.path, not t: check unresolved .. and globs on the raw arg
		targets, resolved = c.globCandidates(t)
		resolved = resolved && !globEscapes(r.path) && (!globMustMatch || len(targets) > 1)
	}
	out := Decision{Kind: Allow}
	for _, p := range targets {
		d := c.decide(name, p, name == "read")
		if d.Kind > out.Kind || out.Reason == "" {
			out = d
		}
	}
	if out.Kind == Deny {
		return out
	}
	switch {
	case !resolved && out.Kind < Ask:
		return Decision{Kind: Ask, Reason: "glob target cannot be resolved inside the working directory"}.withGlob(r.path)
	case afterLink && out.Kind < Ask && (c.mode != ModeBypass || name == "write"):
		return Decision{Kind: Ask, Reason: reasonLink}
	case hasDotDot(r.path) && out.Kind < Ask:
		return Decision{Kind: Ask, Reason: "target contains '..'"}
	case r.complexGlob && out.Kind < Ask:
		return Decision{Kind: Ask, Reason: "complex glob in target"}.withGlob(r.path)
	}
	return out
}

// stronger returns the stronger of two decisions for the same call.
func stronger(a, b Decision) Decision {
	if b.Kind > a.Kind || a.Reason == "" {
		return b
	}
	return a
}

// unresolved decides a target that cannot be resolved: ask, or what the mode says.
// A write target asks even in bypass: it could be a protected path.
func (c *Checker) unresolved(name, reason string) Decision {
	d := c.decide(name, "", false)
	if d.Kind < Ask && (c.mode != ModeBypass || name == "write") {
		return Decision{Kind: Ask, Reason: reason}
	}
	return d
}

// globCandidates returns the glob pattern p, the paths it matches or, when none
// match, those its glob-containing parents match. ok is false if p cannot be resolved.
func (c *Checker) globCandidates(p string) (paths []string, ok bool) {
	paths = []string{p}
	matches, err := filepath.Glob(p)
	if err != nil {
		return paths, false
	}
	paths = append(paths, matches...)
	for cur := parentRaw(p); len(matches) == 0 && hasGlob(cur); {
		if matches, err = filepath.Glob(cur); err != nil {
			return paths, false
		}
		paths = append(paths, matches...)
		matches = nil
		next := parentRaw(cur)
		if next == cur {
			break
		}
		cur = next
	}
	return paths, true
}

// decide order (deny and ask rules see the given and the symlink-resolved path,
// allow rules only the resolved one): deny rules, the plan profile, protected paths (ask, even in
// bypass), bypass, ask rules, allow rules, outside working directory (ask), then
// the mode default.
func (c *Checker) decide(name, key string, readOnly bool) Decision {
	if key == "" || !isPathTool(name) {
		return c.decideKeys(name, readOnly, key, key)
	}
	real := realPath(key, 0)
	return c.decideKeys(name, readOnly, real, key, real)
}

// decideKeys decides a call whose deny and ask rules are tried on every key
// (the first is the path for path tools) and whose allow rules on allowKey only.
func (c *Checker) decideKeys(name string, readOnly bool, allowKey string, keys ...string) Decision {
	if r, ok := first(c.den, name, keys...); ok {
		return Decision{Kind: Deny, Reason: "denied by rule " + r.src}
	}
	if c.mode == ModePlan && !readOnly {
		return Decision{Kind: Deny, Reason: reasonPlan}
	}
	inside, protected := c.where(name, keys[0])
	if protected {
		return Decision{Kind: Ask, Reason: fmt.Sprintf("protected path (%s): only a human can change it; allow rules do not apply", keys[0])}
	}
	if c.mode == ModeBypass {
		return Decision{Kind: Allow, Reason: "bypass mode"}
	}
	if r, ok := first(c.ask, name, keys...); ok {
		return Decision{Kind: Ask, Reason: "ask rule " + r.src}
	}
	// allow matches only allowKey (the path-qualified form for bash when there is
	// one, so ./git does not inherit Bash(git *); the resolved path for path tools).
	if r, ok := first(c.allow, name, allowKey); ok {
		return Decision{Kind: Allow, Reason: "allowed by rule " + r.src}
	}
	if !inside {
		return c.outside(name, readOnly, keys[0])
	}
	switch {
	case readOnly:
		return Decision{Kind: Allow, Reason: "read-only"}
	case c.mode == ModeAcceptEdits && (name == "edit" || name == "write"):
		return Decision{Kind: Allow, Reason: "acceptEdits mode"}
	case c.mode == ModeEdit && (name == "edit" || name == "write"):
		return Decision{Kind: Allow, Reason: reasonEditProfile}
	case slices.Contains(writeTools, name):
		return Decision{Kind: Ask, Reason: reasonNoEdits}
	}
	return Decision{Kind: Ask, Reason: reasonNoRule}
}

// modeDefault reports whether d is the plain mode default of a call no rule
// matches: the ask a mode or an explicit allow rule may still replace. A write
// target asks with reasonNoEdits instead of reasonNoRule, so both count.
func modeDefault(d Decision) bool {
	return d.Kind == Ask && (d.Reason == reasonNoRule || d.Reason == reasonNoEdits)
}

// reasonNoRule is the mode default of a call no rule matches.
const reasonNoRule = "no rule allows this call"

// reasonPlan is the answer of the plan profile to a call that is not read-only:
// the profile is read-only, so the call is denied.
const reasonPlan = "plan profile is read-only"

// reasonEditProfile is why the edit profile allows an edit or a write inside the
// working directory.
const reasonEditProfile = "edit profile allows edits in the working directory"

// reasonSandbox is why a bash command runs without asking in a profile whose
// sandbox is the barrier.
const reasonSandbox = "bash runs in the sandbox"

// reasonNoEdits is the mode default of a write (the edit and write tools, or
// the target of a bash write redirect): the mode forbids the edit, so the same
// write retried through bash fails the same way and only the user can lift it
// (a rule, or another mode).
const reasonNoEdits = "edits are not allowed in this permission mode; do not retry through bash, ask the user"

// reasonLink is why a file operation, or the path arguments of a read-only
// command, ask after an earlier subcommand that can leave a link behind (ln,
// mv, cp): a link put in place now is not visible at check time.
const reasonLink = "a path may be a link made earlier in the command"

// reasonCd is why a file operation asks after a read-only cd earlier in the
// line: relative paths mean another directory from there on.
const reasonCd = "a directory changed earlier in the command; run the file operation on its own with a path relative to the working directory instead of using cd"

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
func (c *Checker) checkPaths(d Decision, args []string, complexArgs []bool, bases []string, afterLink bool) Decision {
	home, _ := os.UserHomeDir()
	for i, a := range args {
		complex := i < len(complexArgs) && complexArgs[i]
		if strings.HasPrefix(a, "--") {
			_, val, ok := strings.Cut(a, "=")
			if !ok || val == "" {
				continue
			}
			a = val
		} else if a == "" || strings.HasPrefix(a, "-") {
			continue
		}
		for _, base := range bases {
			p, ok, reason := c.resolveArgPath(a, home, base)
			if !ok {
				d = askIfReadOnly(d, reason)
				continue
			}
			if hasGlob(p) {
				d = c.checkGlobPath(d, p, a)
			} else {
				d = c.checkResolvedPath(d, p)
			}
			if d.Kind == Deny {
				return d
			}
		}
		switch {
		case afterLink:
			d = askIfReadOnly(d, reasonLink)
		case hasDotDot(a):
			d = askIfReadOnly(d, "path contains '..'")
		case globEscapes(a):
			d = askIfReadOnly(d, "glob path cannot be resolved inside the working directory").withGlob(a)
		case complex:
			d = askIfReadOnly(d, "complex glob in path argument").withGlob(a)
		}
	}
	return d
}

// resolveArgPath makes a an absolute path; a relative one is taken against base
// without cleaning '..' segments so symlinks are resolved first.
func (c *Checker) resolveArgPath(a, home, base string) (string, bool, string) {
	switch {
	case a == "~":
		if home == "" {
			return "", false, "cannot resolve home directory"
		}
		return home, true, ""
	case strings.HasPrefix(a, "~/"):
		if home == "" {
			return "", false, "cannot resolve home directory"
		}
		return joinRaw(home, a[2:]), true, ""
	case isOtherTilde(a):
		return "", false, "path is outside the working directory"
	case !filepath.IsAbs(a):
		return joinRaw(base, a), true, ""
	}
	return a, true, ""
}

func joinRaw(base, rel string) string {
	if base == "" {
		return rel
	}
	if rel == "" {
		return base
	}
	if strings.HasSuffix(base, "/") || strings.HasSuffix(base, string(filepath.Separator)) {
		return base + rel
	}
	return base + string(filepath.Separator) + rel
}

func hasDotDot(p string) bool {
	return slices.Contains(strings.Split(filepath.ToSlash(p), "/"), "..")
}

func parentRaw(p string) string {
	vol := filepath.VolumeName(p)
	rest := strings.TrimRight(p[len(vol):], `/\`)
	i := strings.LastIndexAny(rest, `/\`)
	if i < 0 {
		return p
	}
	if i == 0 {
		return vol + rest[:1]
	}
	return vol + rest[:i]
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

// checkGlobPath decides the glob pattern p, which the command was given as arg,
// so a reason about the pattern names it.
func (c *Checker) checkGlobPath(d Decision, p, arg string) Decision {
	matches, err := filepath.Glob(p)
	if err != nil {
		d = c.checkResolvedPath(d, p)
		if d.Kind == Deny {
			return d
		}
		return askIfReadOnly(d, "glob pattern cannot be resolved").withGlob(arg)
	}
	if len(matches) == 0 {
		if d = c.checkGlobPrefixes(d, p, arg); d.Kind == Deny {
			return d
		}
		return c.checkResolvedPath(d, p)
	}
	for _, m := range matches {
		if d = c.checkResolvedPath(d, m); d.Kind == Deny {
			return d
		}
	}
	return d
}

func (c *Checker) checkGlobPrefixes(d Decision, p, arg string) Decision {
	for cur := parentRaw(p); hasGlob(cur); {
		matches, err := filepath.Glob(cur)
		if err != nil {
			return askIfReadOnly(d, "glob pattern cannot be resolved").withGlob(arg)
		}
		for _, m := range matches {
			if d = c.checkResolvedPath(d, m); d.Kind == Deny {
				return d
			}
		}
		parent := parentRaw(cur)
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
			return Decision{Kind: Deny, Reason: "denied by rule " + r.src}
		}
	}
	if inside, _ := relTo(c.realRoot, real); !inside {
		if dir, ok := c.readDirFor(real); ok {
			if protectedBelow(dir, real) {
				return askIfReadOnly(d, reasonProtectedAddDir)
			}
			return addDirReadOnly(d, dir)
		}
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
	_, rawProtected := relTo(c.root, filepath.Clean(key))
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

// realPath resolves symlinks in p segment-by-segment without folding '..'
// beforehand, so '..' after a symlink resolves from the link's target.
func realPath(p string, _ int) string {
	cur, segs := splitPath(p)
	links := 0
	for len(segs) > 0 {
		seg := segs[0]
		segs = segs[1:]
		switch seg {
		case "", ".":
			continue
		case "..":
			if cur == "" {
				cur = ".."
			} else if cur == ".." || strings.HasSuffix(cur, string(filepath.Separator)+"..") {
				cur = cur + string(filepath.Separator) + ".."
			} else if parent := filepath.Dir(cur); parent != cur {
				cur = parent
			}
			continue
		}
		next := seg
		if cur != "" {
			next = joinRaw(cur, seg)
		}
		if fi, err := os.Lstat(next); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			if target, err := os.Readlink(next); err == nil {
				links++
				if links > maxLinkDepth {
					return filepath.Clean(joinRaw(next, strings.Join(segs, string(filepath.Separator))))
				}
				tRoot, tSegs := splitPath(target)
				if tRoot != "" {
					cur = tRoot
				}
				segs = append(tSegs, segs...)
				continue
			}
		}
		cur = next
	}
	if cur == "" {
		return "."
	}
	return filepath.Clean(cur)
}

func splitPath(p string) (root string, segs []string) {
	vol := filepath.VolumeName(p)
	rest := p[len(vol):]
	if len(rest) > 0 && (rest[0] == '/' || rest[0] == filepath.Separator) {
		root = vol + string(filepath.Separator)
		rest = rest[1:]
	} else {
		root = vol
	}
	segs = strings.FieldsFunc(rest, func(r rune) bool {
		return r == '/' || r == filepath.Separator
	})
	return root, segs
}

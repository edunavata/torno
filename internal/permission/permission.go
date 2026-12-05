// Package permission decides whether a tool call may run: modes plus
// allow/ask/deny rules of the form Tool(pattern).
package permission

import (
	"fmt"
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
	allow, ask, den []rule
}

// New builds a Checker. Rules of all layers are pooled, so a deny in any layer
// beats an allow in another. A malformed rule is an error.
func New(mode Mode, tools *tool.Registry, layers ...Rules) (*Checker, error) {
	if _, err := ParseMode(string(mode)); err != nil {
		return nil, err
	}
	c := &Checker{mode: mode, tools: tools}
	for _, l := range layers {
		for _, dst := range []struct {
			to   *[]rule
			from []string
		}{{&c.den, l.Deny}, {&c.ask, l.Ask}, {&c.allow, l.Allow}} {
			rs, err := parseAll(dst.from)
			if err != nil {
				return nil, err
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
	if call.Name != bashTool {
		return c.decide(call.Name, key, t.ReadOnly())
	}
	out := Decision{Kind: Allow}
	for _, s := range subcommands(key) {
		if d := c.decide(call.Name, s.text, s.readOnly); d.Kind > out.Kind || out.Reason == "" {
			out = d
		}
	}
	return out
}

// decide order: deny rules, plan mode, bypass, ask rules, allow rules, then
// the mode default.
func (c *Checker) decide(name, key string, readOnly bool) Decision {
	if r, ok := first(c.den, name, key); ok {
		return Decision{Deny, "denied by rule " + r.src}
	}
	switch {
	case c.mode == ModePlan && !readOnly:
		return Decision{Deny, "plan mode is read-only"}
	case c.mode == ModeBypass:
		return Decision{Allow, "bypass mode"}
	}
	if r, ok := first(c.ask, name, key); ok {
		return Decision{Ask, "ask rule " + r.src}
	}
	if r, ok := first(c.allow, name, key); ok {
		return Decision{Allow, "allowed by rule " + r.src}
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

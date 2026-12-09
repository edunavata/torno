package permission

import (
	"fmt"
	"strings"
)

// PathDenies are the deny rules of a config that name paths, split by what they
// forbid, for the bash sandbox: it enforces them on the files themselves, since
// a command can read or write without any path the parser could see. Read rules
// are the Read ones; Write rules are the Edit and Write ones. Grep, Glob and
// Bash rules are not here: a mount cannot tell which tool opens a file.
type PathDenies struct {
	read, write []rule
}

// NewPathDenies parses the deny rules of a config. Relative patterns are taken
// against root, the working directory as given, and against realRoot, the same
// with symlinks resolved, as New does. A rule that is not a Read, Edit or Write
// one is ignored, and a malformed one is an error.
func NewPathDenies(root, realRoot string, deny []string) (*PathDenies, error) {
	d := &PathDenies{}
	rs, err := parseAll(deny)
	if err != nil {
		return nil, fmt.Errorf("deny rules: %w", err)
	}
	for _, r := range rs {
		switch {
		case strings.EqualFold(r.tool, "read"):
			r.normalize(root, realRoot)
			d.read = append(d.read, r)
		case strings.EqualFold(r.tool, "edit"), strings.EqualFold(r.tool, "write"):
			r.normalize(root, realRoot)
			d.write = append(d.write, r)
		}
	}
	return d, nil
}

// HasRead reports whether there is any Read rule.
func (d *PathDenies) HasRead() bool { return d != nil && len(d.read) > 0 }

// Read reports whether a Read deny rule matches the absolute path p.
func (d *PathDenies) Read(p string) bool { return d != nil && anyMatch(d.read, p) }

// Write reports whether an Edit or Write deny rule matches the absolute path p.
func (d *PathDenies) Write(p string) bool { return d != nil && anyMatch(d.write, p) }

// ReadWhole reports whether a Read rule matches every path below the directory
// dir: its pattern ends in a wildcard that absorbs any name. A sentinel child
// that no pattern can spell stands for all of them.
func (d *PathDenies) ReadWhole(dir string) bool { return d != nil && anyMatch(d.read, dir+"/\x00") }

// WriteWhole is ReadWhole for the Edit and Write rules.
func (d *PathDenies) WriteWhole(dir string) bool { return d != nil && anyMatch(d.write, dir+"/\x00") }

// ReadBelow reports whether a Read rule may match something below the
// directory dir: the literal start of its pattern, up to the first wildcard,
// leads into dir or can be absorbed by a wildcard from dir on.
func (d *PathDenies) ReadBelow(dir string) bool {
	if d == nil {
		return false
	}
	for _, r := range d.read {
		if r.mayMatchBelow(dir) {
			return true
		}
	}
	return false
}

func anyMatch(rs []rule, p string) bool {
	for _, r := range rs {
		if r.matchPath(p) {
			return true
		}
	}
	return false
}

// matchPath reports whether the pattern of the rule matches the path key. A
// rule with no pattern matches every path.
func (r rule) matchPath(key string) bool {
	return r.pattern == "" || wildcard(r.pattern, key) || (r.alt != "" && wildcard(r.alt, key))
}

// mayMatchBelow is the cheap test behind ReadBelow.
func (r rule) mayMatchBelow(dir string) bool {
	if r.pattern == "" {
		return true
	}
	below := dir + "/"
	for _, p := range []string{r.pattern, r.alt} {
		if p == "" {
			continue
		}
		lit, _, star := strings.Cut(p, "*")
		if strings.HasPrefix(lit, below) || star && strings.HasPrefix(below, lit) {
			return true
		}
	}
	return false
}

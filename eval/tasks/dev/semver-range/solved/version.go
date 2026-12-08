// Package semver parses semantic versions and version ranges.
package semver

import (
	"fmt"
	"strconv"
	"strings"
)

// Version is a semantic version, as defined by SemVer 2.0.0.
type Version struct {
	// Major, Minor and Patch are the numeric components.
	Major, Minor, Patch uint64

	// Pre holds the pre-release identifiers, in order, or nil when the
	// version has none.
	Pre []string

	// Build holds the build metadata identifiers, in order, or nil. They
	// take no part in precedence.
	Build []string
}

// Parse parses a version string of the form
// MAJOR.MINOR.PATCH[-PRE][+BUILD].
func Parse(s string) (Version, error) {
	rest := s
	var v Version
	if i := strings.IndexByte(rest, '+'); i >= 0 {
		build, err := parseIdentifiers(rest[i+1:], true)
		if err != nil {
			return Version{}, fmt.Errorf("semver: bad version %q: %w", s, err)
		}
		v.Build = build
		rest = rest[:i]
	}
	if i := strings.IndexByte(rest, '-'); i >= 0 {
		pre, err := parseIdentifiers(rest[i+1:], false)
		if err != nil {
			return Version{}, fmt.Errorf("semver: bad version %q: %w", s, err)
		}
		v.Pre = pre
		rest = rest[:i]
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 3 {
		return Version{}, fmt.Errorf("semver: %q is not MAJOR.MINOR.PATCH", s)
	}
	fields := []*uint64{&v.Major, &v.Minor, &v.Patch}
	for i, part := range parts {
		n, err := parseNumber(part)
		if err != nil {
			return Version{}, fmt.Errorf("semver: bad version %q: %w", s, err)
		}
		*fields[i] = n
	}
	return v, nil
}

// String returns the canonical form of v.
func (v Version) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d.%d.%d", v.Major, v.Minor, v.Patch)
	if len(v.Pre) > 0 {
		b.WriteByte('-')
		b.WriteString(strings.Join(v.Pre, "."))
	}
	if len(v.Build) > 0 {
		b.WriteByte('+')
		b.WriteString(strings.Join(v.Build, "."))
	}
	return b.String()
}

// parseNumber parses one numeric component: digits only, no leading zero, and
// a value that fits in a uint64.
func parseNumber(s string) (uint64, error) {
	if s == "" {
		return 0, fmt.Errorf("empty numeric component")
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, fmt.Errorf("leading zero in numeric component %q", s)
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("bad numeric component %q", s)
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("numeric component %q is out of range", s)
	}
	return n, nil
}

// parseIdentifiers splits a dot-separated identifier list. The identifiers
// consist of ASCII letters, digits and hyphens, and none of them is empty. A
// numeric identifier may not have a leading zero, unless allowLeadingZeros is
// set, which is the case for build metadata.
func parseIdentifiers(s string, allowLeadingZeros bool) ([]string, error) {
	ids := strings.Split(s, ".")
	for _, id := range ids {
		if id == "" {
			return nil, fmt.Errorf("empty identifier")
		}
		numeric := true
		for i := 0; i < len(id); i++ {
			c := id[i]
			switch {
			case c >= '0' && c <= '9':
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '-':
				numeric = false
			default:
				return nil, fmt.Errorf("bad identifier %q", id)
			}
		}
		if numeric && !allowLeadingZeros && len(id) > 1 && id[0] == '0' {
			return nil, fmt.Errorf("leading zero in numeric identifier %q", id)
		}
	}
	return ids, nil
}

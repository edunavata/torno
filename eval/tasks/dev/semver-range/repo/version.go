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

// Parse parses a version string of the form MAJOR.MINOR.PATCH.
func Parse(s string) (Version, error) {
	// TODO(T211): a pre-release and build metadata are not parsed yet.
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return Version{}, fmt.Errorf("semver: %q is not MAJOR.MINOR.PATCH", s)
	}
	var v Version
	fields := []*uint64{&v.Major, &v.Minor, &v.Patch}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return Version{}, fmt.Errorf("semver: bad component %q in %q", part, s)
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

package route

import (
	"errors"
	"fmt"
	"strings"
)

// segKind tells one pattern segment apart from another.
type segKind int

const (
	// segStatic is a literal segment, matched byte by byte.
	segStatic segKind = iota

	// segParam is a ":name" segment, matched by one non-empty segment.
	segParam

	// segWildcard is a "*name" segment, matched by the rest of the path.
	segWildcard
)

// segment is one segment of a pattern.
type segment struct {
	kind segKind
	text string // the literal text, or the name of the capture
}

// parsePattern splits pattern into its segments and reports an invalid one.
func parsePattern(pattern string) ([]segment, error) {
	if pattern == "" {
		return nil, errors.New("route: empty pattern")
	}
	if !strings.HasPrefix(pattern, "/") {
		return nil, fmt.Errorf("route: pattern %q does not start with /", pattern)
	}
	if pattern == "/" {
		return nil, nil
	}
	parts := strings.Split(pattern[1:], "/")
	segs := make([]segment, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for i, part := range parts {
		if part == "" {
			// A trailing slash is the empty last segment of the pattern,
			// which matches the trailing slash of the path. Any other empty
			// segment is invalid.
			if i != len(parts)-1 {
				return nil, fmt.Errorf("route: pattern %q has an empty segment", pattern)
			}
			segs = append(segs, segment{kind: segStatic, text: ""})
			continue
		}
		switch {
		case strings.HasPrefix(part, ":"):
			name := part[1:]
			if !validName(name) {
				return nil, fmt.Errorf("route: pattern %q has an invalid capture name %q", pattern, name)
			}
			if seen[name] {
				return nil, fmt.Errorf("route: pattern %q uses the name %q twice", pattern, name)
			}
			seen[name] = true
			segs = append(segs, segment{kind: segParam, text: name})
		case strings.HasPrefix(part, "*"):
			name := part[1:]
			if !validName(name) {
				return nil, fmt.Errorf("route: pattern %q has an invalid capture name %q", pattern, name)
			}
			if i != len(parts)-1 {
				return nil, fmt.Errorf("route: pattern %q has a wildcard before its last segment", pattern)
			}
			if seen[name] {
				return nil, fmt.Errorf("route: pattern %q uses the name %q twice", pattern, name)
			}
			seen[name] = true
			segs = append(segs, segment{kind: segWildcard, text: name})
		case strings.ContainsAny(part, ":*"):
			return nil, fmt.Errorf("route: pattern %q has a segment %q that is neither text nor a capture", pattern, part)
		default:
			segs = append(segs, segment{kind: segStatic, text: part})
		}
	}
	return segs, nil
}

// validName reports whether name may name a capture.
func validName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '_':
		default:
			return false
		}
	}
	return true
}

// splitPath returns the segments of a request path. The trailing slash of
// "/a/" is a segment of its own, so "/a" and "/a/" stay different paths.
func splitPath(path string) []string {
	path = strings.TrimPrefix(path, "/")
	if path == "" {
		return nil
	}
	return strings.Split(path, "/")
}

// match reports whether the segments of a request path match pattern and
// returns the captures of the pattern.
func match(pattern []segment, segs []string) (Params, bool) {
	params := Params{}
	i := 0
	for _, s := range pattern {
		if s.kind == segWildcard {
			if i >= len(segs) {
				return nil, false
			}
			rest := strings.Join(segs[i:], "/")
			if rest == "" {
				return nil, false
			}
			params[s.text] = rest
			return params, true
		}
		if i >= len(segs) {
			return nil, false
		}
		switch s.kind {
		case segStatic:
			if segs[i] != s.text {
				return nil, false
			}
		case segParam:
			if segs[i] == "" {
				return nil, false
			}
			params[s.text] = segs[i]
		}
		i++
	}
	if i != len(segs) {
		return nil, false
	}
	return params, true
}

// moreSpecific reports whether a is more specific than b. A literal beats a
// param, which beats a wildcard, at the first segment where the two differ,
// whatever the registration order was.
func moreSpecific(a, b []segment) bool {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i].kind != b[i].kind {
			return a[i].kind < b[i].kind
		}
	}
	return len(a) > len(b)
}

// conflicts reports whether the two patterns place a capture with a different
// name at the same position of the same subtree.
func conflicts(a, b []segment) bool {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i].kind != b[i].kind {
			return false
		}
		if a[i].kind == segStatic {
			if a[i].text != b[i].text {
				return false
			}
			continue
		}
		if a[i].text != b[i].text {
			return true
		}
	}
	return false
}

// otherForm returns the same path with its trailing slash toggled. The root
// has no other form.
func otherForm(path string) (string, bool) {
	if path == "" || path == "/" {
		return "", false
	}
	if strings.HasSuffix(path, "/") {
		return path[:len(path)-1], true
	}
	return path + "/", true
}

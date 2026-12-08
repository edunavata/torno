// Package glob matches names against shell-like patterns.
package glob

// Match reports whether name matches pattern.
//
// Only '*' is implemented: it matches any sequence of bytes, the separator
// included. TODO(T213): the pattern language has to grow path globbing, with
// '/' as a separator that '*' does not cross, '?', '[...]' classes, '\'
// escapes and '**' segments, and a malformed pattern has to be reported by a
// new Compile function that Match uses.
func Match(pattern, name string) bool {
	return matchWildcard(pattern, name)
}

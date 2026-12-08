// Package diff compares two texts line by line. Today it only reports whether
// they differ; the unified diff writer and the applier are still missing.
package diff

import "errors"

// DefaultContext is the number of context lines that Unified keeps around
// each change.
const DefaultContext = 3

// ErrMismatch reports that a hunk of a patch does not apply to the text it is
// applied to.
var ErrMismatch = errors.New("hunk does not match the original")

// Differs reports whether original and updated differ.
func Differs(original, updated string) bool {
	old := splitLines(original)
	new := splitLines(updated)
	if len(old) != len(new) {
		return true
	}
	for i := range old {
		if old[i] != new[i] {
			return true
		}
	}
	return false
}

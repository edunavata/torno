package patch

import (
	"bytes"
	"fmt"
)

// Diff returns the merge patch that turns a into b.
//
// Today it writes the members of b whose bytes differ from the value of a one
// by one: the members that b dropped are missing, and a member that both
// documents have as an object is replaced whole instead of being diffed.
func Diff(a, b []byte) ([]byte, error) {
	first, err := parseObject(a)
	if err != nil {
		return nil, fmt.Errorf("patch: first document: %w", err)
	}
	second, err := parseObject(b)
	if err != nil {
		return nil, fmt.Errorf("patch: second document: %w", err)
	}
	out := &object{}
	for _, m := range second.members {
		if value, ok := first.get(m.key); ok && bytes.Equal(value, m.value) {
			continue
		}
		out.set(m.key, m.value)
	}
	return out.encode(), nil
}

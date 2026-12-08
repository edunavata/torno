// Package patch merges JSON documents with the merge patch format of RFC 7386.
package patch

import "fmt"

// Apply merges patch into doc and returns the result as compact JSON.
//
// Today it writes the members of patch over the members of doc one by one,
// which is only the shallow case of a merge patch: a null member stays a null
// member, and a member of the patch that is an object replaces the value of
// doc instead of merging with it.
func Apply(doc, patch []byte) ([]byte, error) {
	base, err := parseObject(doc)
	if err != nil {
		return nil, fmt.Errorf("patch: document: %w", err)
	}
	change, err := parseObject(patch)
	if err != nil {
		return nil, fmt.Errorf("patch: patch: %w", err)
	}
	for _, m := range change.members {
		base.set(m.key, m.value)
	}
	return base.encode(), nil
}

// Package patch merges JSON documents with the merge patch format of RFC 7386.
package patch

import "fmt"

// Apply merges patch into doc and returns the result as compact JSON.
//
// A patch that is not an object replaces the document. Otherwise every member
// of the patch is written over the document: a null removes the member of the
// document, two objects merge member by member, and any other value, arrays
// included, replaces the value of the document. The result keeps the order of
// the members of the document, with the members the patch adds appended in the
// order of the patch.
func Apply(doc, patch []byte) ([]byte, error) {
	document, err := parseValue(doc)
	if err != nil {
		return nil, fmt.Errorf("patch: document: %w", err)
	}
	change, err := parseValue(patch)
	if err != nil {
		return nil, fmt.Errorf("patch: patch: %w", err)
	}

	if !isObject(change) {
		return compact(change)
	}

	base := &object{}
	if isObject(document) {
		base, err = parseObject(document)
		if err != nil {
			return nil, fmt.Errorf("patch: document: %w", err)
		}
	}
	parsed, err := parseObject(change)
	if err != nil {
		return nil, fmt.Errorf("patch: patch: %w", err)
	}

	merged, err := merge(base, parsed)
	if err != nil {
		return nil, err
	}
	return merged.encode(), nil
}

// merge writes the members of patch over the members of doc.
func merge(doc, patch *object) (*object, error) {
	out := doc.copy()
	for _, m := range patch.members {
		switch {
		case isNull(m.value):
			out.remove(m.key)
		case isObject(m.value):
			inner := &object{}
			if value, ok := out.get(m.key); ok && isObject(value) {
				parsed, err := parseObject(value)
				if err != nil {
					return nil, fmt.Errorf("patch: document: %w", err)
				}
				inner = parsed
			}
			nested, err := parseObject(m.value)
			if err != nil {
				return nil, fmt.Errorf("patch: patch: %w", err)
			}
			merged, err := merge(inner, nested)
			if err != nil {
				return nil, err
			}
			out.set(m.key, merged.encode())
		default:
			out.set(m.key, m.value)
		}
	}
	return out, nil
}

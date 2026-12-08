package patch

import (
	"encoding/json"
	"fmt"
)

// Diff returns the minimal merge patch that turns a into b, so that
// Apply(a, Diff(a, b)) is b for every pair of documents whose second one has
// no null member: a merge patch cannot write a null member, because a null in
// a patch deletes the member.
func Diff(a, b []byte) ([]byte, error) {
	first, err := parseValue(a)
	if err != nil {
		return nil, fmt.Errorf("patch: first document: %w", err)
	}
	second, err := parseValue(b)
	if err != nil {
		return nil, fmt.Errorf("patch: second document: %w", err)
	}

	if !isObject(second) {
		return compact(second)
	}

	from := &object{}
	if isObject(first) {
		from, err = parseObject(first)
		if err != nil {
			return nil, fmt.Errorf("patch: first document: %w", err)
		}
	}
	to, err := parseObject(second)
	if err != nil {
		return nil, fmt.Errorf("patch: second document: %w", err)
	}

	out, err := diff(from, to)
	if err != nil {
		return nil, err
	}
	return out.encode(), nil
}

// diff returns the members that turn from into to: the members of to that
// changed or are new, in their order, then the members only from has, in their
// order.
func diff(from, to *object) (*object, error) {
	out := &object{}
	for _, m := range to.members {
		value, ok := from.get(m.key)
		switch {
		case isNull(m.value) && !ok:
			// A null would delete a member from does not have.
		case ok && same(value, m.value):
			// The member of from is already what to wants.
		case ok && isObject(value) && isObject(m.value):
			nested, err := diffObjects(value, m.value)
			if err != nil {
				return nil, err
			}
			if len(nested.members) > 0 {
				out.set(m.key, nested.encode())
			}
		default:
			out.set(m.key, m.value)
		}
	}
	for _, m := range from.members {
		if _, ok := to.get(m.key); !ok {
			out.set(m.key, json.RawMessage("null"))
		}
	}
	return out, nil
}

// diffObjects diffs two values that are both JSON objects.
func diffObjects(a, b json.RawMessage) (*object, error) {
	from, err := parseObject(a)
	if err != nil {
		return nil, fmt.Errorf("patch: first document: %w", err)
	}
	to, err := parseObject(b)
	if err != nil {
		return nil, fmt.Errorf("patch: second document: %w", err)
	}
	return diff(from, to)
}

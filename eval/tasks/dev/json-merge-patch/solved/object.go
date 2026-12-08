package patch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// member is one member of a JSON object: the key and the value as it was
// written in the input.
type member struct {
	key   string
	value json.RawMessage
}

// object is a JSON object that keeps the order of its members.
type object struct {
	members []member
}

// index returns the position of key in o, or -1 when o has no such member.
func (o *object) index(key string) int {
	for i, m := range o.members {
		if m.key == key {
			return i
		}
	}
	return -1
}

// get returns the value of key and whether o has such a member.
func (o *object) get(key string) (json.RawMessage, bool) {
	if i := o.index(key); i >= 0 {
		return o.members[i].value, true
	}
	return nil, false
}

// set replaces the value of key, or appends the member at the end when o has
// no such member.
func (o *object) set(key string, value json.RawMessage) {
	if i := o.index(key); i >= 0 {
		o.members[i].value = value
		return
	}
	o.members = append(o.members, member{key: key, value: value})
}

// remove drops the member of key. Removing a key o does not have changes
// nothing.
func (o *object) remove(key string) {
	if i := o.index(key); i >= 0 {
		o.members = append(o.members[:i], o.members[i+1:]...)
	}
}

// copy returns an object with the members of o, in their order.
func (o *object) copy() *object {
	return &object{members: append([]member(nil), o.members...)}
}

// encode returns the compact form of o: the members in their order, with the
// whitespace outside every value removed.
func (o *object) encode() []byte {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, m := range o.members {
		if i > 0 {
			buf.WriteByte(',')
		}
		// A member key is a Go string, so json.Marshal cannot fail on it.
		key, _ := json.Marshal(m.key)
		buf.Write(key)
		buf.WriteByte(':')
		// The value was decoded from valid JSON, so compacting it cannot
		// fail on it either.
		_ = json.Compact(&buf, m.value)
	}
	buf.WriteByte('}')
	return buf.Bytes()
}

// parseObject decodes data, which holds one JSON object, into an object that
// keeps the order of its members. It reports an error when data is not a JSON
// object or has trailing data.
func parseObject(data []byte) (*object, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("not a JSON object: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("not a JSON object")
	}

	o := &object{}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, errors.New("the key of a member is not a string")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		o.set(key, value)
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data after the JSON object")
	}
	return o, nil
}

// parseValue decodes the one JSON value of data and returns it as it was
// written. It reports an error when data is not a JSON value or has trailing
// data.
func parseValue(data []byte) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	var value json.RawMessage
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data after the JSON value")
	}
	return value, nil
}

// isObject reports whether value holds a JSON object.
func isObject(value json.RawMessage) bool {
	value = bytes.TrimSpace(value)
	return len(value) > 0 && value[0] == '{'
}

// isNull reports whether value holds the JSON null.
func isNull(value json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(value), []byte("null"))
}

// compact returns value as compact JSON.
func compact(value json.RawMessage) ([]byte, error) {
	var buf bytes.Buffer
	if err := json.Compact(&buf, value); err != nil {
		return nil, fmt.Errorf("patch: %w", err)
	}
	return buf.Bytes(), nil
}

// same reports whether x and y hold the same JSON value. Object members
// compare whatever their order and the whitespace between them; a string,
// number, boolean or null compares by the bytes it is written with.
func same(x, y json.RawMessage) bool {
	xs, ys := bytes.TrimSpace(x), bytes.TrimSpace(y)
	if len(xs) == 0 || len(ys) == 0 {
		return false
	}
	switch {
	case xs[0] == '{' && ys[0] == '{':
		ox, err := parseObject(xs)
		if err != nil {
			return false
		}
		oy, err := parseObject(ys)
		if err != nil {
			return false
		}
		if len(ox.members) != len(oy.members) {
			return false
		}
		for _, m := range ox.members {
			value, ok := oy.get(m.key)
			if !ok || !same(m.value, value) {
				return false
			}
		}
		return true
	case xs[0] == '[' && ys[0] == '[':
		xv, err := arrayValues(xs)
		if err != nil {
			return false
		}
		yv, err := arrayValues(ys)
		if err != nil {
			return false
		}
		if len(xv) != len(yv) {
			return false
		}
		for i := range xv {
			if !same(xv[i], yv[i]) {
				return false
			}
		}
		return true
	default:
		return bytes.Equal(xs, ys)
	}
}

// arrayValues decodes data, which holds a JSON array, into the raw values of
// its elements.
func arrayValues(data []byte) ([]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '[' {
		return nil, errors.New("not a JSON array")
	}
	var values []json.RawMessage
	for dec.More() {
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	return values, nil
}

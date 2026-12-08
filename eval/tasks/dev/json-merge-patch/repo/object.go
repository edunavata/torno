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

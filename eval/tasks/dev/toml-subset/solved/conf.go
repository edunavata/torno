// Package conf decodes a subset of TOML: bare and quoted keys, dotted keys,
// [tables] and [[arrays of tables]], strings, integers, floats, booleans,
// arrays and inline tables.
package conf

import (
	"fmt"
	"strings"
)

// Parse decodes the document and returns its root table. Every error names the
// line of the statement that caused it.
func Parse(data []byte) (map[string]any, error) {
	p := &parser{sc: newScanner(string(data)), root: newTable(kindRoot)}
	p.cur = p.root
	if err := p.document(); err != nil {
		return nil, err
	}
	return p.root.m, nil
}

// errAt builds a parse error that names the line.
func errAt(line int, format string, args ...any) error {
	return fmt.Errorf("conf: line %d: %s", line, fmt.Sprintf(format, args...))
}

// nodeKind is what created a table: it decides which later definitions the
// table accepts.
type nodeKind int

const (
	kindRoot nodeKind = iota
	kindImplicit
	kindExplicit
	kindDotted
	kindArray
)

// table is one table of the document, with its value and the tables it holds.
type table struct {
	kind  nodeKind
	m     map[string]any
	sub   map[string]*table
	elems []*table
}

// newTable returns an empty table of the given kind.
func newTable(kind nodeKind) *table {
	return &table{kind: kind, m: map[string]any{}, sub: map[string]*table{}}
}

// parser holds the state of one Parse call.
type parser struct {
	sc   *scanner
	mode mode
	root *table
	cur  *table
}

// next returns the next token of the document.
func (p *parser) next() (token, error) {
	return p.sc.next(p.mode)
}

// document reads every statement of the document.
func (p *parser) document() error {
	for {
		p.mode = modeKey
		t, err := p.next()
		if err != nil {
			return err
		}
		switch t.kind {
		case tokEOF:
			return nil
		case tokNewline:
			continue
		case tokLBracket:
			if err := p.tableHeader(t); err != nil {
				return err
			}
		case tokWord, tokString:
			if err := p.keyValue(t); err != nil {
				return err
			}
		default:
			return errAt(t.line, "unexpected token")
		}
	}
}

// tableHeader reads "[a.b]" or "[[a.b]]" and opens the table it names.
func (p *parser) tableHeader(open token) error {
	line := open.line
	// "[[x]]" is two '[' that touch each other.
	two := open.end < len(p.sc.src) && p.sc.src[open.end] == '['
	if two {
		second, err := p.next()
		if err != nil {
			return err
		}
		if second.kind != tokLBracket {
			return errAt(line, "expected '[['")
		}
	}

	parts, closer, err := p.key()
	if err != nil {
		return err
	}
	if closer.kind != tokRBracket {
		return errAt(closer.line, "expected ']' in the table header")
	}
	if two {
		if closer.end >= len(p.sc.src) || p.sc.src[closer.end] != ']' {
			return errAt(line, "expected ']]' in the table header")
		}
		second, err := p.next()
		if err != nil {
			return err
		}
		if second.kind != tokRBracket || second.pos != closer.end {
			return errAt(line, "expected ']]' in the table header")
		}
	}

	// Only whitespace and a comment may follow a header.
	end, err := p.next()
	if err != nil {
		return err
	}
	if end.kind != tokNewline && end.kind != tokEOF {
		return errAt(line, "unexpected text after the table header")
	}
	if two {
		return p.openArrayTable(parts, line)
	}
	return p.openTable(parts, line)
}

// key reads a dotted key and returns its parts and the token that ended it.
func (p *parser) key() ([]string, token, error) {
	p.mode = modeKey
	first, err := p.next()
	if err != nil {
		return nil, token{}, err
	}
	return p.keyParts(first)
}

// keyParts reads the rest of a dotted key whose first part is first.
func (p *parser) keyParts(first token) ([]string, token, error) {
	if first.kind != tokWord && first.kind != tokString {
		return nil, token{}, errAt(first.line, "expected a key")
	}
	parts := []string{first.text}
	for {
		p.mode = modeKey
		next, err := p.next()
		if err != nil {
			return nil, token{}, err
		}
		if next.kind != tokDot {
			return parts, next, nil
		}
		part, err := p.next()
		if err != nil {
			return nil, token{}, err
		}
		if part.kind != tokWord && part.kind != tokString {
			return nil, token{}, errAt(part.line, "expected a key after '.'")
		}
		parts = append(parts, part.text)
	}
}

// keyValue reads one "key = value" pair into the current table.
func (p *parser) keyValue(first token) error {
	parts, term, err := p.keyParts(first)
	if err != nil {
		return err
	}
	if term.kind != tokEquals {
		return errAt(first.line, "expected '=' after the key")
	}
	value, err := p.value()
	if err != nil {
		return err
	}
	if err := define(p.cur, parts, value, first.line); err != nil {
		return err
	}
	end, err := p.next()
	if err != nil {
		return err
	}
	if end.kind != tokNewline && end.kind != tokEOF {
		return errAt(first.line, "unexpected text after the value")
	}
	return nil
}

// define stores value at the dotted path of parts in t.
func define(t *table, parts []string, value any, line int) error {
	cur := t
	for _, part := range parts[:len(parts)-1] {
		next, ok := cur.sub[part]
		if !ok {
			if _, exists := cur.m[part]; exists {
				return errAt(line, "cannot redefine %q as a table", part)
			}
			next = newTable(kindDotted)
			cur.sub[part] = next
			cur.m[part] = next.m
		}
		if next.kind == kindArray {
			return errAt(line, "cannot redefine %q as a table", part)
		}
		cur = next
	}
	last := parts[len(parts)-1]
	if _, exists := cur.m[last]; exists {
		return errAt(line, "the key %q is defined twice", last)
	}
	cur.m[last] = value
	return nil
}

// openTable defines the table of a "[a.b]" header.
func (p *parser) openTable(parts []string, line int) error {
	parent, last, err := p.headerParent(parts, line)
	if err != nil {
		return err
	}
	if node, ok := parent.sub[last]; ok {
		if node.kind != kindImplicit {
			return errAt(line, "the table %q is defined twice", strings.Join(parts, "."))
		}
		node.kind = kindExplicit
		p.cur = node
		return nil
	}
	if _, exists := parent.m[last]; exists {
		return errAt(line, "cannot redefine %q as a table", strings.Join(parts, "."))
	}
	node := newTable(kindExplicit)
	parent.sub[last] = node
	parent.m[last] = node.m
	p.cur = node
	return nil
}

// openArrayTable appends one table to the array of tables of a "[[a.b]]"
// header and makes it the current table.
func (p *parser) openArrayTable(parts []string, line int) error {
	parent, last, err := p.headerParent(parts, line)
	if err != nil {
		return err
	}
	node, ok := parent.sub[last]
	if ok {
		if node.kind != kindArray {
			return errAt(line, "cannot redefine %q as an array of tables", strings.Join(parts, "."))
		}
	} else {
		if _, exists := parent.m[last]; exists {
			return errAt(line, "cannot redefine %q as an array of tables", strings.Join(parts, "."))
		}
		node = newTable(kindArray)
		parent.sub[last] = node
		parent.m[last] = []any{}
	}
	elem := newTable(kindExplicit)
	node.elems = append(node.elems, elem)
	parent.m[last] = append(parent.m[last].([]any), elem.m)
	p.cur = elem
	return nil
}

// headerParent walks the tables a header names, creating the missing ones, and
// returns the table that holds the last name of the path.
func (p *parser) headerParent(parts []string, line int) (*table, string, error) {
	cur := p.root
	for _, part := range parts[:len(parts)-1] {
		next, ok := cur.sub[part]
		if !ok {
			if _, exists := cur.m[part]; exists {
				return nil, "", errAt(line, "cannot use %q as a table", part)
			}
			next = newTable(kindImplicit)
			cur.sub[part] = next
			cur.m[part] = next.m
		}
		if next.kind == kindArray {
			// The path names the last element of an array of tables.
			if len(next.elems) == 0 {
				return nil, "", errAt(line, "cannot use %q as a table", part)
			}
			next = next.elems[len(next.elems)-1]
		}
		cur = next
	}
	return cur, parts[len(parts)-1], nil
}

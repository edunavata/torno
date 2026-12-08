package conf

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Patterns of the numbers of the subset: an underscore always sits between two
// digits and a decimal number has no leading zero.
var (
	decIntRe   = regexp.MustCompile(`^[+-]?(0|[1-9](_?[0-9])*)$`)
	hexIntRe   = regexp.MustCompile(`^[+-]?0x[0-9a-fA-F](_?[0-9a-fA-F])*$`)
	octIntRe   = regexp.MustCompile(`^[+-]?0o[0-7](_?[0-7])*$`)
	binIntRe   = regexp.MustCompile(`^[+-]?0b[01](_?[01])*$`)
	floatValue = regexp.MustCompile(`^[+-]?(0|[1-9](_?[0-9])*)(\.[0-9](_?[0-9])*)?([eE][+-]?[0-9](_?[0-9])*)?$`)
)

// value reads one value: a string, an array, an inline table or a scalar.
func (p *parser) value() (any, error) {
	p.mode = modeValue
	t, err := p.next()
	if err != nil {
		return nil, err
	}
	return p.valueToken(t)
}

// valueToken reads the value that starts at t.
func (p *parser) valueToken(t token) (any, error) {
	switch t.kind {
	case tokString:
		return t.text, nil
	case tokLBracket:
		return p.array()
	case tokLBrace:
		return p.inlineTable()
	case tokWord:
		return parseScalar(t.text, t.line)
	}
	return nil, errAt(t.line, "expected a value")
}

// array reads "[a, b]". Newlines and comments may separate the elements and one
// comma may end the list.
func (p *parser) array() (any, error) {
	arr := []any{}
	for {
		p.mode = modeValue
		t, err := p.next()
		if err != nil {
			return nil, err
		}
		switch t.kind {
		case tokNewline:
			continue
		case tokRBracket:
			return arr, nil
		case tokComma:
			return nil, errAt(t.line, "unexpected ',' in the array")
		}
		v, err := p.valueToken(t)
		if err != nil {
			return nil, err
		}
		arr = append(arr, v)

		t, err = p.next()
		if err != nil {
			return nil, err
		}
		for t.kind == tokNewline {
			t, err = p.next()
			if err != nil {
				return nil, err
			}
		}
		switch t.kind {
		case tokComma:
		case tokRBracket:
			return arr, nil
		default:
			return nil, errAt(t.line, "expected ',' or ']' in the array")
		}
	}
}

// inlineTable reads "{a = 1, b = 2}". It is on one line and it has no trailing
// comma.
func (p *parser) inlineTable() (any, error) {
	t := newTable(kindExplicit)
	p.mode = modeKey
	next, err := p.next()
	if err != nil {
		return nil, err
	}
	if next.kind == tokRBrace {
		return t.m, nil
	}
	for {
		parts, term, err := p.keyParts(next)
		if err != nil {
			return nil, err
		}
		if term.kind != tokEquals {
			return nil, errAt(term.line, "expected '=' in the inline table")
		}
		value, err := p.value()
		if err != nil {
			return nil, err
		}
		if err := define(t, parts, value, term.line); err != nil {
			return nil, err
		}

		p.mode = modeValue
		end, err := p.next()
		if err != nil {
			return nil, err
		}
		switch end.kind {
		case tokRBrace:
			return t.m, nil
		case tokComma:
			p.mode = modeKey
			next, err = p.next()
			if err != nil {
				return nil, err
			}
			if next.kind == tokRBrace {
				return nil, errAt(next.line, "a trailing comma is not allowed in an inline table")
			}
		case tokNewline:
			return nil, errAt(end.line, "a newline is not allowed in an inline table")
		default:
			return nil, errAt(end.line, "expected ',' or '}' in the inline table")
		}
	}
}

// parseScalar reads a boolean, an integer or a float.
func parseScalar(text string, line int) (any, error) {
	switch text {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "inf", "+inf":
		return math.Inf(1), nil
	case "-inf":
		return math.Inf(-1), nil
	case "nan", "+nan", "-nan":
		return math.NaN(), nil
	}
	if decIntRe.MatchString(text) || hexIntRe.MatchString(text) ||
		octIntRe.MatchString(text) || binIntRe.MatchString(text) {
		v, err := strconv.ParseInt(text, 0, 64)
		if err != nil {
			return nil, errAt(line, "the integer %q is out of range", text)
		}
		return v, nil
	}
	if strings.ContainsAny(text, ".eE") && floatValue.MatchString(text) {
		v, err := strconv.ParseFloat(strings.ReplaceAll(text, "_", ""), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return nil, errAt(line, "invalid float %q", text)
		}
		return v, nil
	}
	return nil, errAt(line, "invalid value %q", text)
}

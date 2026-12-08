package glob

import (
	"fmt"
	"strings"
)

// elemKind is the kind of one element of a pattern segment.
type elemKind int

const (
	// elemLiteral matches one byte.
	elemLiteral elemKind = iota

	// elemStar matches any sequence of bytes inside one segment.
	elemStar

	// elemQuestion matches one byte.
	elemQuestion

	// elemClass matches one byte of a character class.
	elemClass
)

// elem is one element of a pattern segment.
type elem struct {
	kind elemKind
	lit  byte        // elemLiteral
	neg  bool        // elemClass
	set  []byteRange // elemClass
}

// byteRange is an inclusive range of a character class.
type byteRange struct {
	lo, hi byte
}

// segment is one segment of a pattern.
type segment struct {
	// doubleStar is set when the whole segment is '**'.
	doubleStar bool

	elems []elem
}

// parsePattern splits pattern on its unescaped separators and parses every
// segment.
func parsePattern(pattern string) ([]segment, error) {
	var segs []segment
	start := 0
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\':
			i++
		case '/':
			seg, err := parseSegment(pattern[start:i])
			if err != nil {
				return nil, err
			}
			segs = append(segs, seg)
			start = i + 1
		}
	}
	seg, err := parseSegment(pattern[start:])
	if err != nil {
		return nil, err
	}
	return append(segs, seg), nil
}

// parseSegment parses the elements of one pattern segment.
func parseSegment(raw string) (segment, error) {
	if raw == "**" {
		return segment{doubleStar: true}, nil
	}

	var elems []elem
	for i := 0; i < len(raw); {
		switch raw[i] {
		case '*':
			// Consecutive stars are one star.
			if len(elems) > 0 && elems[len(elems)-1].kind == elemStar {
				i++
				continue
			}
			elems = append(elems, elem{kind: elemStar})
			i++
		case '?':
			elems = append(elems, elem{kind: elemQuestion})
			i++
		case '[':
			e, next, err := parseClass(raw, i)
			if err != nil {
				return segment{}, err
			}
			elems = append(elems, e)
			i = next
		case '\\':
			if i+1 >= len(raw) {
				return segment{}, fmt.Errorf("glob: pattern %q ends with a backslash", raw)
			}
			elems = append(elems, elem{kind: elemLiteral, lit: raw[i+1]})
			i += 2
		default:
			elems = append(elems, elem{kind: elemLiteral, lit: raw[i]})
			i++
		}
	}
	return segment{elems: elems}, nil
}

// parseClass parses the class that starts at raw[i], which is a '[', and
// returns it with the index of the first byte after its closing ']'.
func parseClass(raw string, i int) (elem, int, error) {
	neg := false
	j := i + 1
	if j < len(raw) && raw[j] == '!' {
		neg = true
		j++
	}

	var set []byteRange
	for {
		if j >= len(raw) {
			return elem{}, 0, fmt.Errorf("glob: class %q is not closed", raw[i:])
		}
		if raw[j] == ']' {
			j++
			break
		}

		lo, next, escaped, err := classMember(raw, j)
		if err != nil {
			return elem{}, 0, err
		}
		j = next

		// A range: x-y, where y is neither ']' nor a backslash and x is
		// not escaped.
		if !escaped && j+1 < len(raw) && raw[j] == '-' && raw[j+1] != ']' && raw[j+1] != '\\' {
			hi := raw[j+1]
			if lo > hi {
				return elem{}, 0, fmt.Errorf("glob: class %q has the backwards range %c-%c", raw[i:], lo, hi)
			}
			set = append(set, byteRange{lo: lo, hi: hi})
			j += 2
			continue
		}
		set = append(set, byteRange{lo: lo, hi: lo})
	}

	if len(set) == 0 {
		return elem{}, 0, fmt.Errorf("glob: class %q is empty", raw[i:])
	}
	return elem{kind: elemClass, neg: neg, set: set}, j, nil
}

// classMember reads one member of a class at raw[j] and returns it with the
// index of the next byte and whether it was escaped.
func classMember(raw string, j int) (b byte, next int, escaped bool, err error) {
	if raw[j] == '\\' {
		if j+1 >= len(raw) {
			return 0, 0, false, fmt.Errorf("glob: pattern %q ends with a backslash", raw)
		}
		return raw[j+1], j + 2, true, nil
	}
	return raw[j], j + 1, false, nil
}

// match reports whether b is in the class.
func (e elem) match(b byte) bool {
	in := false
	for _, r := range e.set {
		if b >= r.lo && b <= r.hi {
			in = true
			break
		}
	}
	if e.neg {
		return !in
	}
	return in
}

// matchSegments reports whether the segments of a name match the segments of a
// pattern.
func matchSegments(segs []segment, name []string) bool {
	if len(segs) == 0 {
		return len(name) == 0
	}

	if segs[0].doubleStar {
		// Zero segments.
		if matchSegments(segs[1:], name) {
			return true
		}
		// One or more, every one of them non-empty and without a leading
		// dot.
		for i := 0; i < len(name); i++ {
			if name[i] == "" || strings.HasPrefix(name[i], ".") {
				break
			}
			if matchSegments(segs[1:], name[i+1:]) {
				return true
			}
		}
		return false
	}

	if len(name) == 0 {
		return false
	}
	return matchSegment(segs[0], name[0]) && matchSegments(segs[1:], name[1:])
}

// matchSegment reports whether one segment of a name matches one segment of a
// pattern.
func matchSegment(seg segment, name string) bool {
	// A leading dot is only matched by a pattern segment that starts with a
	// literal dot.
	if strings.HasPrefix(name, ".") {
		if len(seg.elems) == 0 || seg.elems[0].kind != elemLiteral || seg.elems[0].lit != '.' {
			return false
		}
	}
	return matchElems(seg.elems, name)
}

// matchElems reports whether the elements match the name.
func matchElems(elems []elem, name string) bool {
	for len(elems) > 0 {
		switch elems[0].kind {
		case elemStar:
			for i := 0; i <= len(name); i++ {
				if matchElems(elems[1:], name[i:]) {
					return true
				}
			}
			return false
		case elemQuestion:
			if len(name) == 0 {
				return false
			}
			name = name[1:]
		case elemClass:
			if len(name) == 0 || !elems[0].match(name[0]) {
				return false
			}
			name = name[1:]
		default:
			if len(name) == 0 || name[0] != elems[0].lit {
				return false
			}
			name = name[1:]
		}
		elems = elems[1:]
	}
	return len(name) == 0
}

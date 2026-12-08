package conf

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// tokenKind is the kind of one token of a document.
type tokenKind int

const (
	tokEOF tokenKind = iota
	tokNewline
	tokWord
	tokString
	tokEquals
	tokDot
	tokComma
	tokLBracket
	tokRBracket
	tokLBrace
	tokRBrace
)

// token is one token and the line it starts on.
type token struct {
	kind tokenKind
	text string
	line int
	pos  int
	end  int
}

// mode tells the scanner where a token is read, so a dot ends a bare word in a
// key and belongs to it in a value.
type mode int

const (
	modeKey mode = iota
	modeValue
)

// scanner turns a document into tokens.
type scanner struct {
	src  string
	pos  int
	line int
}

// newScanner returns a scanner that reads src from its first line.
func newScanner(src string) *scanner {
	return &scanner{src: src, line: 1}
}

// next returns the next token of the document.
func (s *scanner) next(m mode) (token, error) {
	for {
		if s.pos >= len(s.src) {
			return token{kind: tokEOF, line: s.line, pos: s.pos, end: s.pos}, nil
		}
		switch c := s.src[s.pos]; {
		case c == ' ' || c == '\t' || c == '\r':
			s.pos++
		case c == '\n':
			t := token{kind: tokNewline, line: s.line, pos: s.pos, end: s.pos + 1}
			s.pos++
			s.line++
			return t, nil
		case c == '#':
			for s.pos < len(s.src) && s.src[s.pos] != '\n' {
				s.pos++
			}
		default:
			return s.lex(m)
		}
	}
}

// lex reads the token that starts at the current position.
func (s *scanner) lex(m mode) (token, error) {
	start, line := s.pos, s.line
	c := s.src[s.pos]
	switch {
	case c == '=':
		s.pos++
		return s.punct(tokEquals, start, line), nil
	case c == '.' && m == modeKey:
		s.pos++
		return s.punct(tokDot, start, line), nil
	case c == ',':
		s.pos++
		return s.punct(tokComma, start, line), nil
	case c == '[':
		s.pos++
		return s.punct(tokLBracket, start, line), nil
	case c == ']':
		s.pos++
		return s.punct(tokRBracket, start, line), nil
	case c == '{':
		s.pos++
		return s.punct(tokLBrace, start, line), nil
	case c == '}':
		s.pos++
		return s.punct(tokRBrace, start, line), nil
	case c == '"':
		if strings.HasPrefix(s.src[s.pos:], `"""`) {
			return s.lexMultiLineBasic()
		}
		return s.lexBasic()
	case c == '\'':
		if strings.HasPrefix(s.src[s.pos:], `'''`) {
			return s.lexMultiLineLiteral()
		}
		return s.lexLiteral()
	}
	for s.pos < len(s.src) && !s.endsWord(s.src[s.pos], m) {
		s.pos++
	}
	return token{kind: tokWord, text: s.src[start:s.pos], line: line, pos: start, end: s.pos}, nil
}

// punct returns the token of a one-character punctuator.
func (s *scanner) punct(kind tokenKind, start, line int) token {
	return token{kind: kind, line: line, pos: start, end: s.pos}
}

// endsWord reports whether c ends a bare word read in mode m.
func (s *scanner) endsWord(c byte, m mode) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '#', '=', ',', '[', ']', '{', '}', '"', '\'':
		return true
	case '.':
		return m == modeKey
	}
	return false
}

// lexBasic reads a basic string, escapes included.
func (s *scanner) lexBasic() (token, error) {
	start, line := s.pos, s.line
	s.pos++
	var b strings.Builder
	for {
		if s.pos >= len(s.src) {
			return token{}, errAt(line, "unterminated basic string")
		}
		switch c := s.src[s.pos]; c {
		case '"':
			s.pos++
			return token{kind: tokString, text: b.String(), line: line, pos: start, end: s.pos}, nil
		case '\n':
			return token{}, errAt(line, "unterminated basic string")
		case '\\':
			r, err := s.lexEscape(line)
			if err != nil {
				return token{}, err
			}
			b.WriteString(r)
		default:
			b.WriteByte(c)
			s.pos++
		}
	}
}

// lexLiteral reads a literal string, which holds no escapes.
func (s *scanner) lexLiteral() (token, error) {
	start, line := s.pos, s.line
	s.pos++
	rest := s.src[s.pos:]
	end := strings.IndexByte(rest, '\'')
	nl := strings.IndexByte(rest, '\n')
	if end < 0 || (nl >= 0 && nl < end) {
		return token{}, errAt(line, "unterminated literal string")
	}
	text := rest[:end]
	s.pos += end + 1
	return token{kind: tokString, text: text, line: line, pos: start, end: s.pos}, nil
}

// lexMultiLineBasic reads a multi-line basic string. The first newline is
// trimmed, the escapes are the ones of a basic string and a backslash that ends
// its line trims the rest of the line and the whitespace of the next ones.
func (s *scanner) lexMultiLineBasic() (token, error) {
	start, line := s.pos, s.line
	s.pos += 3
	s.trimFirstNewline()
	var b strings.Builder
	for {
		if s.pos >= len(s.src) {
			return token{}, errAt(line, "unterminated multi-line string")
		}
		switch c := s.src[s.pos]; {
		case strings.HasPrefix(s.src[s.pos:], `"""`):
			s.pos += 3
			return token{kind: tokString, text: b.String(), line: line, pos: start, end: s.pos}, nil
		case c == '\n':
			b.WriteByte('\n')
			s.pos++
			s.line++
		case c == '\r' && s.pos+1 < len(s.src) && s.src[s.pos+1] == '\n':
			s.pos++
		case c == '\\' && s.endsLine():
			s.skipLine()
		case c == '\\':
			r, err := s.lexEscape(line)
			if err != nil {
				return token{}, err
			}
			b.WriteString(r)
		default:
			b.WriteByte(c)
			s.pos++
		}
	}
}

// lexMultiLineLiteral reads a multi-line literal string: no escapes, a
// backslash is an ordinary character and the first newline is trimmed.
func (s *scanner) lexMultiLineLiteral() (token, error) {
	start, line := s.pos, s.line
	s.pos += 3
	s.trimFirstNewline()
	rest := s.src[s.pos:]
	end := strings.Index(rest, `'''`)
	if end < 0 {
		return token{}, errAt(line, "unterminated multi-line literal string")
	}
	text := strings.ReplaceAll(rest[:end], "\r\n", "\n")
	s.line += strings.Count(text, "\n")
	s.pos += end + 3
	return token{kind: tokString, text: text, line: line, pos: start, end: s.pos}, nil
}

// trimFirstNewline drops one line ending that follows an opening delimiter.
func (s *scanner) trimFirstNewline() {
	switch {
	case strings.HasPrefix(s.src[s.pos:], "\r\n"):
		s.pos += 2
		s.line++
	case strings.HasPrefix(s.src[s.pos:], "\n"):
		s.pos++
		s.line++
	}
}

// endsLine reports whether the backslash at the current position is followed by
// whitespace and a newline, so it trims the line.
func (s *scanner) endsLine() bool {
	i := s.pos + 1
	for i < len(s.src) && (s.src[i] == ' ' || s.src[i] == '\t' || s.src[i] == '\r') {
		i++
	}
	return i < len(s.src) && s.src[i] == '\n'
}

// skipLine eats the rest of the current line, the newline and the whitespace of
// the lines that follow.
func (s *scanner) skipLine() {
	s.pos++ // the backslash
	for s.pos < len(s.src) && s.src[s.pos] != '\n' {
		s.pos++
	}
	for s.pos < len(s.src) {
		switch s.src[s.pos] {
		case ' ', '\t', '\r':
			s.pos++
		case '\n':
			s.pos++
			s.line++
		default:
			return
		}
	}
}

// lexEscape reads one escape of a basic string and returns what it stands for.
func (s *scanner) lexEscape(line int) (string, error) {
	s.pos++ // the backslash
	if s.pos >= len(s.src) {
		return "", errAt(line, "unterminated escape")
	}
	switch c := s.src[s.pos]; c {
	case 'b':
		s.pos++
		return "\b", nil
	case 't':
		s.pos++
		return "\t", nil
	case 'n':
		s.pos++
		return "\n", nil
	case 'f':
		s.pos++
		return "\f", nil
	case 'r':
		s.pos++
		return "\r", nil
	case '"':
		s.pos++
		return `"`, nil
	case '\\':
		s.pos++
		return `\`, nil
	case 'u', 'U':
		n := 4
		if c == 'U' {
			n = 8
		}
		s.pos++
		if s.pos+n > len(s.src) {
			return "", errAt(line, `invalid escape \%c`, c)
		}
		hex := s.src[s.pos : s.pos+n]
		v, err := strconv.ParseUint(hex, 16, 32)
		if err != nil {
			return "", errAt(line, `invalid escape \%c%s`, c, hex)
		}
		s.pos += n
		if !utf8.ValidRune(rune(v)) {
			return "", errAt(line, `invalid code point \%c%s`, c, hex)
		}
		return string(rune(v)), nil
	}
	return "", errAt(line, `invalid escape \%c`, s.src[s.pos])
}

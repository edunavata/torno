package calc

import "strings"

// kind is the class of a token.
type kind int

const (
	tEOF kind = iota
	tNum
	tName
	tOp
	tIllegal
)

// token is one lexical unit of the source: its class, its text and the byte
// offset where it starts.
type token struct {
	kind kind
	text string
	pos  int
}

// lexer cuts the source into tokens one at a time.
type lexer struct {
	src string
	pos int
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

func isLetter(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c == '_'
}

// next returns the following token, or one of kind tEOF at the end of the
// source.
func (l *lexer) next() token {
	for l.pos < len(l.src) && strings.IndexByte(" \t\r\n", l.src[l.pos]) >= 0 {
		l.pos++
	}
	start := l.pos
	if start >= len(l.src) {
		return token{tEOF, "", start}
	}
	c := l.src[start]
	switch {
	case isDigit(c):
		// TODO: no fraction starting with ".", no exponent.
		for l.pos < len(l.src) && (isDigit(l.src[l.pos]) || l.src[l.pos] == '.') {
			l.pos++
		}
		return token{tNum, l.src[start:l.pos], start}
	case isLetter(c):
		l.pos++
		for l.pos < len(l.src) && (isLetter(l.src[l.pos]) || isDigit(l.src[l.pos])) {
			l.pos++
		}
		return token{tName, l.src[start:l.pos], start}
	case strings.IndexByte("+-*/%^(),", c) >= 0:
		l.pos++
		return token{tOp, l.src[start:l.pos], start}
	}
	l.pos++
	return token{tIllegal, l.src[start:l.pos], start}
}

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

// lexer cuts the source into tokens one at a time, so that a bad character is
// only reported once the parser has got to it.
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
	case isDigit(c) || c == '.' && start+1 < len(l.src) && isDigit(l.src[start+1]):
		l.pos = scanNumber(l.src, start)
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

// scanNumber returns the end of the number that starts at i: digits with an
// optional fraction ".digits" and an optional exponent "e[+-]digits". An
// exponent mark that is not followed by digits is not part of the number.
func scanNumber(s string, i int) int {
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	if i+1 < len(s) && s[i] == '.' && isDigit(s[i+1]) {
		i++
		for i < len(s) && isDigit(s[i]) {
			i++
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < len(s) && isDigit(s[j]) {
			for j < len(s) && isDigit(s[j]) {
				j++
			}
			i = j
		}
	}
	return i
}

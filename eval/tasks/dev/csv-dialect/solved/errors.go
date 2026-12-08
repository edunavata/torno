package table

import (
	"errors"
	"fmt"
)

// The causes a ParseError can carry.
var (
	// ErrBareQuote is the cause of a quote rune in a field that does not
	// start with a quote.
	ErrBareQuote = errors.New("bare quote in unquoted field")

	// ErrUnterminatedQuote is the cause of input that ends inside a
	// quoted field.
	ErrUnterminatedQuote = errors.New("unterminated quoted field")

	// ErrTrailingText is the cause of a rune that follows the closing
	// quote of a quoted field and is neither the delimiter nor a line
	// ending.
	ErrTrailingText = errors.New("unexpected character after closing quote")
)

// ParseError reports the position and the cause of a malformed record.
type ParseError struct {
	// Line is the 1-based line of the error.
	Line int

	// Column is the 1-based column of the error, counted in runes.
	Column int

	// Err is the cause of the error, one of ErrBareQuote,
	// ErrUnterminatedQuote or ErrTrailingText.
	Err error
}

// Error implements error.
func (e *ParseError) Error() string {
	return fmt.Sprintf("table: line %d, column %d: %v", e.Line, e.Column, e.Err)
}

// Unwrap returns the cause of the error.
func (e *ParseError) Unwrap() error { return e.Err }

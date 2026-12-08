// Package table reads and writes delimiter-separated tables with quoting.
package table

// Dialect controls how a Reader parses input and how a Writer formats a
// record. The zero value is the comma-separated dialect: the comma as the
// delimiter, the double quote as the quote and no comment character.
type Dialect struct {
	// Delimiter separates the fields of a record. Zero means ','.
	Delimiter rune

	// Quote encloses a field that holds a delimiter, a quote or a line
	// ending. Zero means '"'.
	Quote rune

	// Comment starts a line that produces no record. Zero means that no
	// line is a comment.
	Comment rune

	// TrimLeadingSpace drops the ASCII spaces before a field.
	TrimLeadingSpace bool

	// LazyQuotes takes a quote that is not doubled inside a quoted field
	// as an ordinary character.
	LazyQuotes bool
}

// delimiter returns the separator of the dialect.
func (d Dialect) delimiter() rune {
	if d.Delimiter == 0 {
		return ','
	}
	return d.Delimiter
}

// quote returns the quote character of the dialect.
func (d Dialect) quote() rune {
	if d.Quote == 0 {
		return '"'
	}
	return d.Quote
}

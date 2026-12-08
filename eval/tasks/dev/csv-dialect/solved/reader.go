package table

import (
	"io"
	"strings"
)

// Reader reads records from a delimiter-separated table.
type Reader struct {
	src io.Reader
	d   Dialect

	loaded bool
	runes  []rune
	pos    int
	line   int
	col    int
	err    error
}

// NewReader returns a Reader that reads records from r with the dialect d.
func NewReader(r io.Reader, d Dialect) *Reader {
	return &Reader{src: r, d: d}
}

// Read returns the next record, or io.EOF when the input is exhausted. After
// an error other than io.EOF every later call returns the same error.
func (r *Reader) Read() ([]string, error) {
	if !r.loaded {
		r.load()
	}
	if r.err != nil {
		return nil, r.err
	}

	// Skip the lines that produce no record: empty lines and, when the
	// dialect has one, comment lines.
	for {
		if r.atEnd() {
			return nil, io.EOF
		}
		if c, ok := r.peek(); ok && r.d.Comment != 0 && c == r.d.Comment {
			r.skipLine()
			continue
		}
		if r.atLineEnd() {
			r.skipLineEnding()
			continue
		}
		break
	}

	var fields []string
	for {
		field, err := r.readField()
		if err != nil {
			r.err = err
			return nil, err
		}
		fields = append(fields, field)

		if c, ok := r.peek(); ok && c == r.d.delimiter() {
			r.next()
			continue
		}
		if r.atLineEnd() {
			r.skipLineEnding()
		}
		return fields, nil
	}
}

// ReadAll reads every record. On error it returns the records read before the
// error together with that error.
func (r *Reader) ReadAll() ([][]string, error) {
	var records [][]string
	for {
		record, err := r.Read()
		if err == io.EOF {
			return records, nil
		}
		if err != nil {
			return records, err
		}
		records = append(records, record)
	}
}

// load reads the whole input once and prepares the rune cursor.
func (r *Reader) load() {
	r.loaded = true
	r.line, r.col = 1, 1
	data, err := io.ReadAll(r.src)
	if err != nil {
		r.err = err
		return
	}
	r.runes = []rune(string(data))
}

// atEnd reports whether every rune has been consumed.
func (r *Reader) atEnd() bool { return r.pos >= len(r.runes) }

// peek returns the rune at the cursor and whether there is one.
func (r *Reader) peek() (rune, bool) {
	if r.atEnd() {
		return 0, false
	}
	return r.runes[r.pos], true
}

// peekAt returns the rune offset positions after the cursor.
func (r *Reader) peekAt(offset int) (rune, bool) {
	if r.pos+offset >= len(r.runes) {
		return 0, false
	}
	return r.runes[r.pos+offset], true
}

// next consumes and returns the rune at the cursor.
func (r *Reader) next() rune {
	c := r.runes[r.pos]
	r.pos++
	if c == '\n' {
		r.line++
		r.col = 1
	} else {
		r.col++
	}
	return c
}

// atLineEnd reports whether the cursor is at a line ending.
func (r *Reader) atLineEnd() bool {
	c, ok := r.peek()
	if !ok {
		return false
	}
	if c == '\n' {
		return true
	}
	if c != '\r' {
		return false
	}
	n, ok := r.peekAt(1)
	return ok && n == '\n'
}

// skipLineEnding consumes the line ending at the cursor.
func (r *Reader) skipLineEnding() {
	if c, ok := r.peek(); ok && c == '\r' {
		r.next()
	}
	if c, ok := r.peek(); ok && c == '\n' {
		r.next()
	}
}

// skipLine consumes the rest of the line and its line ending.
func (r *Reader) skipLine() {
	for !r.atEnd() && !r.atLineEnd() {
		r.next()
	}
	r.skipLineEnding()
}

// parseError builds the error of the current position.
func (r *Reader) parseError(cause error) *ParseError {
	return &ParseError{Line: r.line, Column: r.col, Err: cause}
}

// readField reads the field at the cursor.
func (r *Reader) readField() (string, error) {
	if r.d.TrimLeadingSpace {
		for {
			c, ok := r.peek()
			if !ok || c != ' ' {
				break
			}
			r.next()
		}
	}
	if c, ok := r.peek(); ok && c == r.d.quote() {
		return r.readQuotedField()
	}
	return r.readPlainField()
}

// readPlainField reads a field that does not start with a quote.
func (r *Reader) readPlainField() (string, error) {
	var b strings.Builder
	for {
		if r.atEnd() || r.atLineEnd() {
			return b.String(), nil
		}
		c, _ := r.peek()
		if c == r.d.delimiter() {
			return b.String(), nil
		}
		if c == r.d.quote() && !r.d.LazyQuotes {
			return "", r.parseError(ErrBareQuote)
		}
		b.WriteRune(r.next())
	}
}

// readQuotedField reads a field that starts with the quote of the dialect.
func (r *Reader) readQuotedField() (string, error) {
	openLine, openCol := r.line, r.col
	r.next()

	var b strings.Builder
	for {
		if r.atEnd() {
			return "", &ParseError{Line: openLine, Column: openCol, Err: ErrUnterminatedQuote}
		}
		c := r.next()
		if c != r.d.quote() {
			b.WriteRune(c)
			continue
		}
		if n, ok := r.peek(); ok && n == r.d.quote() {
			r.next()
			b.WriteRune(c)
			continue
		}
		if n, ok := r.peek(); ok && n == r.d.delimiter() {
			return b.String(), nil
		}
		if r.atEnd() || r.atLineEnd() {
			return b.String(), nil
		}
		if !r.d.LazyQuotes {
			return "", r.parseError(ErrTrailingText)
		}
		b.WriteRune(c)
	}
}

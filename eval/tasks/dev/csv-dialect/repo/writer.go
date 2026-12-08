package table

import (
	"io"
	"strings"
)

// Writer formats records as a delimiter-separated table.
type Writer struct {
	w io.Writer
	d Dialect
}

// NewWriter returns a Writer that writes records to w with the dialect d.
func NewWriter(w io.Writer, d Dialect) *Writer {
	return &Writer{w: w, d: d}
}

// Write writes one record, ending it with a line feed.
func (w *Writer) Write(record []string) error {
	// TODO(T217): quoting, escaping and the comment and space rules of
	// the dialect are missing.
	_, err := io.WriteString(w.w, strings.Join(record, string(w.d.delimiter()))+"\n")
	return err
}

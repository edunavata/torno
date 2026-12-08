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

// Write writes one record, ending it with a line feed. A field is quoted only
// when the reader would read it back differently.
func (w *Writer) Write(record []string) error {
	switch {
	case len(record) == 0:
		return w.writeString("\n")
	case len(record) == 1 && record[0] == "":
		return w.writeString(string(w.d.quote()) + string(w.d.quote()) + "\n")
	}

	var b strings.Builder
	for i, field := range record {
		if i > 0 {
			b.WriteRune(w.d.delimiter())
		}
		b.WriteString(w.formatField(field, i == 0))
	}
	b.WriteByte('\n')
	return w.writeString(b.String())
}

// writeString writes s to the underlying writer.
func (w *Writer) writeString(s string) error {
	_, err := io.WriteString(w.w, s)
	return err
}

// formatField returns the field as it is written, quoted when needed.
func (w *Writer) formatField(field string, first bool) string {
	if !w.needsQuotes(field, first) {
		return field
	}
	var b strings.Builder
	b.WriteRune(w.d.quote())
	for _, c := range field {
		if c == w.d.quote() {
			b.WriteRune(c)
		}
		b.WriteRune(c)
	}
	b.WriteRune(w.d.quote())
	return b.String()
}

// needsQuotes reports whether the field must be written between quotes.
func (w *Writer) needsQuotes(field string, first bool) bool {
	if strings.ContainsRune(field, w.d.delimiter()) ||
		strings.ContainsRune(field, w.d.quote()) ||
		strings.ContainsRune(field, '\r') ||
		strings.ContainsRune(field, '\n') {
		return true
	}
	if w.d.TrimLeadingSpace && strings.HasPrefix(field, " ") {
		return true
	}
	if first && w.d.Comment != 0 && strings.HasPrefix(field, string(w.d.Comment)) {
		return true
	}
	return false
}

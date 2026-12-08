package table

import (
	"io"
	"strings"
	"testing"
)

// TestReadPlainRecords checks the records of an input that holds no quotes.
func TestReadPlainRecords(t *testing.T) {
	records, err := NewReader(strings.NewReader("a,b\nc,d\n"), Dialect{}).ReadAll()
	if err != nil {
		t.Fatalf("ReadAll: %v, want no error", err)
	}
	got := strings.Join(records[0], "|") + ";" + strings.Join(records[1], "|")
	if got != "a|b;c|d" {
		t.Fatalf("records = %q, want %q", got, "a|b;c|d")
	}
}

// TestReadReturnsEOF checks that Read reports io.EOF after the last record.
func TestReadReturnsEOF(t *testing.T) {
	r := NewReader(strings.NewReader("a,b\n"), Dialect{})
	if _, err := r.Read(); err != nil {
		t.Fatalf("first Read: %v, want no error", err)
	}
	if _, err := r.Read(); err != io.EOF {
		t.Fatalf("second Read = %v, want io.EOF", err)
	}
}

// TestWritePlainRecord checks that a record without special characters is
// written as a line of fields.
func TestWritePlainRecord(t *testing.T) {
	var b strings.Builder
	if err := NewWriter(&b, Dialect{}).Write([]string{"a", "b"}); err != nil {
		t.Fatalf("Write: %v, want no error", err)
	}
	if got := b.String(); got != "a,b\n" {
		t.Fatalf("wrote %q, want %q", got, "a,b\n")
	}
}

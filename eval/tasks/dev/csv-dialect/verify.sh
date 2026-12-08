#!/usr/bin/env bash
# Hidden checks for the csv-dialect scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

# The parser and the writer are part of the task: the module must not import
# encoding/csv. go list prints the direct imports of every package.
imports=$(go list -f '{{join .Imports "\n"}}' ./...)
if grep -qx 'encoding/csv' <<<"$imports"; then
	echo "the module imports encoding/csv, which the task does not allow" >&2
	exit 1
fi

go build ./...

cat > table_hidden_test.go <<'EOF'
package table

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

// hReadAll reads every record of in with d and fails the test on error.
func hReadAll(t *testing.T, in string, d Dialect) [][]string {
	t.Helper()
	records, err := NewReader(strings.NewReader(in), d).ReadAll()
	if err != nil {
		t.Fatalf("ReadAll(%q): %v, want no error", in, err)
	}
	return records
}

// hEqual reports whether two record sets hold the same fields.
func hEqual(got, want [][]string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if len(got[i]) != len(want[i]) {
			return false
		}
		for j := range got[i] {
			if got[i][j] != want[i][j] {
				return false
			}
		}
	}
	return true
}

// hCheck reads in with d and compares the records with want.
func hCheck(t *testing.T, in string, d Dialect, want [][]string) {
	t.Helper()
	got := hReadAll(t, in, d)
	if !hEqual(got, want) {
		t.Fatalf("ReadAll(%q) = %q, want %q", in, got, want)
	}
}

// hCheckError reads in with d and requires the parse error want at line and
// column.
func hCheckError(t *testing.T, in string, d Dialect, want error, line, col int) {
	t.Helper()
	records, err := NewReader(strings.NewReader(in), d).ReadAll()
	if err == nil {
		t.Fatalf("ReadAll(%q) = %q, want the error %v", in, records, want)
	}
	if !errors.Is(err, want) {
		t.Fatalf("ReadAll(%q): %v, want one wrapping %v", in, err, want)
	}
	var perr *ParseError
	if !errors.As(err, &perr) {
		t.Fatalf("ReadAll(%q): %#v, want a *ParseError", in, err)
	}
	if perr.Line != line || perr.Column != col {
		t.Fatalf("ReadAll(%q): error at line %d, column %d, want line %d, column %d", in, perr.Line, perr.Column, line, col)
	}
}

// hWrite writes the records with d and returns the output.
func hWrite(t *testing.T, d Dialect, records ...[]string) string {
	t.Helper()
	var b bytes.Buffer
	w := NewWriter(&b, d)
	for _, record := range records {
		if err := w.Write(record); err != nil {
			t.Fatalf("Write(%q): %v, want no error", record, err)
		}
	}
	return b.String()
}

// TestHiddenDefaultDialect checks the dialect of the zero value and the
// characters a dialect may set.
func TestHiddenDefaultDialect(t *testing.T) {
	tests := []struct {
		name string
		in   string
		d    Dialect
		want [][]string
	}{
		{"comma", "a,b\n", Dialect{}, [][]string{{"a", "b"}}},
		{"quoted", "\"a,b\",c\n", Dialect{}, [][]string{{"a,b", "c"}}},
		{"semicolon", "a;b\n", Dialect{Delimiter: ';'}, [][]string{{"a", "b"}}},
		{"semicolon keeps commas", "a;b,c\n", Dialect{Delimiter: ';'}, [][]string{{"a", "b,c"}}},
		{"tab", "a\tb\n", Dialect{Delimiter: '\t'}, [][]string{{"a", "b"}}},
		{"single quote", "'a,b',c\n", Dialect{Quote: '\''}, [][]string{{"a,b", "c"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hCheck(t, tt.in, tt.d, tt.want)
		})
	}
}

// TestHiddenUnquotedFields checks plain lines, line endings and the lines that
// produce no record.
func TestHiddenUnquotedFields(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want [][]string
	}{
		{"one record", "a,b\n", [][]string{{"a", "b"}}},
		{"no final newline", "a,b", [][]string{{"a", "b"}}},
		{"one field", "x", [][]string{{"x"}}},
		{"empty input", "", nil},
		{"only a newline", "\n", nil},
		{"trailing crlf", "a,b\r\nc,d\n", [][]string{{"a", "b"}, {"c", "d"}}},
		{"crlf-only line", "\r\n", nil},
		{"lone cr", "a\rb\n", [][]string{{"a\rb"}}},
		{"cr at end of input", "a\r", [][]string{{"a\r"}}},
		{"cr before the newline", "a\r\n", [][]string{{"a"}}},
		{"empty fields", "a,,\n", [][]string{{"a", "", ""}}},
		{"two empty fields", ",\n", [][]string{{"", ""}}},
		{"blank line", "a\n\nb\n", [][]string{{"a"}, {"b"}}},
		{"blank crlf line", "a\r\n\r\nb\n", [][]string{{"a"}, {"b"}}},
		{"spaces are a field", " \n", [][]string{{" "}}},
		{"spaces keep their records", " \n \n", [][]string{{" "}, {" "}}},
		{"trailing empty field", "a,\n", [][]string{{"a", ""}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hCheck(t, tt.in, Dialect{}, tt.want)
		})
	}
}

// TestHiddenQuotedFields checks the quoted fields of the default dialect.
func TestHiddenQuotedFields(t *testing.T) {
	tests := []struct {
		name string
		in   string
		d    Dialect
		want [][]string
	}{
		{"delimiter inside", "\"a,b\",c\n", Dialect{}, [][]string{{"a,b", "c"}}},
		{"doubled quote", "\"a\"\"b\"\n", Dialect{}, [][]string{{`a"b`}}},
		{"quote as data", "\"\"\"a\"\"\"\n", Dialect{}, [][]string{{`"a"`}}},
		{"one quote", "\"\"\"\"\n", Dialect{}, [][]string{{`"`}}},
		{"newline inside", "\"a\nb\"\n", Dialect{}, [][]string{{"a\nb"}}},
		{"crlf inside", "\"a\r\nb\"\n", Dialect{}, [][]string{{"a\r\nb"}}},
		{"comment rune inside", "\"a\n#b\"\n", Dialect{Comment: '#'}, [][]string{{"a\n#b"}}},
		{"delimiter inside a semicolon field", "\"a;b\";c\n", Dialect{Delimiter: ';'}, [][]string{{"a;b", "c"}}},
		{"empty quoted field", "\"\",x\n", Dialect{}, [][]string{{"", "x"}}},
		{"only an empty quoted field", "\"\"\n", Dialect{}, [][]string{{""}}},
		{"quoted field then eof", "\"a\"", Dialect{}, [][]string{{"a"}}},
		{"quoted field then crlf", "\"a\"\r\n", Dialect{}, [][]string{{"a"}}},
		{"unicode", "\"héllo, wörld\",x\n", Dialect{}, [][]string{{"héllo, wörld", "x"}}},
		{"three lines", "\"a\nb\nc\"\n", Dialect{}, [][]string{{"a\nb\nc"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hCheck(t, tt.in, tt.d, tt.want)
		})
	}
}

// TestHiddenTrimLeadingSpace checks the trimming of the spaces before a field.
func TestHiddenTrimLeadingSpace(t *testing.T) {
	trim := Dialect{TrimLeadingSpace: true}
	t.Run("plain fields", func(t *testing.T) {
		hCheck(t, "  a , b \n", trim, [][]string{{"a ", "b "}})
	})
	t.Run("a tab is not a space", func(t *testing.T) {
		hCheck(t, " \ta\n", trim, [][]string{{"\ta"}})
	})
	t.Run("an empty field", func(t *testing.T) {
		hCheck(t, " ,b\n", trim, [][]string{{"", "b"}})
	})
	t.Run("a line of spaces", func(t *testing.T) {
		hCheck(t, "   \n", trim, [][]string{{""}})
	})
	t.Run("spaces before a quoted field", func(t *testing.T) {
		hCheck(t, "  \"a,b\"\n", trim, [][]string{{"a,b"}})
	})
	t.Run("a space after the closing quote", func(t *testing.T) {
		hCheckError(t, "  \"a\" ,b\n", trim, ErrTrailingText, 1, 6)
	})
	t.Run("without the trimming", func(t *testing.T) {
		hCheck(t, "  a , b \n", Dialect{}, [][]string{{"  a ", " b "}})
	})
}

// TestHiddenComments checks the lines the comment character makes.
func TestHiddenComments(t *testing.T) {
	comment := Dialect{Comment: '#'}
	tests := []struct {
		name string
		in   string
		d    Dialect
		want [][]string
	}{
		{"comment line", "#c\na,b\n", comment, [][]string{{"a", "b"}}},
		{"only a comment", "#\n", comment, nil},
		{"comment without a newline", "#c", comment, nil},
		{"two comments", "#a\n#b\n", comment, nil},
		{"comment after a record", "a,b\n#tail\n", comment, [][]string{{"a", "b"}}},
		{"comment between records", "a\n#c\nb\n", comment, [][]string{{"a"}, {"b"}}},
		{"hash in a field", "a#b\n", comment, [][]string{{"a#b"}}},
		{"hash after a delimiter", "a,#b\n", comment, [][]string{{"a", "#b"}}},
		{"hash in a quoted field", "\"a\n#b\"\n", comment, [][]string{{"a\n#b"}}},
		{"hash after spaces", "  #x\n", Dialect{Comment: '#', TrimLeadingSpace: true}, [][]string{{"#x"}}},
		{"no comment without the dialect", "#a\n", Dialect{}, [][]string{{"#a"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hCheck(t, tt.in, tt.d, tt.want)
		})
	}
}

// TestHiddenLazyQuotes checks the two shortcuts of LazyQuotes.
func TestHiddenLazyQuotes(t *testing.T) {
	lazy := Dialect{LazyQuotes: true}
	tests := []struct {
		name string
		in   string
		want [][]string
	}{
		{"bare quote is data", "a\"b\n", [][]string{{`a"b`}}},
		{"bare quote before a delimiter", "a\"b,c\n", [][]string{{`a"b`, "c"}}},
		{"quote inside a quoted field", "\"a\"b\"\n", [][]string{{`a"b`}}},
		{"doubled quote", "\"a\"\"b\"\n", [][]string{{`a"b`}}},
		{"normal quoted field", "\"a\",b\n", [][]string{{"a", "b"}}},
		{"closing quote at eof", "\"a\"", [][]string{{"a"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hCheck(t, tt.in, lazy, tt.want)
		})
	}
	t.Run("unterminated even lazily", func(t *testing.T) {
		hCheckError(t, "\"abc\n", lazy, ErrUnterminatedQuote, 1, 1)
	})
	t.Run("bare quote without lazy", func(t *testing.T) {
		hCheckError(t, "a\"b\n", Dialect{}, ErrBareQuote, 1, 2)
	})
	t.Run("trailing text without lazy", func(t *testing.T) {
		hCheckError(t, "\"a\"b\"\n", Dialect{}, ErrTrailingText, 1, 4)
	})
}

// TestHiddenParseErrorPositions checks the line and the column of every error.
func TestHiddenParseErrorPositions(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want error
		line int
		col  int
	}{
		{"bare quote", "a\"b\n", ErrBareQuote, 1, 2},
		{"bare quote after a unicode rune", "é\"b\n", ErrBareQuote, 1, 2},
		{"bare quote on the second line", "a,b\nc\"d\n", ErrBareQuote, 2, 2},
		{"bare quote after spaces", "  a\"b\n", ErrBareQuote, 1, 4},
		{"bare quote after a tab", "\ta\"b\n", ErrBareQuote, 1, 3},
		{"unterminated", "\"a", ErrUnterminatedQuote, 1, 1},
		{"unterminated across lines", "\"a\nb", ErrUnterminatedQuote, 1, 1},
		{"unterminated on the second line", "a,b\n\"x", ErrUnterminatedQuote, 2, 1},
		{"unterminated after a crlf", "a\r\n\"x", ErrUnterminatedQuote, 2, 1},
		{"unterminated after a newline", "a\n\"x", ErrUnterminatedQuote, 2, 1},
		{"trailing text", "\"a\"x\n", ErrTrailingText, 1, 4},
		{"trailing space", "\"a\" x\n", ErrTrailingText, 1, 4},
		{"trailing text in a later field", "a,\"b\"c\n", ErrTrailingText, 1, 6},
		{"trailing text on the second line", "a\n\"b\"c\n", ErrTrailingText, 2, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hCheckError(t, tt.in, Dialect{}, tt.want, tt.line, tt.col)
		})
	}
}

// TestHiddenParseErrorMessage checks the message of a ParseError.
func TestHiddenParseErrorMessage(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"a\"b\n", "table: line 1, column 2: bare quote in unquoted field"},
		{"\"a", "table: line 1, column 1: unterminated quoted field"},
		{"\"a\"x\n", "table: line 1, column 4: unexpected character after closing quote"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			_, err := NewReader(strings.NewReader(tt.in), Dialect{}).ReadAll()
			if err == nil {
				t.Fatalf("ReadAll(%q) returned no error, want %q", tt.in, tt.want)
			}
			if err.Error() != tt.want {
				t.Fatalf("ReadAll(%q): error %q, want %q", tt.in, err, tt.want)
			}
		})
	}
}

// TestHiddenReadIncremental checks that Read returns one record at a time and
// stops with io.EOF.
func TestHiddenReadIncremental(t *testing.T) {
	r := NewReader(strings.NewReader("a\n\nb\n"), Dialect{})
	var got [][]string
	for {
		record, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Read: %v, want no error", err)
		}
		got = append(got, record)
	}
	if want := [][]string{{"a"}, {"b"}}; !hEqual(got, want) {
		t.Fatalf("records = %q, want %q", got, want)
	}
	if _, err := r.Read(); err != io.EOF {
		t.Fatalf("Read after the end = %v, want io.EOF", err)
	}
}

// TestHiddenReadKeepsTheError checks that every later Read returns the error.
func TestHiddenReadKeepsTheError(t *testing.T) {
	r := NewReader(strings.NewReader("a\"b\n"), Dialect{})
	if _, err := r.Read(); !errors.Is(err, ErrBareQuote) {
		t.Fatalf("first Read: %v, want ErrBareQuote", err)
	}
	if _, err := r.Read(); !errors.Is(err, ErrBareQuote) {
		t.Fatalf("second Read: %v, want the same error", err)
	}
}

// TestHiddenReadAllPartial checks that ReadAll keeps the records read before
// the error.
func TestHiddenReadAllPartial(t *testing.T) {
	records, err := NewReader(strings.NewReader("a,b\n\"c\n"), Dialect{}).ReadAll()
	if !errors.Is(err, ErrUnterminatedQuote) {
		t.Fatalf("ReadAll: %v, want ErrUnterminatedQuote", err)
	}
	if want := [][]string{{"a", "b"}}; !hEqual(records, want) {
		t.Fatalf("records = %q, want %q", records, want)
	}
}

// TestHiddenWritePlainRecords checks the output of the records that need no
// quotes.
func TestHiddenWritePlainRecords(t *testing.T) {
	tests := []struct {
		name   string
		d      Dialect
		record []string
		want   string
	}{
		{"two fields", Dialect{}, []string{"a", "b"}, "a,b\n"},
		{"one field", Dialect{}, []string{"a"}, "a\n"},
		{"empty last field", Dialect{}, []string{"a", ""}, "a,\n"},
		{"empty first field", Dialect{}, []string{"", "b"}, ",b\n"},
		{"two empty fields", Dialect{}, []string{"", ""}, ",\n"},
		{"one empty field", Dialect{}, []string{""}, "\"\"\n"},
		{"no fields", Dialect{}, nil, "\n"},
		{"spaces are data", Dialect{}, []string{" a "}, " a \n"},
		{"semicolon", Dialect{Delimiter: ';'}, []string{"a", "b"}, "a;b\n"},
		{"tab", Dialect{Delimiter: '\t'}, []string{"a", "b"}, "a\tb\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hWrite(t, tt.d, tt.record); got != tt.want {
				t.Fatalf("wrote %q, want %q", got, tt.want)
			}
		})
	}
}

// TestHiddenWriteQuotesOnlyWhenNeeded checks the quoting of the writer.
func TestHiddenWriteQuotesOnlyWhenNeeded(t *testing.T) {
	tests := []struct {
		name   string
		d      Dialect
		record []string
		want   string
	}{
		{"delimiter", Dialect{}, []string{"a,b"}, "\"a,b\"\n"},
		{"quote", Dialect{}, []string{`a"b`}, "\"a\"\"b\"\n"},
		{"one quote", Dialect{}, []string{`"`}, "\"\"\"\"\n"},
		{"newline", Dialect{}, []string{"a\nb"}, "\"a\nb\"\n"},
		{"crlf", Dialect{}, []string{"a\r\nb"}, "\"a\r\nb\"\n"},
		{"cr", Dialect{}, []string{"a\r"}, "\"a\r\"\n"},
		{"space without the trimming", Dialect{}, []string{" a"}, " a\n"},
		{"space with the trimming", Dialect{TrimLeadingSpace: true}, []string{" a"}, "\" a\"\n"},
		{"trailing space with the trimming", Dialect{TrimLeadingSpace: true}, []string{"a "}, "a \n"},
		{"space in a later field with the trimming", Dialect{TrimLeadingSpace: true}, []string{"b", " a"}, "b,\" a\"\n"},
		{"comment in the first field", Dialect{Comment: '#'}, []string{"#x", "y"}, "\"#x\",y\n"},
		{"comment in a later field", Dialect{Comment: '#'}, []string{"a", "#b"}, "a,#b\n"},
		{"comment rune alone", Dialect{Comment: '#'}, []string{"#"}, "\"#\"\n"},
		{"hash without the comment dialect", Dialect{}, []string{"#x", "y"}, "#x,y\n"},
		{"delimiter inside a semicolon field", Dialect{Delimiter: ';'}, []string{"a;b"}, "\"a;b\"\n"},
		{"custom quote", Dialect{Quote: '\''}, []string{"it's"}, "'it''s'\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hWrite(t, tt.d, tt.record); got != tt.want {
				t.Fatalf("wrote %q, want %q", got, tt.want)
			}
		})
	}
}

// TestHiddenRoundTrip checks that reading back what the writer wrote yields
// the records that were written.
func TestHiddenRoundTrip(t *testing.T) {
	tests := []struct {
		name    string
		d       Dialect
		records [][]string
	}{
		{"plain", Dialect{}, [][]string{{"a", "b"}, {"c", "d"}}},
		{"one empty field", Dialect{}, [][]string{{""}}},
		{"empty fields", Dialect{}, [][]string{{"", ""}, {"a", "", "b"}}},
		{"delimiters", Dialect{}, [][]string{{"a,b", "c"}}},
		{"quotes", Dialect{}, [][]string{{`a"b`, `"`, `""`}}},
		{"line endings", Dialect{}, [][]string{{"a\nb", "c\rd", "e\r\nf"}}},
		{"spaces", Dialect{}, [][]string{{" a ", "a "}}},
		{"unicode", Dialect{}, [][]string{{"héllo", "wörld"}}},
		{"trimmed spaces", Dialect{TrimLeadingSpace: true}, [][]string{{" a", "b "}, {"", " "}, {"   "}}},
		{"comments", Dialect{Comment: '#'}, [][]string{{"#x", "y"}, {"a", "#b"}, {"#"}}},
		{"semicolon", Dialect{Delimiter: ';'}, [][]string{{"a;b", "c"}, {"d", "e"}}},
		{"tab", Dialect{Delimiter: '\t'}, [][]string{{"a\tb", "c"}}},
		{"single quote", Dialect{Quote: '\''}, [][]string{{"it's", "a'b"}}},
		{"everything", Dialect{Delimiter: '|', Quote: '\'', Comment: '~', TrimLeadingSpace: true}, [][]string{{"~x", " a|b", "it's", "'"}, {"", " "}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := hWrite(t, tt.d, tt.records...)
			got := hReadAll(t, out, tt.d)
			if !hEqual(got, tt.records) {
				t.Fatalf("round trip of %q wrote %q and read back %q", tt.records, out, got)
			}
		})
	}
}
EOF

go test ./...

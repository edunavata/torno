# An RFC 4180 reader and writer with a Dialect

The package `table`, split over `dialect.go`, `errors.go`, `reader.go` and
`writer.go`, is a stub: `Reader.Read` splits each line on the delimiter and
`Writer.Write` joins the fields with it. Quoting, comments, the trimming of
spaces and the errors of a malformed record are missing.

Turn it into a reader and a writer of RFC 4180 records that round-trip: for
every dialect and every set of records, reading back what the writer wrote
yields the same records. The parser and the writer are part of this module:
it must not import `encoding/csv`.

The exported API keeps its shape and its names; the hidden tests use them as
they are:

```go
type Dialect struct {
	Delimiter        rune
	Quote            rune
	Comment          rune
	TrimLeadingSpace bool
	LazyQuotes       bool
}

func NewReader(r io.Reader, d Dialect) *Reader
func (r *Reader) Read() ([]string, error)
func (r *Reader) ReadAll() ([][]string, error)

func NewWriter(w io.Writer, d Dialect) *Writer
func (w *Writer) Write(record []string) error

type ParseError struct {
	Line   int
	Column int
	Err    error
}

func (e *ParseError) Error() string
func (e *ParseError) Unwrap() error

var (
	ErrBareQuote         = errors.New("bare quote in unquoted field")
	ErrUnterminatedQuote = errors.New("unterminated quoted field")
	ErrTrailingText      = errors.New("unexpected character after closing quote")
)
```

## The dialect

- `Dialect.Delimiter` with the value zero means the comma `','`, `Dialect.Quote`
  with the value zero means the double quote `'"'`, and `Dialect.Comment` with
  the value zero means that no line is a comment. The reader and the writer use
  the same defaults, so `Dialect{}` is the comma-separated dialect.
- A delimiter, a quote and a comment character are one rune. None of them is
  ever `\r` or `\n`.

## Lines and records

- The input is a sequence of runes; `Column` counts runes, not bytes.
- `'\n'` ends a line. A `'\r'` that is immediately followed by a `'\n'` is part
  of that line ending; any other `'\r'` is an ordinary rune.
- A final line without a line ending is still a record.
- A line with no runes before its line ending produces no record.
- When `Comment` is not zero, a line whose first rune is `Comment` produces no
  record either. The comment rune is special only as the first rune of a line
  and only where a record starts: inside a quoted field, and after a delimiter,
  it is ordinary data.
- Records may have any number of fields; the reader never checks that two
  records have the same number of fields. `Read` returns a fresh slice for
  every record.
- A line that holds a field of spaces is not empty: with `TrimLeadingSpace` the
  line `"   \n"` is the record `[""]` and without it the record `["   "]`.

## Fields

- A record is one or more fields separated by the delimiter, so the line `",\n"`
  is the record `["", ""]` and the line `"a,,\n"` is `["a", "", ""]`.
- An unquoted field holds the runes up to the next delimiter, the next line
  ending or the end of the input. A `"\r\n"` is a line ending and no part of the
  field, while a lone `'\r'` is ordinary data: `"a\r\nb\n"` is `[["a"], ["b"]]`
  and `"a\rb\n"` is `[["a\rb"]]`, and `"x"` without a line ending is `[["x"]]`.
- With `TrimLeadingSpace` true, the ASCII spaces at the start of a field are
  dropped, a tab is not a space. `"  a , b \n"` is `[["a ", "b "]]`, `" \ta\n"`
  is `[["\ta"]]` and `" ,b\n"` is `[["", "b"]]`. Leading spaces are dropped
  before a quoted field too: `"  \"a,b\"\n"` is `[["a,b"]]`. Without
  `TrimLeadingSpace` the same input `" a , b \n"` is `[[" a ", " b "]]`.

## Quoted fields

- A field whose first rune (after the trimming above) is the quote is a quoted
  field. It ends at the closing quote, which is the first quote that is not
  followed by another quote; a doubled quote is one quote rune, so `"\"a\"\"b\"\n"`
  is `[["a\"b"]]` and `"\"\"\"\"\n"` is `[["\""]]`.
- Inside a quoted field the delimiter, the comment rune, `'\r'` and `'\n'` are
  ordinary data and the field may span lines: `"\"a,b\",c\n"` is `[["a,b",
  "c"]]`, `"\"a\nb\"\n"` is `[["a\nb"]]` and `"\"a\r\nb\"\n"` is `[["a\r\nb"]]`.
- After the closing quote only the delimiter, a line ending or the end of the
  input may come. Anything else is `ErrTrailingText`.
- The input ending inside a quoted field is `ErrUnterminatedQuote`, whatever
  follows the opening quote.

## Errors

- A malformed record is reported as a `*ParseError`. `Line` is the 1-based line
  of the input and `Column` the 1-based column of that line. `Error()` is
  `"table: line <line>, column <column>: <cause>"`, where `<cause>` is
  `Err.Error()`, so the input `"a\"b\n"` is
  `"table: line 1, column 2: bare quote in unquoted field"`. `Unwrap` returns
  `Err`, so `errors.Is` finds the cause and `errors.As` finds the `*ParseError`.
- `ErrBareQuote`: a quote rune in a field that did not start with a quote, with
  `LazyQuotes` false. The position is the quote itself, so `"a\"b"` fails at
  line 1, column 2 and `"a,b\nc\"d"` at line 2, column 2.
- `ErrUnterminatedQuote`: the input ends inside a quoted field. The position is
  the opening quote, so `"\"a\nb"` fails at line 1, column 1 and `"a,b\n\"x"`
  at line 2, column 1.
- `ErrTrailingText`: the rune after the closing quote of a quoted field. The
  input `"\"a\"x"` fails at line 1, column 4 and `"\"a\" x"` at line 1,
  column 4 too.
- `Read` returns `io.EOF` after the last record. After a `Read` that returned
  any other error, every later `Read` returns the same error again.
- `ReadAll` returns the records read before a `*ParseError` together with that
  error, and all records with a nil error otherwise.

## Lazy quotes

`LazyQuotes` is false by default; it takes two shortcuts:

- A quote rune in an unquoted field is ordinary data, so `"a\"b,c\n"` is
  `[["a\"b", "c"]]` instead of `ErrBareQuote`.
- Inside a quoted field, a quote that is not doubled ends the field only when
  the delimiter, a line ending or the end of the input follows; otherwise it is
  ordinary data and the field continues, so `"\"a\"b\"\n"` is `[["a\"b"]]`
  instead of `ErrTrailingText`.

The input ending inside a quoted field is `ErrUnterminatedQuote` with
`LazyQuotes` true as well.

## The writer

- `Write` writes one record and ends it with `'\n'`, whatever the line endings
  of the input the reader accepted were.
- Fields are separated by the delimiter. A field is quoted only when the
  reader would read it back differently, and inside the quotes every quote rune
  is doubled. A field is quoted when at least one of these holds:
  - it holds the delimiter, the quote, `'\r'` or `'\n'`;
  - `TrimLeadingSpace` is true and it starts with an ASCII space;
  - it is the first field of the record, `Comment` is not zero, and it starts
    with the comment rune.
- A record whose only field is empty is written as `""` with the quotes: an
  empty line produces no record, so the quotes are what keeps the record. A
  record with no fields at all writes only the line ending.
- The writer of the default dialect writes `["a", "b"]` as `"a,b\n"`,
  `["a,b"]` as `"\"a,b\"\n"`, `["a\"b"]` as `"\"a\"\"b\"\n"`, `["a\nb"]` as
  `"\"a\nb\"\n"`, `[""]` as `"\"\"\n"`, `["", ""]` as `",\n"` and `[]` as
  `"\n"`. With `TrimLeadingSpace` it writes `[" a"]` as `"\" a\"\n"` and
  `["a ", "b"]` as `"a ,b\n"`. With `Comment` `'#'` it writes `["#x", "y"]` as
  `"\"#x\",y\n"` and `["a", "#b"]` as `"a,#b\n"`.
- `Write` returns the error of the underlying writer.

## Round trip

For every dialect, reading back what the writer wrote has to yield the records
that were written, with two stated exceptions: the three errors above, and a
record with no fields, which `Write` turns into a line the reader skips. A
record with a single empty field is not such a case: the quoted `""` reads back
as `[""]`.

Examples of records that must survive the round trip in the default dialect:
`[["a", "b"]]`, `[["a,b"]]`, `[["a\"b"]]`, `[["a\nb"]]`, `[["a\r\nb"]]`,
`[["a\r"]]`, `[[" a", "a "]]` and `[[""]]`.

Keep the module building with `go build ./...` and add no dependencies.

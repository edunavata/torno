# A TOML subset decoder

`conf.go` and `value.go` hold a small reader for a flat list of
`key = value` lines. Replace the reader with a decoder for the TOML subset
described below.

The exported API keeps its shape and its name; the hidden tests use it as it
is:

```go
func Parse(data []byte) (map[string]any, error)
```

`Parse` decodes the document and returns its root table. The decoded values
are:

| TOML | Go |
| --- | --- |
| string | `string` |
| integer | `int64` |
| float | `float64` |
| boolean | `bool` |
| array | `[]any` |
| table, inline table | `map[string]any` |
| array of tables | `[]any` of `map[string]any` |

## The document

- A document is a sequence of lines separated by `\n`; the `\r` of a `\r\n`
  ending is ignored. Space and tab are the only whitespace.
- `#` starts a comment that runs to the end of the line. A `#` inside a string
  is an ordinary character. Blank lines and comment-only lines are ignored.
- Every statement is a `[table]` header, an `[[array of tables]]` header or a
  `key = value` pair. It starts at the beginning of a line, after optional
  whitespace, and it ends at the end of its line.
- Two kinds of value may span several lines: a multi-line string, and an array
  (whose newlines, and the comments on them, are insignificant).
- A header may be followed by whitespace and a comment only.
- A value may be followed by whitespace and a comment only.

## Keys

```
key   = part ( "." part )*        # whitespace around the dots is allowed
part  = bare | basic-string | literal-string
bare  = one or more of A-Z a-z 0-9 _ -
```

- A bare key is not empty; it may be all digits (`123 = 1` is valid).
- A quoted key is a basic string (escapes included) or a literal string. It
  may be empty: `"" = 1` defines the key `""`.
- A dotted key names a nested table: `a.b = 1` defines the table `a` and the
  key `b` in it, so `a.b = 1` and `a.c = 2` share one table `a`.

## Tables

- `[name]` defines the table at the dotted path `name`, from the root, and
  makes it the current table: every `key = value` after it belongs to that
  table until the next header. `[a.b]` defines `a.b` and creates `a` when it
  is missing.
- A table that a header created on its way is implicit, and a later header may
  define it: `[a.b]` followed by `[a]` is valid, and `a = 1` before it would
  not be.
- `[[name]]` adds one table to the array of tables at the path `name`, and
  makes the new table the current one. The first `[[name]]` creates the array
  with one element.
- A path that goes through an array of tables names the last element of the
  array: after `[[fruit]]` twice, `[fruit.physical]` and `[[fruit.varieties]]`
  act on the second element of `fruit`.

## Definitions and redefinitions

These are errors, and their message names the line of the second definition:

- The same key twice: `a = 1` then `a = 2`, `a.b = 1` then `a.b = 2`.
- A dotted key that runs through a value, or a value that runs through a
  table: `a = 1` then `a.b = 2`, and `a.b = 1` then `a = 2`.
- A name that is a table and an array of tables at the same time: `[a]`
  twice, `[[a]]` after `[a]`, `[a]` after `[[a]]`, and the same for an inner
  name, as in `[[a]]`, then `[a.b]`, then `[[a.b]]`.
- A table, or an array of tables, below a value: `[a]` after `a = 1`,
  `[a.b]` after `a = 1`, `[[a]]` after `a = 1`.

A key that is a dotted key closes the tables on its path to headers:

- `a.b = 1` then `[a]` is an error, and `a.b.c = 1` then `[a.b]` is an error.
- A header may still pass through them to define a new sub-table:
  `a.b.c = 1` then `[a.b.d]` is valid.
- A table defined by a header, `[a]`, may hold a dotted key: `[a]` then
  `b.c = 1` defines `a.b.c`.
- A table defined by an inline table is a value, so `a = {x = 1}` then
  `a.b = 2` and `a = {x = 1}` then `[a.b]` are errors.

## Strings

A basic string is `"..."` on one line. It understands the escapes `\b`, `\t`,
`\n`, `\f`, `\r`, `\"`, `\\`, `\uXXXX` (exactly four hexadecimal digits) and
`\UXXXXXXXX` (exactly eight). Any other escape is an error, and so is a code
point that is not a valid Unicode scalar value (a surrogate, or above
`10FFFF`, as in `"\uD800"` or `"\U00110000"`). A raw newline ends the string:
it is an error. Any other character, a tab and a `#` included, is literal.

A literal string is `'...'` on one line. It has no escapes: `\` is an ordinary
character, `'` ends it and a raw newline is an error.

A multi-line basic string is `"""..."""`; it ends at the first `"""`. One
newline immediately after the opening `"""` is trimmed; every other whitespace
character stays. It understands the escapes of a basic string, and one more:
when the last non-whitespace character of a line is a `\` that is followed by
a newline, that backslash, the whitespace after it, the newline and all the
whitespace up to the next non-whitespace character are removed. The whitespace
before the backslash is kept, and a continuation may directly follow another
one:

```
s = """one \
         two"""       # "one two"
s = """one\
         two"""       # "onetwo"
s = """one\
\
         two"""       # "onetwo"
```

A multi-line literal string is `'''...'''`; it ends at the first `'''`. It has
no escapes, so a `\` at the end of a line is an ordinary character and the
newline after it is kept. As in a multi-line basic string, one newline
immediately after the opening `'''` is trimmed.

## Numbers

Integers are `int64` and a value that does not fit is an error
(`-9223372036854775808` is valid, `9223372036854775808` is not). They are:

- decimal: `0` or a digit `1`-`9` followed by digits, so a leading zero is an
  error (`01` is not a number);
- hexadecimal `0x`, octal `0o` and binary `0b`, with the digits of `0x` in
  either case (`0xDEADBEEF`, `0o755`, `0b1010`);
- preceded by `+` or `-`, before any base (`-0b101` is -5);
- an underscore is allowed between two digits, nowhere else: `1_000`,
  `0xdead_beef` and `0o7_5_5` are valid, `1_`, `1__0`, `0x_1` and `0xG` are
  not.

Floats are `float64` and have a fraction, an exponent or both: `1.5`, `5e2`,
`1E5`, `1e+5`, `1e-5`, `6.02e23`. The integer part follows the rule of a
decimal integer, so `01.5` is an error. The fraction needs at least one digit
after the dot (`1.` is an error) and so does the exponent (`1e`, `1e+`). An
underscore is allowed between two digits of any part. A hexadecimal float
(`0x1p3`) is not part of the subset. The special values are `inf`, `+inf`,
`-inf`, `nan`, `+nan` and `-nan`, in that lower case; a case mismatch is an
error.

Booleans are `true` and `false`, in that lower case.

## Arrays

An array is `[` value `,` value ... `]`. It may be empty, an element may be
any value, an element may be another array, a comma may end the list and the
elements may be spread over several lines, with comments. Newlines and
comments between the elements are insignificant (`[]any{}` for an empty one).

## Inline tables

An inline table is `{ key = value, key = value }`, all on one line (a newline
inside it is an error). It may be empty, it holds no trailing comma, and its
keys follow the rules above, dotted keys included (`{a.b = 1}` is a table `a`
with the key `b`, and `{a.b = 1, a.c = 2}` shares that table). Its value is a
`map[string]any`.

## Errors

- A document that is not in the subset returns a non-nil error and a nil map.
  Every error message names the line as `line N`, with N 1-based and not
  followed by another digit, for example `conf: line 3: ...`.
- The line of an error is the line its statement starts on; for a definition
  that is repeated it is the line of the second one.

```
a = 1     # line 1
[a.b]     # line 2: an error, a is a value
```

Keep the module building with `go build ./...` and add no dependencies.

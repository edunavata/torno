# Merge several INI files

The `config` package of this module reads simple INI files: `parse.go` turns the
text of one file into sections, `errors.go` holds the error type and `merge.go`
holds `Config` and `Load`. `Load` reads only `paths[0]` today; the loop over the
paths, the merge and the error reporting are missing.

```go
func Load(paths ...string) (Config, error)

func (c Config) Get(section, key string) (string, bool)
func (c Config) Section(name string) map[string]string
func (c Config) Sections() []string

type SyntaxError struct {
	File string
	Line int
	Msg  string
}
```

Make `Load` read every file in `paths`, in that order, and return the merged
configuration. `Config` and its accessors keep the behaviour they have now:
`Get` returns the value and whether the key is present, `Section` returns a copy
of the keys of a section or nil when the section is unknown, and `Sections`
returns the section names sorted.

## File syntax

- A file is split into lines on `\n` and a trailing `\r` at the end of a line is
  ignored, so a CRLF file parses like an LF one.
- The spaces around a line are trimmed first. A line that is empty after that,
  or whose first character is `;` or `#`, is a comment and is skipped.
- A comment may also follow a value on the same line: outside quotes, `;` or `#`
  starts a comment when it is the first character of the value or is preceded by
  a space or a tab. So `list = 1 ; 2` has the value `1`, `a=1;2` has the value
  `1;2` and `url = http://host/#frag` keeps `http://host/#frag`.
- A value whose first non-space character is `"` or `'` is quoted. It ends at the
  matching unescaped quote and the quotes are not part of the value. Inside it a
  backslash before the quote that opened the value, or before another backslash,
  is that character: `"say \"hi\""` is `say "hi"`, `'it\'s'` is `it's` and
  `"a\\b"` is `a\b`. A backslash before any other character is kept as it is.
  The `;` and `#` rule does not apply inside the quotes.
- Only spaces and tabs, and then an optional comment, may follow the closing
  quote: `a = "x" ; c` has the value `x`, while `a = "x" y` is a syntax error.
  A quoted value that is never closed (`a = "x`) is a syntax error too.
- `[name]` is a section header. The spaces inside the brackets are trimmed, so
  `[ spaced ]` is the section `spaced`. Nothing may follow the closing `]`, not
  even a comment.
- Every other line is `key = value`: the first `=` separates the key from the
  value, and both are trimmed of surrounding spaces. The value may be empty
  (`empty =`) or hold more `=` (`tag = a=b`).
- A line that is none of the above is a syntax error: a key without `=` (`bad`),
  an empty key (`= v`), an unclosed header (`[x`), text after the closing `]`
  (`[x] trailing`), an empty section name (`[]`), an unclosed quote (`a = "x`)
  or text after the closing quote (`a = "x" y`).

## Merging

- `Load(paths...)` reads the paths in the order it is given them. For a section
  and a key, the last file that sets them wins; a key or a section that only the
  earlier files have is kept.
- Keys that appear before the first section header belong to the global section
  `""`, which exists only when at least one such key appears. It merges like any
  other section.
- Keys are case-insensitive: `Addr` and `addr` are the same key. It keeps the
  case of its first occurrence in the order the files are read and, inside one
  file, in the order the lines appear; the value is the one of the last
  occurrence. `Get` finds a key whatever the case of its argument, and `Section`
  returns the keys with the case they are kept with. Section names are
  case-sensitive: `Server` and `server` are different sections.
- A section header may appear more than once, in the same file or in several
  files: its keys accumulate. A key repeated inside a file keeps its last value.
- A section that appears only as a header exists with no keys.
- `Load()` without paths returns an empty configuration and no error.

## Includes

- A line `include = path` in the global section is a directive, not a key; the
  key is `include` whatever its case. The same line inside another section is an
  ordinary key named `include`. The value follows the value rules above, so it
  may be quoted and may be followed by a comment.
- The path is resolved relative to the directory of the file that holds the
  directive; an absolute path is used as it is. Paths are compared after
  `filepath.Clean`, so `a.ini` and `./a.ini` are the same file.
- The named file is loaded as if it came before the file that includes it: for
  the same section and key the keys of the including file override the keys of
  the included one. Several includes are merged in the order of their directives.
- Reaching a file that is being loaded again is a cycle. `Load` returns an error
  that is not a `*SyntaxError` and whose message names the files of the cycle,
  from the repeated file back to it, joined by ` -> `, for example
  `include cycle: a.ini -> b.ini -> a.ini`. A file that is included twice
  without a cycle, from two files that are not being loaded one through the
  other, is not a cycle: it is simply read twice.
- A file named by an include that cannot be read is reported like any other
  unreadable file: the error names the resolved path and wraps the cause.

## Errors

- A malformed line is reported as a `*SyntaxError` (get it with `errors.As`)
  whose `File` is the path the file was read from (the path as it was passed to
  `Load`, the resolved path for an included file), whose `Line` is the 1-based
  number of the line in that file counted over every line, comments and blank
  ones included, and whose `Msg` is a short description. `Error()` returns
  `file:line: msg`, so a failure at line 7 of `bad.ini` reads `bad.ini:7: ...`.
- The files are read one after the other and `Load` returns the first error: a
  malformed earlier file is reported before any later file is read.
- A file that cannot be read is not a `*SyntaxError`: the error must name the
  file and wrap the cause (`fmt.Errorf` with `%w`).

`config_test.go` passes today and must keep passing.

Keep the module building with `go build ./...` and add no dependencies.

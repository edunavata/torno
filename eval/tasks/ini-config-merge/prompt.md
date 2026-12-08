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
- A comment only starts at the beginning of a line. Elsewhere `;` and `#` are
  ordinary characters of a value: `url = http://host/#frag` has the value
  `http://host/#frag` and `list = 1 ; 2` has the value `1 ; 2`.
- `[name]` is a section header. The spaces inside the brackets are trimmed, so
  `[ spaced ]` is the section `spaced`. Nothing may follow the closing `]`, not
  even a comment.
- Every other line is `key = value`: the first `=` separates the key from the
  value, and both are trimmed of surrounding spaces. The value may be empty
  (`empty =`) or hold more `=` (`tag = a=b`).
- A line that is none of the above is a syntax error: a key without `=` (`bad`),
  an empty key (`= v`), an unclosed header (`[x`), text after the closing `]`
  (`[x] trailing`) or an empty section name (`[]`).

## Merging

- `Load(paths...)` reads the paths in the order it is given them. For a section
  and a key, the last file that sets them wins; a key or a section that only the
  earlier files have is kept.
- Keys that appear before the first section header belong to the global section
  `""`, which exists only when at least one such key appears. It merges like any
  other section.
- Section names and keys are case-sensitive: `Server` and `server`, `Addr` and
  `addr` are different.
- A section header may appear more than once, in the same file or in several
  files: its keys accumulate. A key repeated inside a file keeps its last value.
- A section that appears only as a header exists with no keys.
- `Load()` without paths returns an empty configuration and no error.

## Errors

- A malformed line is reported as a `*SyntaxError` (get it with `errors.As`)
  whose `File` is the path exactly as it was passed to `Load`, whose `Line` is
  the 1-based number of the line in that file counted over every line, comments
  and blank ones included, and whose `Msg` is a short description. `Error()`
  returns `file:line: msg`, so a failure at line 7 of `bad.ini` reads
  `bad.ini:7: ...`.
- The files are read one after the other and `Load` returns the first error: a
  malformed earlier file is reported before any later file is read.
- A file that cannot be read is not a `*SyntaxError`: the error must name the
  file and wrap the cause (`fmt.Errorf` with `%w`).

`config_test.go` passes today and must keep passing.

Keep the module building with `go build ./...` and add no dependencies.

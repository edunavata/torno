# Path globbing for the glob package

The package `glob` in the root of the module matches a name against a pattern
with `Match(pattern, name string) bool`. Today only `*` is implemented and it
matches any sequence of bytes, separators included.

Implement path globbing. Keep `Match` with exactly that signature and keep the
package name `glob`: the tests call it. Add a way to report a malformed pattern
once, before matching:

```go
// Compile parses pattern and returns it ready to match names.
func Compile(pattern string) (*Pattern, error)

// Match reports whether name matches the pattern.
func (p *Pattern) Match(name string) bool
```

`Match(pattern, name)` is `Compile` followed by `Pattern.Match`, and returns
false when `Compile` fails. Compiling a pattern once and matching many names
with it must work. The rest of the package is yours to organize.

Matching is byte by byte: a pattern and a name are sequences of bytes, and `?`,
a class and a range in a class all work on one byte.

## Separators and segments

`/` is the separator and no wildcard ever matches it. A pattern and a name are
split on `/` into segments that are matched one by one; a pattern and a name
with a different number of segments only match when `**` makes up the
difference. The empty name is one empty segment, so `Match("", "")` is true and
`Match("*", "")` is true.

## Within one segment

- `*` matches zero or more bytes, never `/`. Consecutive stars in a segment are
  the same as one: `a**b` is `a*b`.
- `?` matches exactly one byte, never `/`.
- `[abc]` matches one byte of the set, `[a-z]` one byte of the inclusive range
  (compared as bytes) and `[!abc]` one byte that is not in the set; `[!a-z]` is
  the negated range.
- A class ends at the first unescaped `]`. `[]` and `[!]` are malformed: an
  empty class is an error, so `[]a]` is malformed too, because its class ends
  at the first `]` and holds nothing.
- Inside a class the members are read left to right:
  - `\` followed by a byte: that byte is a literal member and is never a range
    bound, so `[\]a]` holds `]` and `a`, and `[a\-z]` holds `a`, `-` and `z`.
  - a byte `x` followed by `-` and a byte `y`, where `y` is neither `]` nor
    `\`: the inclusive range `x`-`y`. A range whose first byte is greater than
    its last one, as in `[z-a]`, is malformed.
  - any other byte that is not `]`: a literal member. So `[a-]` holds `a` and
    `-`, and `[-a]` holds `-` and `a`.
- `\` escapes the next byte: it is matched literally, so `\*` matches a `*`,
  `\?` a `?`, `\[` a `[`, `\\` a `\` and `\a` an `a`. A `\` with no byte after
  it is malformed.

## `**` and the leading dot

- `**` is special only when it is a whole segment: it matches zero or more
  whole segments. `a/**/b` matches `a/b`, `a/x/b` and `a/x/y/b`; `a/**` matches
  `a` and `a/b`; `**/b` matches `b` and `a/b`.
- A segment that is not exactly `**` uses the rules above, so `a**/b` is
  `a*/b` and the segment `***` is `*`.
- `**` never matches an empty segment, so `a/**/b` does not match `a//b`, and
  never a segment that starts with a dot (see below).
- A name segment that starts with `.` is only matched by a pattern segment
  whose first element is a literal dot. `*`, `?`, a class and `**` never match
  such a segment: `.x` is matched by `.*`, by `\.x` and by `.x`, but not by
  `*`, `?x`, `[.]x`, `[!a]x` or `**`. The rule looks at the first byte of the
  segment, so the segment `.` follows it too.

## Examples

- `Match("*.go", "main.go")` is true and `Match("*.go", "a/main.go")` is false.
- `Match("a/**/b", "a/b")` is true and `Match("a/**/b", "a/.x/b")` is false.
- `Match("[!a-z]1", "A1")` is true and `Match("[!a-z]1", "m1")` is false.
- `Match("\\*", "*")` is true and `Match("\\*", "a")` is false.
- `Compile("[a-")` returns an error and `Match("[a-", "a")` is false.

Keep the module building with `go build ./...` and add no dependencies.

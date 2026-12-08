# Unified diff

The package `diff`, spread over `diff.go`, `lines.go`, `unified.go` and
`apply.go`, compares two texts line by line. Today it only reports whether they
differ; the unified diff writer and the applier of a patch are stubs. Write
them.

The exported API keeps its shape and its names; the hidden tests use them as
they are:

```go
const DefaultContext = 3

var ErrMismatch error // errors.New("hunk does not match the original")

func Differs(original, updated string) bool // unchanged

func Unified(original, updated string) string
func UnifiedContext(original, updated string, context int) string
func Apply(original, patch string) (string, error)
```

`Unified(x, y)` is `UnifiedContext(x, y, DefaultContext)`. The tests pass a
context of 0 or more.

## Lines

A text is broken into lines at each `\n`:

- a line holds the characters up to and including its newline;
- the last line of a text that does not end with a newline holds the
  characters after the previous newline and has no newline itself;
- the empty text has no lines.

A line is compared with its newline, as part of the text it comes from: the
line `b` of `a\nb` is not equal to the line `b` of `a\nb\n`.

## The diff

The diff of two texts is a shortest edit script: the lines that are both in
the original and in the updated text, in order, are a longest common
subsequence of the two line sequences, so the number of removed plus added
lines is the smallest possible. A line-based Myers diff is one way to get it.
Where more than one shortest edit script exists, the result is not
constrained; the checks only use texts where the shortest edit script is
unique.

Within a run of changed lines, the removed lines are written first, in the
order of the original text, then the added lines, in the order of the updated
text. So `b\nc\n` becoming `X\nY\n` is written `-b`, `-c`, `+X`, `+Y`, never
`-b`, `+X`, `-c`, `+Y`.

## Hunks

A hunk holds a run of changed lines, up to `context` unchanged lines before
them and up to `context` unchanged lines after them. A hunk never reaches
past the first or the last line of either text.

Two runs of changed lines share one hunk when at most `2*context` unchanged
lines lie between them, and the unchanged lines between them are written as
context lines of that hunk. With more than `2*context` unchanged lines
between them they are two hunks, written in order, one after the other.

## Hunk headers

Every hunk starts with a header:

```
@@ -a,b +c,d @@
```

- `b` is the number of hunk lines that come from the original text (its
  context and removed lines) and `d` the number that come from the updated
  text (its context and added lines).
- When `b` is 1, `,b` is left out of the header; the same for `d`. So a
  one-line replacement of the first line is `@@ -1 +1 @@`, and a hunk whose
  original range holds one line while its updated range holds two is
  `@@ -2 +2,2 @@`.
- A count of 0 is written as it is: a hunk with no original line is
  `-a,0` and a hunk with no updated line is `+c,0`.
- With a count greater than 0, the number is the number of the first line of
  that range, counted from 1 in that text.
- With a count of 0, the number is the number of lines that come before the
  hunk in that text, which is 0 when the hunk is at the very start. Inserting
  `c` and `d` at the end of `a\nb\n` is `@@ -2,0 +3,2 @@` with a context of
  0, and inserting `a` at the start of `b\nc\n` is `@@ -0,0 +1 @@`.

## Hunk lines

Every line of both texts appears in the hunks once:

- ` ` before a line that is in both texts (context);
- `-` before a line of the original text that the updated text does not have;
- `+` before a line that the updated text has and the original does not.

Every hunk line ends with a newline, then the next one follows.

## No newline at end of file

When a line that appears in a hunk has no newline at the end of the text it
comes from, its hunk line still ends with a newline and the following line of
the output is, exactly:

```
\ No newline at end of file
```

which also ends with a newline. This marker comes right after the ` `, `-` or
`+` line it belongs to, so a line without a newline is never the same line as
one with a newline.

## The output

`Unified` and `UnifiedContext` return the hunks one after another: for each
one its header line and its lines. There are no `---` and `+++` file headers
and no other line. When the two texts are equal the output is the empty
string.

## Examples

`original = "1\n2\n3\n4\n5\n6\n7\n8\n9\n"` with `5` replaced by `five`, with
the default context:

```
@@ -2,7 +2,7 @@
 2
 3
 4
-5
+five
 6
 7
 8
```

The same nine lines with a context of 0:

```
@@ -5 +5 @@
-5
+five
```

`a\nb\n` becoming `a\nb\nc\nd\n` with a context of 0:

```
@@ -2,0 +3,2 @@
+c
+d
```

Two changes of `a\nb\nc\nd\ne\nf\n` (`b` and `f`), with a context of 1, are
two hunks:

```
@@ -1,3 +1,3 @@
 a
-b
+B
 c
@@ -5,2 +5,2 @@
 e
-f
+F
```

The same two changes with a context of 2 are one hunk, because the three
unchanged lines between them are at most `2*context`:

```
@@ -1,6 +1,6 @@
 a
-b
+B
 c
 d
 e
-f
+F
```

`a\nb` becoming `a\nc`:

```
@@ -1,2 +1,2 @@
 a
-b
\ No newline at end of file
+c
\ No newline at end of file
```

`x\nb` becoming `x\nb\nz` (in each text the last line has no newline):

```
@@ -1,2 +1,3 @@
 x
-b
\ No newline at end of file
+b
+z
\ No newline at end of file
```

`1\n2\n3\n` becoming `2\n3\n1\n`, a shortest edit script of one removal and
one addition rather than a rewrite of the three lines:

```
@@ -1,3 +1,3 @@
-1
 2
 3
+1
```

## Apply

`Apply(original, patch)` applies a patch to a text and returns the result.

```
@@ -2 +2 @@
-two
+TWO
@@ -5,2 +5,2 @@
 five
-six
+SIX
```

applied to `one\ntwo\nthree\nfour\nfive\nsix\n` gives
`one\nTWO\nthree\nfour\nfive\nSIX\n`.

- The patch holds hunk headers and hunk lines only, the ones `Unified` writes.
  Both `,1` and the bare number are accepted for a range of one line.
- Each hunk is applied at the position in the original text that its header
  names.
- The lines of a hunk that come from the original text (` ` and `-` lines)
  must be equal, in order, to the lines of the original text at that position.
  When they are not, the hunk does not apply and `Apply` returns an error.
- The result is the original text in which, for every hunk, the lines that
  come from the original are replaced by the lines of the hunk that come from
  the updated text.
- A hunk line followed by `\ No newline at end of file` has no newline in the
  text it is written to.
- An empty patch returns the original text unchanged and no error.
- A patch that does not follow the format, whose header is not a hunk header,
  whose counts do not match the lines of its body, or that holds a line
  without a prefix or a marker without a line before it, is an error.
- The error of a hunk that does not apply wraps `ErrMismatch`, so
  `errors.Is(err, ErrMismatch)` is true, and its message names the hunk by its
  1-based number in the patch, for example `diff: hunk 2: hunk does not match
  the original`. Whenever `Apply` returns an error its result is the empty
  string.

For every two texts, `Apply(original, Unified(original, updated))` is
`updated`, and the same holds with `UnifiedContext` for any context.

Keep the module building with `go build ./...` and add no dependencies.

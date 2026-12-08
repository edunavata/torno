# Wrap text to a display width

The package `wrap`, over `wrap.go`, `width.go` and `opts.go`, has a `Wrap`
that splits on spaces counting bytes. Complete it.

`width.go` and `opts.go` are provided and correct: `RuneWidth(r rune) int`
returns the number of columns `r` occupies (0 for a combining mark, 2 for an
East Asian wide or fullwidth rune, 1 otherwise) from the tables in `width.go`,
and `StringWidth(s string) int` is the sum over its runes. The exported API
keeps its shape and its names; the hidden tests use them as they are:

```go
const DefaultTabWidth = 8

type Opts struct {
	Indent    string // prefix of the first line of an input line
	Hanging   string // extra prefix of the continuation lines
	TabWidth  int    // tab stop in columns; <= 0 means DefaultTabWidth
	BreakLong bool   // break words wider than the available width
	Justify   bool   // spread extra spaces but on the last line of a paragraph
}

func Wrap(s string, width int, opts Opts) string
```

`Wrap` returns the output lines joined with `"\n"`; it never adds or removes a
newline at the end of the text. A line is a paragraph of its own: every input
line is wrapped independently, and the last output line of an input line is
"the last line of a paragraph".

## Width

- A line's width is the number of columns it occupies, that is
  `StringWidth(line)`. A combining mark adds nothing; an East Asian wide or
  fullwidth rune counts as 2.
- `width` is the total budget of an output line, prefix (`Indent` or
  `Indent` followed by `Hanging`) included.
- A `width` of 0 or less removes the limit: every non-blank input line becomes
  one output line, prefixed with `Indent`, with its tabs expanded, its leading
  and trailing spaces removed and its interior spaces kept. `Justify` has no
  effect then.
- The available width of a line is `width` minus the width of its prefix. When
  it is not positive, every word starts a line of its own (`BreakLong` cannot
  break a word into pieces narrower than one column, so words are not broken).

## Tabs

- Every tab is replaced before wrapping by the spaces that reach the next tab
  stop: a tab at column `c` becomes `TabWidth - c%TabWidth` spaces, where `c`
  is the display width of the text before it on the same input line. The
  column starts at 0 and a newline resets it to 0. `TabWidth` not positive
  means `DefaultTabWidth`.
- The expanded spaces are ordinary spaces from then on: they are kept in the
  output and they count toward the width.

## Lines, words and gaps

- Split the text on `"\n"`. An existing newline is kept: it separates two
  input lines, which are wrapped separately.
- A blank input line (empty, or only spaces and tabs) becomes an empty output
  line. Leading and trailing blank lines are kept too.
- On a non-blank line, remove its leading and trailing spaces. The text left
  is a sequence of words, maximal runs of non-space characters, separated by
  gaps, the runs of one or more spaces between them. A gap is kept in the
  output whenever the two words it separates stay on the same line, and it
  counts toward the width; the gap that a line break falls on is dropped, so
  no output line has trailing spaces.

## Wrapping

Words are packed greedily: a word goes on the current line when the line so
far, plus the gap before the word, plus the word fits the available width, and
otherwise it starts the next line. A line never starts with a gap.

- `BreakLong` handles a word wider than the available width. With it, the word
  is split into pieces no wider than the available width, one piece per line,
  starting on the current line when that line is empty. A break never falls
  inside a rune, and a combining mark stays with the rune before it; a rune
  wider than the available width goes alone on a line. Without `BreakLong` the
  word stays whole and its line overflows by its excess.

## Indent and hanging indent

- The first output line of an input line is prefixed with `Indent`; every
  continuation line with `Indent` followed by `Hanging`. Both count toward the
  width.

## Justify

- With `Justify`, every output line of a paragraph that has at least two words
  and is not the last one is stretched to the full `width`: the extra spaces
  needed are shared as evenly as possible over the gaps, the leftmost gaps
  taking one more space each when the extra does not divide evenly. The base
  of a gap is what the input had there, a single space or the spaces a tab
  expanded to. A line of one word, a line that already fills the width, and
  the last line of a paragraph are left alone.

## Examples

- `Wrap("the quick brown fox jumps over the lazy dog", 10, Opts{})` is
  `"the quick\nbrown fox\njumps over\nthe lazy\ndog"`.
- `Wrap("日本語 go", 6, Opts{})` is `"日本語\ngo"`, because `日本語` is 6
  columns wide.
- `Wrap("e\u0301e\u0301 x", 4, Opts{})` is `"e\u0301e\u0301 x"`, and with
  width 3 it is `"e\u0301e\u0301\nx"`, because each `e` with its combining
  acute is 1 column.
- `Wrap("go abcdefghij go", 5, Opts{})` is `"go\nabcdefghij\ngo"`;
  with `Opts{BreakLong: true}` it is `"go\nabcde\nfghij\ngo"`.
- `Wrap("one two\n\nthree", 20, Opts{})` is `"one two\n\nthree"`, and
  `Wrap("one two\nthree four", 20, Opts{})` is `"one two\nthree four"`.
- `Wrap("alpha beta gamma", 14, Opts{Indent: "> ", Hanging: "  "})` is
  `"> alpha beta\n>   gamma"`.
- `Wrap("a  b   ", 10, Opts{})` is `"a  b"`, and
  `Wrap("a\tb", 20, Opts{TabWidth: 4})` is `"a   b"` while
  `Wrap("a\tb", 20, Opts{})` is `"a       b"`.
- `Wrap("the quick brown fox jumps over", 16, Opts{Justify: true})` is
  `"the  quick brown\nfox jumps over"`, and
  `Wrap("the quick brown", 10, Opts{Justify: true})` is
  `"the  quick\nbrown"`: the last line of the paragraph is not stretched.

Keep the module building with `go build ./...` and add no dependencies.

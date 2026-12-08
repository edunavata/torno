package wrap

// DefaultTabWidth is the tab stop, in columns, that Wrap uses when
// Opts.TabWidth is not positive.
const DefaultTabWidth = 8

// Opts controls how Wrap lays the text out.
type Opts struct {
	// Indent is the prefix of the first line of every input line.
	Indent string

	// Hanging is the extra prefix of the continuation lines of an input line.
	// A continuation line is prefixed with Indent followed by Hanging.
	Hanging string

	// TabWidth is the distance, in columns, between tab stops: a tab is
	// expanded to the spaces that reach the next tab stop. A value that is not
	// positive means DefaultTabWidth.
	TabWidth int

	// BreakLong breaks a word wider than the available width instead of
	// letting it overflow.
	BreakLong bool

	// Justify spreads the extra spaces needed to fill a line over every line
	// of a paragraph but its last one.
	Justify bool
}

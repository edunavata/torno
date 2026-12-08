package table

import (
	"io"
	"strings"
)

// Reader reads records from a delimiter-separated table.
type Reader struct {
	src io.Reader
	d   Dialect

	loaded bool
	lines  []string
	err    error
}

// NewReader returns a Reader that reads records from r with the dialect d.
func NewReader(r io.Reader, d Dialect) *Reader {
	return &Reader{src: r, d: d}
}

// Read returns the next record, or io.EOF when the input is exhausted. After
// an error every later call returns the same error.
func (r *Reader) Read() ([]string, error) {
	// TODO(T217): quotes, comments, trimming, CRLF, the comment
	// character and the errors of a malformed record are missing.
	if !r.loaded {
		r.loaded = true
		data, err := io.ReadAll(r.src)
		if err != nil {
			r.err = err
		}
		text := strings.TrimSuffix(string(data), "\n")
		if text != "" {
			r.lines = strings.Split(text, "\n")
		}
	}
	if r.err != nil {
		return nil, r.err
	}
	if len(r.lines) == 0 {
		return nil, io.EOF
	}
	line := r.lines[0]
	r.lines = r.lines[1:]
	return strings.Split(line, string(r.d.delimiter())), nil
}

// ReadAll reads every record. On error it returns the records read before the
// error together with that error.
func (r *Reader) ReadAll() ([][]string, error) {
	var records [][]string
	for {
		record, err := r.Read()
		if err == io.EOF {
			return records, nil
		}
		if err != nil {
			return records, err
		}
		records = append(records, record)
	}
}

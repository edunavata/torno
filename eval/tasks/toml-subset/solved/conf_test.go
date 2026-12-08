package conf

import (
	"reflect"
	"testing"
)

// TestParseValues reads a few pairs of every kind the reader knows.
func TestParseValues(t *testing.T) {
	got, err := Parse([]byte("name = \"torno\"\nport = 8080\nratio = 0.5\non = true\n"))
	if err != nil {
		t.Fatalf("Parse: %v, want no error", err)
	}
	want := map[string]any{
		"name":  "torno",
		"port":  int64(8080),
		"ratio": 0.5,
		"on":    true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse = %v, want %v", got, want)
	}
}

// TestParseSkipsComments checks that blank lines and comments are ignored.
func TestParseSkipsComments(t *testing.T) {
	got, err := Parse([]byte("# a comment\n\nname = \"torno\"\n"))
	if err != nil {
		t.Fatalf("Parse: %v, want no error", err)
	}
	want := map[string]any{"name": "torno"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse = %v, want %v", got, want)
	}
}

// TestParseErrors checks the errors of a line without a pair and of a repeated
// key.
func TestParseErrors(t *testing.T) {
	if _, err := Parse([]byte("name\n")); err == nil {
		t.Fatal("Parse of a line without '=' returned no error, want one")
	}
	if _, err := Parse([]byte("a = 1\na = 2\n")); err == nil {
		t.Fatal("Parse of a repeated key returned no error, want one")
	}
}

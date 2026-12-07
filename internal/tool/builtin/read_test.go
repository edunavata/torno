package builtin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeNumberedLines writes a file of n lines "line i".
func writeNumberedLines(t *testing.T, path string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestReadUnguidedTruncation covers reads with no offset, limit or symbol: a
// file of more than unguidedReadLines lines is cut to its first
// unguidedReadLines lines and gets a hint naming outline, symbol and
// offset/limit, while 200 lines or fewer and any guided call are untouched.
func TestReadUnguidedTruncation(t *testing.T) {
	root := t.TempDir()
	writeNumberedLines(t, filepath.Join(root, "f200.txt"), 200)
	writeNumberedLines(t, filepath.Join(root, "sub", "f201.txt"), 201)
	writeNumberedLines(t, filepath.Join(root, "f500.txt"), 500)

	const hint201 = "[file has 201 lines; call outline sub/f201.txt to list its symbols, read with symbol=<name>, or pass offset/limit]"

	tests := []struct {
		name       string
		in         string
		wantLines  int
		wantHint   string
		wantMarker string
	}{
		{"unguided 201", `{"path":"sub/f201.txt"}`, 200, hint201, ""},
		{"200 lines", `{"path":"f200.txt"}`, 200, "", ""},
		{"offset 1", `{"path":"f500.txt","offset":1}`, 500, "", ""},
		{"limit 300", `{"path":"f500.txt","limit":300}`, 300, "", "[truncated: 300 of 500 lines"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, NewRead(root, nil), tt.in)
			if res.IsError {
				t.Fatalf("got %+v", res)
			}
			// Every numbered line has exactly one tab; the markers have none.
			if n := strings.Count(res.Content, "\t"); n != tt.wantLines {
				t.Errorf("got %d numbered lines want %d:\n%s", n, tt.wantLines, res.Content)
			}
			last := fmt.Sprintf("%6d\tline %d", tt.wantLines, tt.wantLines)
			if !strings.Contains(res.Content, last) {
				t.Errorf("missing %q in:\n%s", last, res.Content)
			}
			if got := strings.Contains(res.Content, "[file has"); got != (tt.wantHint != "") {
				t.Errorf("hint present = %v, want %v:\n%s", got, tt.wantHint != "", res.Content)
			}
			if tt.wantHint != "" && !strings.HasSuffix(res.Content, "\n"+tt.wantHint) {
				t.Errorf("missing hint %q at the end of:\n%s", tt.wantHint, res.Content)
			}
			if tt.wantMarker != "" && !strings.Contains(res.Content, tt.wantMarker) {
				t.Errorf("missing marker %q in:\n%s", tt.wantMarker, res.Content)
			}
			if !strings.HasPrefix(res.Content, "     1\tline 1\n") {
				t.Errorf("first line is not line 1:\n%s", res.Content)
			}
		})
	}
}

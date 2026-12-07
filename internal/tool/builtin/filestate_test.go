package builtin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/tool"
)

// TestReadContentBounds checks the formatting shared with the read tool: it
// numbers lines the same way, shows at most maxReadLines of them with a note
// about the rest, applies the same byte cap, and shows "(empty file)" for none.
func TestReadContentBounds(t *testing.T) {
	t.Run("numbered head and note", func(t *testing.T) {
		var b strings.Builder
		for i := 1; i <= maxReadLines+5; i++ {
			fmt.Fprintf(&b, "l%d\n", i)
		}
		got := readContent([]byte(b.String()))
		if !strings.Contains(got, fmt.Sprintf("%6d\tl1\n", 1)) {
			t.Errorf("missing first line: %q", got)
		}
		if !strings.Contains(got, fmt.Sprintf("%6d\tl%d\n", maxReadLines, maxReadLines)) {
			t.Errorf("missing last shown line: %q", got)
		}
		if strings.Contains(got, fmt.Sprintf("l%d\n", maxReadLines+1)) {
			t.Errorf("line past the cap shown: %q", got)
		}
		want := fmt.Sprintf("[%d of %d lines shown, %d left out; read with offset/limit shows the rest]", maxReadLines, maxReadLines+5, 5)
		if !strings.Contains(got, want) {
			t.Errorf("missing note %q in %q", want, got)
		}
	})
	t.Run("byte cap", func(t *testing.T) {
		data := []byte(strings.Repeat(strings.Repeat("x", 999)+"\n", 100))
		got := readContent(data)
		if len(got) > tool.MaxOutput+len(tool.Marker(0, 0))+1 {
			t.Errorf("not bounded: %d bytes", len(got))
		}
		if !strings.Contains(got, "use offset/limit") {
			t.Errorf("missing truncation marker: %q", got)
		}
	})
	t.Run("empty", func(t *testing.T) {
		if got := readContent(nil); got != "(empty file)" {
			t.Errorf("got %q", got)
		}
	})
}

// TestEditUnreadErrorShowsContentAndMarksRead checks the read-before-write
// friction fix on edit: the first change of an unread file fails, shows the
// current content and records the file as read, so the immediate retry passes.
func TestEditUnreadErrorShowsContentAndMarksRead(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "f.txt")
	if err := os.WriteFile(p, []byte("one two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := NewFileState()
	e := NewEdit(root, st)
	in := `{"path":"f.txt","old_string":"two","new_string":"three"}`
	res := run(t, e, in)
	if !res.IsError {
		t.Fatalf("first edit must fail: %+v", res)
	}
	if !strings.Contains(res.Content, "has not been read in this session") {
		t.Errorf("missing reason: %q", res.Content)
	}
	if !strings.Contains(res.Content, "Current content (now marked as read; retry the change without reading it again):\n     1\tone two") {
		t.Errorf("missing content: %q", res.Content)
	}
	if got, _ := os.ReadFile(p); string(got) != "one two\n" {
		t.Errorf("file changed on a failed edit: %q", got)
	}
	if res := run(t, e, in); res.IsError {
		t.Fatalf("retry must succeed without a read: %s", res.Content)
	}
	if got, _ := os.ReadFile(p); string(got) != "one three\n" {
		t.Errorf("content = %q", got)
	}
}

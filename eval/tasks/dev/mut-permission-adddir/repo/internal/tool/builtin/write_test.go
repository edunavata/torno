package builtin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWriteUnreadErrorShowsContentAndMarksRead checks the read-before-write
// friction fix on write: the first overwrite of an unread file fails, shows the
// current content and records the file as read, so the immediate retry passes.
func TestWriteUnreadErrorShowsContentAndMarksRead(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "f.txt")
	if err := os.WriteFile(p, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := NewFileState()
	w := NewWrite(root, st)
	in := `{"path":"f.txt","content":"new\n"}`
	res := run(t, w, in)
	if !res.IsError {
		t.Fatalf("first write must fail: %+v", res)
	}
	if !strings.Contains(res.Content, "has not been read in this session") {
		t.Errorf("missing reason: %q", res.Content)
	}
	if !strings.Contains(res.Content, "Its current content follows and is now marked as read: retry the change without calling read.\n     1\told") {
		t.Errorf("missing content: %q", res.Content)
	}
	if got, _ := os.ReadFile(p); string(got) != "old\n" {
		t.Errorf("file changed on a failed write: %q", got)
	}
	if res := run(t, w, in); res.IsError {
		t.Fatalf("retry must succeed without a read: %s", res.Content)
	}
	if got, _ := os.ReadFile(p); string(got) != "new\n" {
		t.Errorf("content = %q", got)
	}
}

// TestWriteUnreadLargeFileShowsHeadAndNote checks that a file larger than the
// read limit shows only the head and says how many lines were left out.
func TestWriteUnreadLargeFileShowsHeadAndNote(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "f.txt")
	var b strings.Builder
	for i := 1; i <= maxReadLines+3; i++ {
		fmt.Fprintf(&b, "l%d\n", i)
	}
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	st := NewFileState()
	w := NewWrite(root, st)
	in := `{"path":"f.txt","content":"x\n"}`
	res := run(t, w, in)
	if !res.IsError {
		t.Fatalf("want error: %+v", res)
	}
	if !strings.Contains(res.Content, fmt.Sprintf("%6d\tl%d\n", maxReadLines, maxReadLines)) {
		t.Errorf("head missing: %q", res.Content)
	}
	if strings.Contains(res.Content, fmt.Sprintf("l%d\n", maxReadLines+1)) {
		t.Errorf("line past the cap shown: %q", res.Content)
	}
	if !strings.Contains(res.Content, "read with offset/limit shows the rest") {
		t.Errorf("missing note: %q", res.Content)
	}
	if res := run(t, w, in); res.IsError {
		t.Fatalf("retry must succeed: %s", res.Content)
	}
	if got, _ := os.ReadFile(p); string(got) != "x\n" {
		t.Errorf("content = %q", got)
	}
}

// TestWriteUnreadErrorThenChangeFailsAgain checks that a change on disk between
// the error and the retry still triggers the changed-on-disk check, with the
// fresh content.
func TestWriteUnreadErrorThenChangeFailsAgain(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "f.txt")
	if err := os.WriteFile(p, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := NewFileState()
	w := NewWrite(root, st)
	in := `{"path":"f.txt","content":"x\n"}`
	if res := run(t, w, in); !res.IsError {
		t.Fatalf("first write must fail: %+v", res)
	}
	if err := os.WriteFile(p, []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := run(t, w, in)
	if !res.IsError {
		t.Fatalf("second write must fail: %+v", res)
	}
	if !strings.Contains(res.Content, "changed on disk") {
		t.Errorf("missing changed-on-disk reason: %q", res.Content)
	}
	if !strings.Contains(res.Content, "Its current content follows and is now marked as read: retry the change without calling read.\n     1\tv2") {
		t.Errorf("missing fresh content: %q", res.Content)
	}
}

// TestWriteMissingFileStillCreates checks that a path that does not exist is
// still created without any read.
func TestWriteMissingFileStillCreates(t *testing.T) {
	root := t.TempDir()
	res := run(t, NewWrite(root, NewFileState()), `{"path":"new.txt","content":"hi\n"}`)
	if res.IsError {
		t.Fatalf("missing file must be created: %s", res.Content)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "new.txt")); string(got) != "hi\n" {
		t.Errorf("content = %q", got)
	}
}

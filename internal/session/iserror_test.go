package session

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/edunavata/torno/internal/llm"
)

// A failed tool result keeps IsError through record and resume.
func TestResumeKeepsIsError(t *testing.T) {
	dir := t.TempDir()
	w, err := Create(dir, "s", Meta{CWD: "/p"})
	if err != nil {
		t.Fatal(err)
	}
	bad := llm.Chunk{ToolCall: &llm.ToolCall{ID: "c2", Name: "missing", Input: []byte(`{}`)}}
	p := &script{turns: [][]llm.Chunk{{toolCall("c1"), bad}, {{Text: "done"}}}}
	ch, err := newAgent(p, nil, w.Recorder()).Run(context.Background(), "go")
	if err != nil {
		t.Fatal(err)
	}
	for range ch {
	}
	w.Close()

	lines, err := Read(filepath.Join(dir, "s.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := Messages(lines)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 5 || msgs[2].IsError || !msgs[3].IsError || msgs[3].ToolCallID != "c2" {
		t.Errorf("resumed messages = %+v", msgs)
	}
}

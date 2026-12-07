package session

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/edunavata/torno/internal/agent"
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

// A denied tool result keeps Denied, and IsError, through record and resume.
func TestResumeKeepsDenied(t *testing.T) {
	dir := t.TempDir()
	w, err := Create(dir, "s", Meta{CWD: "/p"})
	if err != nil {
		t.Fatal(err)
	}
	deny := func(context.Context, llm.ToolCall) (agent.Decision, error) {
		return agent.Decision{Deny: true, Reason: "not allowed here"}, nil
	}
	p := &script{turns: [][]llm.Chunk{{toolCall("c1")}, {{Text: "done"}}}}
	a := newAgentWith(agent.Config{Provider: p, Recorder: w.Recorder(), Before: deny})
	run(t, a, "go")
	w.Close()

	lines, err := Read(filepath.Join(dir, "s.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := Messages(lines)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 4 || !msgs[2].Denied || !msgs[2].IsError || msgs[2].ToolCallID != "c1" || msgs[3].Denied {
		t.Errorf("resumed messages = %+v", msgs)
	}
}

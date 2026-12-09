package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"testing"

	"github.com/edunavata/torno/internal/agent"
	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

func TestRecordMessageType(t *testing.T) {
	if agent.RecordMessage != TypeMessage {
		t.Fatalf("agent.RecordMessage = %q, session.TypeMessage = %q", agent.RecordMessage, TypeMessage)
	}
}

// script replays chunks per Stream call.
type script struct {
	turns [][]llm.Chunk
	reqs  []llm.Request
}

func (s *script) Stream(_ context.Context, req llm.Request) (llm.Stream, error) {
	s.reqs = append(s.reqs, req)
	if len(s.turns) == 0 {
		return nil, errors.New("no script left")
	}
	c := s.turns[0]
	s.turns = s.turns[1:]
	return &chunks{c}, nil
}

type chunks struct{ c []llm.Chunk }

func (s *chunks) Close() error { return nil }
func (s *chunks) Next() (llm.Chunk, error) {
	if len(s.c) == 0 {
		return llm.Chunk{}, io.EOF
	}
	c := s.c[0]
	s.c = s.c[1:]
	return c, nil
}

type echoTool struct{}

func (echoTool) Spec() llm.ToolSpec                   { return llm.ToolSpec{Name: "echo"} }
func (echoTool) ReadOnly() bool                       { return true }
func (echoTool) PermissionKey(json.RawMessage) string { return "" }
func (echoTool) Run(context.Context, json.RawMessage) (tool.Result, error) {
	return tool.Result{Content: "ok"}, nil
}

func toolCall(id string) llm.Chunk {
	return llm.Chunk{ToolCall: &llm.ToolCall{ID: id, Name: "echo", Input: json.RawMessage(`{}`)}}
}

// cutRecorder stops persisting after n appends, like a crash at that point.
type cutRecorder struct {
	Recorder
	n int
}

func (c *cutRecorder) Append(typ string, v any) (string, error) {
	if c.n == 0 {
		return "", errors.New("crash")
	}
	c.n--
	return c.Recorder.Append(typ, v)
}

func run(t *testing.T, a *agent.Agent, input string) {
	t.Helper()
	ch, err := a.Run(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	for range ch {
	}
}

func newAgent(p llm.Provider, hist []llm.Message, r agent.Recorder) *agent.Agent {
	return newAgentWith(agent.Config{Provider: p, History: hist, Recorder: r})
}

// newAgentWith is newAgent with the rest of the config up to the caller.
func newAgentWith(cfg agent.Config) *agent.Agent {
	reg := tool.NewRegistry()
	if err := reg.Register(echoTool{}); err != nil {
		panic(err)
	}
	cfg.Tools = reg
	cfg.AllowAllTools = true
	a, err := agent.New(cfg)
	if err != nil {
		panic(err)
	}
	return a
}

// checkValid fails unless every tool call has a result in the group of tool
// messages right after its assistant message.
func checkValid(t *testing.T, msgs []llm.Message) {
	t.Helper()
	for i, m := range msgs {
		have := map[string]bool{}
		for j := i + 1; len(m.ToolCalls) > 0 && j < len(msgs) && msgs[j].Role == llm.RoleTool; j++ {
			have[msgs[j].ToolCallID] = true
		}
		for _, c := range m.ToolCalls {
			if !have[c.ID] {
				t.Fatalf("tool call %s at message %d has no result: %+v", c.ID, i, msgs)
			}
		}
	}
}

func TestResumeAfterCutMidTurn(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	w, err := Create(dir, "s", Meta{CWD: "/p"})
	if err != nil {
		t.Fatal(err)
	}
	// user and assistant (two tool calls) reach the file; the process dies before any result.
	p := &script{turns: [][]llm.Chunk{{toolCall("c1"), toolCall("c2")}}}
	run(t, newAgent(p, nil, &cutRecorder{w.Recorder(), 2}), "go")
	w.Close()

	w, lines, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	msgs, err := Messages(lines)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || msgs[1].Role != llm.RoleAssistant {
		t.Fatalf("persisted = %+v", msgs)
	}
	if msgs, _, err = Repair(w, msgs); err != nil {
		t.Fatal(err)
	}
	checkValid(t, msgs)
	if len(msgs) != 4 || !hasPrefix(msgs[2].Content, "interrupted") {
		t.Fatalf("repaired = %+v", msgs)
	}

	// The agent continues from the repaired history and keeps recording.
	p2 := &script{turns: [][]llm.Chunk{{{Text: "back"}}}}
	run(t, newAgent(p2, msgs, w.Recorder()), "continue")
	if got := p2.reqs[0].Messages; len(got) != 5 {
		t.Fatalf("model saw %d messages, want 5", len(got))
	}
	checkValid(t, p2.reqs[0].Messages)

	// Reading the file again gives the same valid history, and repairing it is a no-op.
	lines, err = Read(path)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := Messages(lines)
	checkValid(t, again)
	if len(again) != 6 || again[5].Content != "back" {
		t.Errorf("final history = %+v", again)
	}
	if fixed, _, _ := Repair(w, again); len(fixed) != len(again) {
		t.Error("repair of a valid history changed it")
	}
}

func hasPrefix(s, p string) bool { return len(s) >= len(p) && s[:len(p)] == p }

func TestRepair(t *testing.T) {
	call := func(ids ...string) llm.Message {
		m := llm.Message{Role: llm.RoleAssistant}
		for _, id := range ids {
			m.ToolCalls = append(m.ToolCalls, llm.ToolCall{ID: id, Name: "echo"})
		}
		return m
	}
	res := func(id string) llm.Message { return llm.Message{Role: llm.RoleTool, ToolCallID: id, Content: "ok"} }
	user := llm.Message{Role: llm.RoleUser, Content: "q"}
	tests := []struct {
		name string
		in   []llm.Message
		want int // added messages
	}{
		{"empty", nil, 0},
		{"no tool calls", []llm.Message{user, {Role: llm.RoleAssistant, Content: "a"}}, 0},
		{"complete", []llm.Message{user, call("a"), res("a")}, 0},
		{"orphan tool result", []llm.Message{user, res("orphan"), {Role: llm.RoleAssistant, Content: "answer"}}, -1},
		{"all missing", []llm.Message{user, call("a", "b")}, 2},
		{"one missing", []llm.Message{user, call("a", "b"), res("a")}, 1},
		{"only a user message", []llm.Message{user}, 1},
		{"two users in a row", []llm.Message{user, user, {Role: llm.RoleAssistant, Content: "a"}}, 1},
		{"user after tool results", []llm.Message{user, call("a"), res("a"), user, {Role: llm.RoleAssistant, Content: "a"}}, 0},
		{"user message after cut", []llm.Message{user, call("a")}, 1},
		{"gap in the middle", []llm.Message{user, call("a", "b"), res("a"), user, call("c"), res("c")}, 1},
		{"several damaged groups", []llm.Message{user, call("a"), user, call("b", "c"), res("c"), user, call("d")}, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, err := Create(t.TempDir(), "s", Meta{})
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			got, _, err := Repair(w, tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if tt.name == "orphan tool result" {
				if len(got) != len(tt.in)-1 || got[1].Role != llm.RoleAssistant {
					t.Errorf("orphan was not dropped: %+v", got)
				}
				return
			}
			if len(got)-len(tt.in) != tt.want {
				t.Errorf("added %d, want %d", len(got)-len(tt.in), tt.want)
			}
			checkValid(t, got)
		})
	}
}

func TestRepairSyntheticResultIsError(t *testing.T) {
	user := llm.Message{Role: llm.RoleUser, Content: "q"}
	call := llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "a"}}}
	w, err := Create(t.TempDir(), "s", Meta{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	got, _, err := Repair(w, []llm.Message{user, call})
	if err != nil {
		t.Fatal(err)
	}
	if r := got[2]; r.Role != llm.RoleTool || !r.IsError {
		t.Errorf("synthetic result = %+v, want IsError", r)
	}
}

func TestRepairMiddle(t *testing.T) {
	user := llm.Message{Role: llm.RoleUser, Content: "q"}
	call := llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "a"}, {ID: "b"}}}
	msgs := []llm.Message{user, call, {Role: llm.RoleTool, ToolCallID: "a", Content: "ok"}, user, {Role: llm.RoleAssistant, Content: "end"}}
	dir := t.TempDir()
	w, err := Create(dir, "s", Meta{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	got, _, err := Repair(w, msgs)
	if err != nil {
		t.Fatal(err)
	}
	// The synthetic result sits right after its group, before the next user message.
	if len(got) != 6 || got[3].Role != llm.RoleTool || got[3].ToolCallID != "b" || got[4].Role != llm.RoleUser {
		t.Fatalf("repaired = %+v", got)
	}
	// A gap in the middle is not written: the file only has the meta line.
	lines, err := Read(filepath.Join(dir, "s.jsonl"))
	if err != nil || len(lines) != 1 {
		t.Fatalf("file changed: %d lines, err %v", len(lines), err)
	}
	// Repairing the repaired history changes nothing.
	again, _, _ := Repair(w, got)
	if len(again) != len(got) {
		t.Errorf("not idempotent: %d vs %d", len(again), len(got))
	}
}

func TestRepairInterruptedIdempotent(t *testing.T) {
	user := llm.Message{Role: llm.RoleUser, Content: "q"}
	w, err := Create(t.TempDir(), "s", Meta{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	got, _, err := Repair(w, []llm.Message{user})
	if err != nil {
		t.Fatal(err)
	}
	if last := got[len(got)-1]; last.Role != llm.RoleAssistant || last.Content != llm.InterruptedText {
		t.Fatalf("last = %+v", last)
	}
	if again, _, _ := Repair(w, got); len(again) != len(got) {
		t.Errorf("second repair added %d messages", len(again)-len(got))
	}
}

// TestRepairReturnsIDs: Repair returns the line IDs of the messages it
// appended, in order, so the caller can extend the IDs of the history it read
// in step with the repaired history.
func TestRepairReturnsIDs(t *testing.T) {
	dir := t.TempDir()
	w, err := Create(dir, "s", Meta{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	path := filepath.Join(dir, "s.jsonl")
	user := llm.Message{Role: llm.RoleUser, Content: "q"}
	call := llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "a", Name: "echo"}, {ID: "b", Name: "echo"}}}

	out, ids, err := Repair(w, []llm.Message{user, call})
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 {
		t.Fatalf("ids = %v, want one per appended result", ids)
	}
	lines, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	// The file holds the meta line and the two results Repair appended; the
	// history it was given was read from somewhere earlier.
	if len(lines) != 3 {
		t.Fatalf("file has %d lines, want meta and two appended results: %+v", len(lines), lines)
	}
	// The IDs name the lines the file now holds, in the order the missing
	// results were appended, and each line holds that message.
	for i, callID := range []string{"a", "b"} {
		l := lines[1+i]
		if l.ID != ids[i] || l.Type != TypeMessage {
			t.Fatalf("line %d = %+v, want the id %q", 1+i, l, ids[i])
		}
		var m llm.Message
		if err := json.Unmarshal(l.Data, &m); err != nil {
			t.Fatal(err)
		}
		if m.Role != llm.RoleTool || m.ToolCallID != callID || !m.IsError {
			t.Errorf("line %d holds %+v, want the interrupted result of %s", 1+i, m, callID)
		}
	}
	// Extending the IDs of the history that was read with them keeps them in
	// step with the returned history.
	resumed := []string{"L1", "L2"}
	resumed = append(resumed, ids...)
	if len(resumed) != len(out) {
		t.Fatalf("ids = %v for %d messages, want one per message", resumed, len(out))
	}

	// A gap in the middle is not written, because the file is append-only, so it
	// gets no ID and the history grows by one message alone.
	mid, midIDs, err := Repair(w, []llm.Message{
		user,
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "a"}, {ID: "b"}}},
		{Role: llm.RoleTool, ToolCallID: "a", Content: "ok"},
		user,
		{Role: llm.RoleAssistant, Content: "answer"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(mid) != 6 || len(midIDs) != 0 {
		t.Errorf("mid = %d messages, ids = %v; want 6 messages and no written line", len(mid), midIDs)
	}

	// Repairing the repaired history appends nothing, so it returns no IDs.
	again, ids2, err := Repair(w, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != len(out) || len(ids2) != 0 {
		t.Errorf("second repair: %d messages, ids %v; want %d messages and no IDs", len(again), ids2, len(out))
	}
}

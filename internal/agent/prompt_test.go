package agent

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

func TestSystemPrompt(t *testing.T) {
	reg := tool.NewRegistry()
	if err := reg.Register(okTool("read")); err != nil {
		t.Fatal(err)
	}
	got := SystemPrompt(reg, "RULE-X")
	for _, want := range []string{runtime.GOOS, "read", "RULE-X"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
	// The working directory is not part of the cacheable prompt, only of the
	// note that opens the first user message.
	if strings.Contains(got, "/work/dir") {
		t.Errorf("system prompt names the working directory:\n%s", got)
	}
	if note, want := WorkspaceNote("/work/dir", false), "Working directory: /work/dir"; note != want {
		t.Errorf("WorkspaceNote(/work/dir) = %q, want %q", note, want)
	}
	if note := WorkspaceNote("", false); note != "" {
		t.Errorf("WorkspaceNote(\"\") = %q, want no note", note)
	}
}

func TestWorkspaceNoteReadDirs(t *testing.T) {
	tests := []struct {
		name    string
		cwd     string
		scratch bool
		dirs    []string
		want    string
	}{
		{"no dirs", "/work/dir", false, nil, "Working directory: /work/dir"},
		{"two dirs", "/work/dir", false, []string{"/refs/a", "/refs/b"},
			"Working directory: /work/dir\n" +
				"Read-only directories (read, glob, grep and read-only bash only; no edits): /refs/a, /refs/b"},
		{"empty cwd", "", false, []string{"/refs/a"}, ""},
		{"empty cwd with scratch", "", true, nil, ""},
		{"scratch", "/work/dir", true, nil,
			"Working directory: /work/dir\n" + scratchNote},
		{"scratch and dirs", "/work/dir", true, []string{"/refs/a"},
			"Working directory: /work/dir\n" + scratchNote + "\n" +
				"Read-only directories (read, glob, grep and read-only bash only; no edits): /refs/a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := WorkspaceNote(tt.cwd, tt.scratch, tt.dirs...); got != tt.want {
				t.Errorf("WorkspaceNote(%q, %v) = %q, want %q", tt.cwd, tt.dirs, got, tt.want)
			}
		})
	}
}

// TestPromptPrefixStableAcrossTurnsAndSessions runs one session with two turns
// and a second fresh session in the same working directory, and checks that the
// provider sees the very same cacheable prefix every time: the system prompt and
// the tool definitions, byte for byte. Anything per-session (the working
// directory, the session id, the date) belongs to the first user message.
func TestPromptPrefixStableAcrossTurnsAndSessions(t *testing.T) {
	dir := t.TempDir()
	echo := &fakeTool{name: "echo", schema: `{"type":"object"}`}
	echo.run = func(context.Context, json.RawMessage) (tool.Result, error) {
		return tool.Result{Content: "ok"}, nil
	}

	reg := tool.NewRegistry()
	if err := reg.Register(echo); err != nil {
		t.Fatal(err)
	}
	system := SystemPrompt(reg, "RULE-A")
	note := WorkspaceNote(dir, false)

	// Session A: a tool call, then the answer. One Run, two model calls.
	a := &fakeProvider{scripts: [][]step{
		{call("c1", "echo", `{}`), fin(llm.FinishToolCalls)},
		{text("done"), fin(llm.FinishStop)},
	}}
	agentA := newAgent(t, a, Config{System: system, WorkspaceNote: note, SessionID: "sess-A"}, echo)
	if r := endOf(t, drain(t, agentA, context.Background(), "go")).Reason; r != llm.FinishStop {
		t.Fatalf("session A ended on %q, want %q", r, llm.FinishStop)
	}

	// Session B: a fresh session in the same directory, with its own id.
	b := &fakeProvider{scripts: [][]step{{text("hi"), fin(llm.FinishStop)}}}
	agentB := newAgent(t, b, Config{System: system, WorkspaceNote: note, SessionID: "sess-B"}, echo)
	if r := endOf(t, drain(t, agentB, context.Background(), "go")).Reason; r != llm.FinishStop {
		t.Fatalf("session B ended on %q, want %q", r, llm.FinishStop)
	}

	reqs := append(append([]llm.Request(nil), a.reqs...), b.reqs...)
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(reqs))
	}
	wantTools := toolsJSON(t, reqs[0])
	for i, r := range reqs {
		if r.System != reqs[0].System {
			t.Errorf("request %d system differs from the first:\n%q\n%q", i, r.System, reqs[0].System)
		}
		if got := toolsJSON(t, r); got != wantTools {
			t.Errorf("request %d tools differ:\n%s\n%s", i, got, wantTools)
		}
		for _, leaked := range []string{"sess-A", "sess-B", dir, time.Now().Format("2006-01-02")} {
			if strings.Contains(r.System, leaked) {
				t.Errorf("request %d system carries the per-session value %q:\n%s", i, leaked, r.System)
			}
		}
	}

	// The working directory moved to the first user message of each session, and
	// stays there: the history is only appended to.
	for i, p := range []*fakeProvider{a, b} {
		first := p.reqs[0].Messages[0]
		if first.Role != llm.RoleUser || !strings.Contains(first.Content, dir) {
			t.Errorf("session %d first message = %+v, want a user message naming %s", i, first, dir)
		}
	}
	if a.reqs[1].Messages[0].Content != a.reqs[0].Messages[0].Content {
		t.Errorf("session A re-sent a different first message:\n%q\n%q",
			a.reqs[0].Messages[0].Content, a.reqs[1].Messages[0].Content)
	}
}

// TestWorkspaceNoteInFirstUserMessage checks that the note named by
// Config.WorkspaceNote opens the first user message of the session, in every
// request, and only there: it never reaches the system prompt, and a second
// turn does not send it again.
func TestWorkspaceNoteInFirstUserMessage(t *testing.T) {
	dir := t.TempDir()
	note := WorkspaceNote(dir, false)
	echo := okTool("echo")

	reg := tool.NewRegistry()
	if err := reg.Register(echo); err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{scripts: [][]step{
		{call("c1", "echo", `{}`), fin(llm.FinishToolCalls)},
		{text("done"), fin(llm.FinishStop)},
		{text("again"), fin(llm.FinishStop)},
	}}
	a := newAgent(t, p, Config{System: SystemPrompt(reg, ""), WorkspaceNote: note}, echo)

	// First turn: a tool call, then the answer. Second turn: a plain answer.
	for _, in := range []string{"go", "more"} {
		if r := endOf(t, drain(t, a, context.Background(), in)).Reason; r != llm.FinishStop {
			t.Fatalf("turn %q ended on %q, want %q", in, r, llm.FinishStop)
		}
	}

	if len(p.reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(p.reqs))
	}
	for i, req := range p.reqs {
		if strings.Contains(req.System, dir) {
			t.Errorf("request %d system carries the workspace note:\n%s", i, req.System)
		}
		first := req.Messages[0]
		if first.Role != llm.RoleUser || !strings.HasPrefix(first.Content, note+"\n\n") {
			t.Errorf("request %d first message = %+v, want the note %q first", i, first, note)
		}
		if n := strings.Count(first.Content, note); n != 1 {
			t.Errorf("request %d carries the note %d times:\n%q", i, n, first.Content)
		}
	}
	if got := p.reqs[0].Messages[0].Content; got != note+"\n\ngo" {
		t.Errorf("first message = %q, want the note then the input", got)
	}
	// The note is written in the first message alone: the second turn appends
	// its own user message and leaves that first one as it was.
	if got := p.reqs[2].Messages[0].Content; got != p.reqs[0].Messages[0].Content {
		t.Errorf("second turn first message = %q, want %q", got, p.reqs[0].Messages[0].Content)
	}
	if got := p.reqs[2].Messages[len(p.reqs[2].Messages)-1].Content; got != "more" {
		t.Errorf("second turn last message = %q, want the input alone", got)
	}
}

// TestSystemPromptSaysEditTools checks that the fixed system prompt tells the
// model to change files with the edit and write tools only, so a cheap model
// does not lose turns on `python3`, `sed -i` or a `cat >` redirect.
func TestSystemPromptSaysEditTools(t *testing.T) {
	reg := tool.NewRegistry()
	if err := reg.Register(okTool("read")); err != nil {
		t.Fatal(err)
	}
	got := SystemPrompt(reg, "")
	want := "- Change files only with the edit and write tools; bash cannot write files (no redirects, sed -i, python, cat > f)."
	if !strings.Contains(got, want) {
		t.Errorf("system prompt lacks %q:\n%s", want, got)
	}
	// The instruction is fixed text: a project instruction does not change it.
	if withInstr := SystemPrompt(reg, "RULE-X"); !strings.Contains(withInstr, want) {
		t.Errorf("system prompt with instructions lacks %q:\n%s", want, withInstr)
	}
}

// TestSystemPromptSaysReadBeforeEdit checks that the fixed prompt tells the
// model to read a file with the read tool before editing it, and that reading
// it through bash does not count: otherwise the edit tool refuses the call (the
// session has no read to compare the file against) and the turn is wasted.
func TestSystemPromptSaysReadBeforeEdit(t *testing.T) {
	reg := tool.NewRegistry()
	if err := reg.Register(okTool("read")); err != nil {
		t.Fatal(err)
	}
	want := "- Read a file with the read tool before editing it; reading it through bash does not count."
	got := SystemPrompt(reg, "")
	if !strings.Contains(got, want) {
		t.Errorf("system prompt lacks %q:\n%s", want, got)
	}
	// The instruction is fixed text: a project instruction does not change it.
	if withInstr := SystemPrompt(reg, "RULE-X"); !strings.Contains(withInstr, want) {
		t.Errorf("system prompt with instructions lacks %q:\n%s", want, withInstr)
	}
}

// toolsJSON is the tool definitions of a request as the provider serializes them.
func toolsJSON(t *testing.T, r llm.Request) string {
	t.Helper()
	b, err := json.Marshal(r.Tools)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

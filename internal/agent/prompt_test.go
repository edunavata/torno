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
	got := SystemPrompt("/work/dir", reg, "RULE-X")
	for _, want := range []string{"/work/dir", runtime.GOOS, "read", "RULE-X"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}

	// The working directory is not part of the cacheable prefix, only of the
	// note that opens the first user message.
	system, note := splitWorkspace(got)
	if strings.Contains(system, "/work/dir") {
		t.Errorf("cacheable prefix names the working directory:\n%s", system)
	}
	if !strings.Contains(note, "/work/dir") {
		t.Errorf("workspace note = %q, want the working directory", note)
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
	system := SystemPrompt(dir, reg, "RULE-A")

	// Session A: a tool call, then the answer. One Run, two model calls.
	a := &fakeProvider{scripts: [][]step{
		{call("c1", "echo", `{}`), fin(llm.FinishToolCalls)},
		{text("done"), fin(llm.FinishStop)},
	}}
	agentA := newAgent(t, a, Config{System: system, SessionID: "sess-A"}, echo)
	if r := endOf(t, drain(t, agentA, context.Background(), "go")).Reason; r != llm.FinishStop {
		t.Fatalf("session A ended on %q, want %q", r, llm.FinishStop)
	}

	// Session B: a fresh session in the same directory, with its own id.
	b := &fakeProvider{scripts: [][]step{{text("hi"), fin(llm.FinishStop)}}}
	agentB := newAgent(t, b, Config{System: system, SessionID: "sess-B"}, echo)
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

// toolsJSON is the tool definitions of a request as the provider serializes them.
func toolsJSON(t *testing.T, r llm.Request) string {
	t.Helper()
	b, err := json.Marshal(r.Tools)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

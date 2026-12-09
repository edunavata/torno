package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/agent"
	"github.com/edunavata/torno/internal/compact"
	"github.com/edunavata/torno/internal/instructions"
	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/llm/catalog"
	"github.com/edunavata/torno/internal/session"
	"github.com/edunavata/torno/internal/tool"
)

// e2eSessionID is the session the end-to-end tests create and resume.
const e2eSessionID = "s"

// e2eResultRunes is the size of the fake tool's result: 6,000 tokens at four
// runes per token. On a 20,000 token window (16,000 at the default 0.80
// threshold) two of them stay below the threshold and the third crosses it.
const e2eResultRunes = 6000 * 4

// e2eProvider is a fake llm.Provider for the end-to-end compaction tests: it
// replays one script per Stream call and, like a real provider, reports the
// prompt size of the request it was sent as that response's usage.
type e2eProvider struct {
	scripts [][]llm.Chunk
	n       int
	// reject, when set, can fail a Stream call before a script is consumed.
	reject func(llm.Request) error
	reqs   []llm.Request
}

func (p *e2eProvider) Stream(_ context.Context, req llm.Request) (llm.Stream, error) {
	p.reqs = append(p.reqs, req)
	if p.reject != nil {
		if err := p.reject(req); err != nil {
			return nil, err
		}
	}
	if p.n >= len(p.scripts) {
		return nil, errors.New("fake: no script left")
	}
	chunks := p.scripts[p.n]
	p.n++
	// The tracker anchors on the prompt tokens the provider reports, so a
	// response must carry the size of the request that produced it.
	usage := llm.Usage{InputTokens: compact.Estimate(req.Messages, req.System, req.Tools)}
	return &e2eStream{chunks: append(append([]llm.Chunk(nil), chunks...), llm.Chunk{Usage: &usage})}, nil
}

type e2eStream struct{ chunks []llm.Chunk }

func (s *e2eStream) Close() error { return nil }

func (s *e2eStream) Next() (llm.Chunk, error) {
	if len(s.chunks) == 0 {
		return llm.Chunk{}, io.EOF
	}
	c := s.chunks[0]
	s.chunks = s.chunks[1:]
	return c, nil
}

// e2eTool is the tool the fake model calls. Its result is big enough for a few
// turns to fill the window, and it carries no arguments to validate.
type e2eTool struct {
	name string
	ran  int
}

func (t *e2eTool) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: t.name, Schema: json.RawMessage(`{"type":"object"}`)}
}
func (t *e2eTool) ReadOnly() bool                       { return true }
func (t *e2eTool) PermissionKey(json.RawMessage) string { return "" }
func (t *e2eTool) Run(context.Context, json.RawMessage) (tool.Result, error) {
	t.ran++
	return tool.Result{Content: strings.Repeat("x", e2eResultRunes)}, nil
}

func e2eText(s string) llm.Chunk { return llm.Chunk{Text: s} }

func e2eFinish(reason string) llm.Chunk { return llm.Chunk{FinishReason: reason} }

func e2eCall(id, name string) llm.Chunk {
	return llm.Chunk{ToolCall: &llm.ToolCall{ID: id, Name: name, Input: json.RawMessage(`{}`)}}
}

// e2eAgent builds an Agent the way build does: the session's recorder, the
// system prompt with the project's AGENTS.md, and the given tools.
func e2eAgent(t *testing.T, p llm.Provider, model agent.ModelRef, cwd string, w *session.Writer, history []llm.Message, ids []string, tools ...tool.Tool) *agent.Agent {
	t.Helper()
	reg := tool.NewRegistry()
	for _, tl := range tools {
		if err := reg.Register(tl); err != nil {
			t.Fatal(err)
		}
	}
	instr, err := instructions.Load(context.Background(), cwd, "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := agent.New(agent.Config{
		Provider: p, Tools: reg, Model: model, SessionID: e2eSessionID,
		System: agent.SystemPrompt(reg, instr), WorkspaceNote: agent.WorkspaceNote(cwd, "ask", false, false, nil),
		History: history, HistoryIDs: ids, Recorder: w.Recorder(), AllowAllTools: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func e2eRun(t *testing.T, a *agent.Agent, input string) []agent.Event {
	t.Helper()
	ch, err := a.Run(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	var evs []agent.Event
	for e := range ch {
		evs = append(evs, e)
	}
	return evs
}

func e2eEnd(t *testing.T, evs []agent.Event) agent.TurnEnd {
	t.Helper()
	if len(evs) == 0 {
		t.Fatal("no events")
	}
	te, ok := evs[len(evs)-1].(agent.TurnEnd)
	if !ok {
		t.Fatalf("last event = %T, want TurnEnd", evs[len(evs)-1])
	}
	return te
}

// e2eCounts returns how many Compacted and Error events a Run emitted.
func e2eCounts(evs []agent.Event) (compacted, errs int) {
	for _, e := range evs {
		switch e.(type) {
		case agent.Compacted:
			compacted++
		case agent.Error:
			errs++
		}
	}
	return compacted, errs
}

// e2ePaired fails if an assistant tool call has no tool result after it.
func e2ePaired(t *testing.T, msgs []llm.Message) {
	t.Helper()
	for i, m := range msgs {
		for _, c := range m.ToolCalls {
			found := false
			for _, r := range msgs[i+1:] {
				if r.Role == llm.RoleTool && r.ToolCallID == c.ID {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("tool call %s at message %d has no result: %+v", c.ID, i, msgs)
			}
		}
	}
}

// e2eKeepsFrom fails unless the session file has a compaction line whose
// keeps_from names a line of that same file, which is what makes the summary
// replayable on the next resume.
func e2eKeepsFrom(t *testing.T, path string) {
	t.Helper()
	lines, err := session.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	known := make(map[string]bool, len(lines))
	for _, l := range lines {
		known[l.ID] = true
	}
	found := false
	for _, l := range lines {
		if l.Type != session.TypeCompaction {
			continue
		}
		var c session.Compaction
		if err := json.Unmarshal(l.Data, &c); err != nil {
			t.Fatal(err)
		}
		if c.Summary == "" || !known[c.KeepsFrom] {
			t.Fatalf("compaction line %s: keeps_from %q is not a line of the file", l.ID, c.KeepsFrom)
		}
		found = true
	}
	if !found {
		t.Fatalf("no compaction line in %s", path)
	}
}

// TestCompactionEndToEnd runs a session past the threshold, reopens the file
// the way build does and continues from the summary: the resumed history opens
// with it, keeps every tool call paired with its result, and the next request
// still carries the project's AGENTS.md in the system prompt.
func TestCompactionEndToEnd(t *testing.T) {
	sessDir, cwd := t.TempDir(), t.TempDir()
	const agentsMD = "e2e project rule: keep the answer to one line"
	if err := os.WriteFile(filepath.Join(cwd, "AGENTS.md"), []byte(agentsMD), 0o600); err != nil {
		t.Fatal(err)
	}
	// A 20,000 token window: compaction starts at 16,000, three tool results away.
	model := agent.ModelRef{ID: "fake/model", Info: catalog.Model{ContextWindow: 20000}}
	o := buildOpts{sessDir: sessDir, sessionID: e2eSessionID}

	w, history, ids, err := openSession(o, cwd, model.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 0 || len(ids) != 0 {
		t.Fatalf("new session history = %+v, ids = %v; want empty", history, ids)
	}
	p := &e2eProvider{scripts: [][]llm.Chunk{
		{e2eCall("c1", "big"), e2eFinish(llm.FinishToolCalls)},
		{e2eCall("c2", "big"), e2eFinish(llm.FinishToolCalls)},
		{e2eCall("c3", "big"), e2eFinish(llm.FinishToolCalls)},
		{e2eText("the older turns only ran the tool")}, // the summarizer
		{e2eText("done"), e2eFinish(llm.FinishStop)},
	}}
	tl := &e2eTool{name: "big"}
	a := e2eAgent(t, p, model, cwd, w, history, ids, tl)
	evs := e2eRun(t, a, "go")

	if te := e2eEnd(t, evs); te.Reason != llm.FinishStop {
		t.Fatalf("reason = %q, want %q", te.Reason, llm.FinishStop)
	}
	compacted, errs := e2eCounts(evs)
	if compacted != 1 || errs != 0 {
		t.Errorf("Compacted events = %d, Error events = %d; want 1 and 0", compacted, errs)
	}
	// Three tool turns went out with the history untouched, then the summarizer,
	// then the turn that follows the compaction.
	if len(p.reqs) != 5 {
		t.Fatalf("requests = %d, want 5 (three turns, summary, turn): %+v", len(p.reqs), p.reqs)
	}
	if got := p.reqs[3]; len(got.Tools) != 0 || got.Messages[0].Content != "go" {
		t.Errorf("summary request = %+v, want the older history and no tools", got)
	}
	if tl.ran != 3 {
		t.Errorf("tool ran %d times, want 3 (one per tool turn)", tl.ran)
	}
	after := p.reqs[4].Messages
	if len(after) == 0 || !strings.HasPrefix(after[0].Content, compact.SummaryPrefix) {
		t.Fatalf("request after the compaction = %+v, want a summary first", after)
	}
	if !strings.Contains(after[0].Content, "the older turns") {
		t.Errorf("summary message = %q, want the model's summary", after[0].Content)
	}
	e2ePaired(t, after)

	// Reopen the file the way build does: the history comes from the last
	// compaction line, repaired if the cut left a tool call unanswered.
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	o.resumed = true
	w2, history2, ids2, err := openSession(o, cwd, model.ID)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	defer w2.Close()
	if len(history2) == 0 || !strings.HasPrefix(history2[0].Content, compact.SummaryPrefix) {
		t.Fatalf("resumed history = %+v, want a summary first", history2)
	}
	e2ePaired(t, history2)
	e2eKeepsFrom(t, filepath.Join(sessDir, e2eSessionID+".jsonl"))

	// One more turn from the resumed history: it opens with the summary, and
	// nothing was compacted a second time.
	p2 := &e2eProvider{scripts: [][]llm.Chunk{{e2eText("more"), e2eFinish(llm.FinishStop)}}}
	a2 := e2eAgent(t, p2, model, cwd, w2, history2, ids2, &e2eTool{name: "big"})
	evs2 := e2eRun(t, a2, "continue")
	if te := e2eEnd(t, evs2); te.Reason != llm.FinishStop {
		t.Fatalf("resumed reason = %q, want %q", te.Reason, llm.FinishStop)
	}
	if len(p2.reqs) != 1 {
		t.Fatalf("requests after the resume = %d, want 1 (no summarizer)", len(p2.reqs))
	}
	req := p2.reqs[0]
	if len(req.Messages) == 0 || !strings.HasPrefix(req.Messages[0].Content, compact.SummaryPrefix) ||
		!strings.Contains(req.Messages[0].Content, "the older turns") {
		t.Fatalf("first request after the resume = %+v, want the summary first", req.Messages)
	}
	e2ePaired(t, req.Messages)
	if !strings.Contains(req.System, agentsMD) {
		t.Errorf("system prompt = %q, want the project's AGENTS.md", req.System)
	}
}

// TestOverflowEndToEnd: a provider that rejects one request as longer than the
// model's window is answered with a compaction, and the Run still finishes.
func TestOverflowEndToEnd(t *testing.T) {
	sessDir, cwd := t.TempDir(), t.TempDir()
	// A 100,000 token window: wide enough that the threshold compaction never
	// fires, so the rejected request really reaches the provider.
	model := agent.ModelRef{ID: "fake/model", Info: catalog.Model{ContextWindow: 100000}}
	o := buildOpts{sessDir: sessDir, sessionID: e2eSessionID}

	// A session as an earlier run would have left it: a first message bigger
	// than the recent window, which is the part a compaction has to summarize.
	w, _, _, err := openSession(o, cwd, model.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []llm.Message{
		{Role: llm.RoleUser, Content: strings.Repeat("x", 4*compact.KeepTokens+4000)},
		{Role: llm.RoleAssistant, Content: "ok"},
	} {
		if _, err := w.Append(session.TypeMessage, m); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()

	o.resumed = true
	w2, history, ids, err := openSession(o, cwd, model.ID)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	defer w2.Close()

	rejected := false
	p := &e2eProvider{
		scripts: [][]llm.Chunk{
			{e2eText("the summary")},                     // the summarizer
			{e2eText("done"), e2eFinish(llm.FinishStop)}, // the rejected call, sent again
		},
		reject: func(llm.Request) error {
			if rejected {
				return nil
			}
			rejected = true
			return &llm.ProviderError{
				Kind: llm.KindContextLength, Status: 400,
				Message: "This model's maximum context length is 100000 tokens",
			}
		},
	}
	a := e2eAgent(t, p, model, cwd, w2, history, ids, &e2eTool{name: "big"})
	evs := e2eRun(t, a, "go")

	// The rejection compacted the history and the same call went out again.
	if te := e2eEnd(t, evs); te.Reason != llm.FinishStop {
		t.Fatalf("reason = %q, want %q", te.Reason, llm.FinishStop)
	}
	compacted, errs := e2eCounts(evs)
	if compacted != 1 || errs != 0 {
		t.Errorf("Compacted events = %d, Error events = %d; want 1 and 0", compacted, errs)
	}
	if len(p.reqs) != 3 {
		t.Fatalf("requests = %d, want 3 (rejected call, summary, retry): %+v", len(p.reqs), p.reqs)
	}
	if len(p.reqs[2].Messages) == 0 || !strings.HasPrefix(p.reqs[2].Messages[0].Content, compact.SummaryPrefix) {
		t.Fatalf("retried request = %+v, want a summary first", p.reqs[2].Messages)
	}
	e2ePaired(t, p.reqs[2].Messages)
	e2eKeepsFrom(t, filepath.Join(sessDir, e2eSessionID+".jsonl"))
}

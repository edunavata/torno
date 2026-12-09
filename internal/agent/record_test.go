package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

type rec struct {
	typ string
	v   any
	id  string
}

type fakeRecorder struct {
	recs   []rec
	failAt int // 1-based Append call that fails; 0 never
	calls  int
	log    *[]string
}

func (r *fakeRecorder) Append(typ string, v any) (string, error) {
	r.calls++
	if r.failAt == r.calls {
		return "", errors.New("disk full")
	}
	id := fmt.Sprintf("L%d", r.calls)
	r.recs = append(r.recs, rec{typ, v, id})
	if r.log != nil {
		if m, ok := v.(llm.Message); ok {
			*r.log = append(*r.log, "append:"+string(m.Role))
		} else {
			*r.log = append(*r.log, "append:"+typ)
		}
	}
	return id, nil
}

// messageRecs returns the message records of a recorder: usage, compaction and
// end lines carry no conversation.
func messageRecs(r *fakeRecorder) []rec {
	var out []rec
	for _, rc := range r.recs {
		if rc.typ == RecordMessage {
			out = append(out, rc)
		}
	}
	return out
}

func TestRecordOrder(t *testing.T) {
	var log []string
	echo := &fakeTool{name: "echo", run: func(context.Context, json.RawMessage) (tool.Result, error) {
		return tool.Result{Content: "ok"}, nil
	}}
	r := &fakeRecorder{log: &log}
	// The first model call fails midway and is retried: the partial text must not be recorded.
	p := &fakeProvider{scripts: [][]step{
		{text("par"), {err: perr(llm.KindTransient, 0)}},
		{call("c1", "echo", `{}`)},
		{text("done")},
	}}
	a := newAgent(t, p, Config{Recorder: r, MaxRetries: 2}, echo)
	if te := endOf(t, drain(t, a, context.Background(), "go")); te.Reason != "stop" {
		t.Fatalf("reason = %q", te.Reason)
	}
	want := []string{"append:user", "append:assistant", "append:tool", "append:assistant", "append:end"}
	if fmt.Sprint(log) != fmt.Sprint(want) {
		t.Errorf("order = %v, want %v", log, want)
	}
	msgs := messageRecs(r)
	if len(msgs) != 4 {
		t.Fatalf("recorded %d messages, want 4 (no partials)", len(msgs))
	}
	for i, rc := range msgs {
		if m, ok := rc.v.(llm.Message); !ok || rc.typ != RecordMessage || m.Role != a.history[i].Role {
			t.Errorf("record %d = %+v, history %+v", i, rc, a.history[i])
		}
	}
	// A second turn appends its own messages.
	p.scripts = append(p.scripts, []step{text("again")})
	drain(t, a, context.Background(), "next")
	got := messageRecs(r)
	if len(got) != 6 {
		t.Fatalf("records after a second turn = %d, want 6", len(got))
	}
	if m := got[4].v.(llm.Message); m.Role != llm.RoleUser || m.Content != "next" {
		t.Errorf("second turn user record = %+v", got[4])
	}
	if m := got[5].v.(llm.Message); m.Role != llm.RoleAssistant {
		t.Errorf("second turn assistant record = %+v", got[5])
	}
}

func TestRecordFailure(t *testing.T) {
	tests := []struct {
		name   string
		failAt int
	}{
		{"user message", 1},
		{"assistant message", 2},
		{"tool result", 3},
		{"second tool result", 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			echo := okTool("echo")
			p := &fakeProvider{scripts: [][]step{{call("c1", "echo", `{}`), call("c2", "echo", `{}`)}, {text("x")}}}
			a := newAgent(t, p, Config{Recorder: &fakeRecorder{failAt: tt.failAt}}, echo)
			evs := drain(t, a, context.Background(), "go")
			if te := endOf(t, evs); te.Reason != ReasonError {
				t.Errorf("reason = %q", te.Reason)
			}
			if count[Error](evs) != 1 {
				t.Errorf("Error events = %d", count[Error](evs))
			}
			validHistory(t, a.history)
			// The Agent refuses to go on without a working session.
			if te := endOf(t, drain(t, a, context.Background(), "again")); te.Reason != ReasonError {
				t.Errorf("rerun reason = %q", te.Reason)
			}
		})
	}
}

func TestTurnStartFirstEvent(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
	}{
		{"recorder", Config{Recorder: &fakeRecorder{}}},
		{"no recorder", Config{}},
		{"recording fails", Config{Recorder: &fakeRecorder{failAt: 1}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &fakeProvider{scripts: [][]step{{text("x")}}}
			evs := drain(t, newAgent(t, p, tt.cfg), context.Background(), "go")
			if _, ok := evs[0].(TurnStart); !ok {
				t.Errorf("first event = %#v, want TurnStart", evs[0])
			}
			if count[TurnStart](evs) != 1 {
				t.Errorf("TurnStart events = %d", count[TurnStart](evs))
			}
		})
	}
}

func TestToolResultIsError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	failing := &fakeTool{name: "bad", run: func(ctx context.Context, _ json.RawMessage) (tool.Result, error) {
		cancel()
		return tool.Result{Content: "context canceled", IsError: true}, nil
	}}
	next := okTool("next")
	p := &fakeProvider{scripts: [][]step{{call("c1", "bad", `{}`), call("c2", "next", `{}`)}}}
	a := newAgent(t, p, Config{}, failing, next)
	drain(t, a, ctx, "go")
	if h := a.history; len(h) != 4 || !h[2].IsError || h[2].Content != "context canceled" || !h[3].IsError {
		t.Errorf("history = %+v", h)
	}

	// A successful result is not marked.
	p = &fakeProvider{scripts: [][]step{{call("c1", "echo", `{}`)}, {text("x")}}}
	a = newAgent(t, p, Config{}, okTool("echo"))
	drain(t, a, context.Background(), "go")
	if a.history[2].IsError {
		t.Errorf("ok result marked as error: %+v", a.history[2])
	}
}

// TestToolResultDenied: a call the permission hook refuses is recorded as a
// denied error result, so a resumed history still knows it was a decision.
func TestToolResultDenied(t *testing.T) {
	denyAll := func(context.Context, llm.ToolCall) (Decision, error) {
		return Decision{Deny: true, Reason: "not allowed here"}, nil
	}
	r := &fakeRecorder{}
	p := &fakeProvider{scripts: [][]step{
		{call("c1", "echo", `{}`)},
		{text("done"), fin("stop")},
	}}
	a := newAgent(t, p, Config{Before: denyAll, Recorder: r}, okTool("echo"))
	drain(t, a, context.Background(), "go")
	if h := a.history; len(h) != 4 || !h[2].Denied || !h[2].IsError || h[2].ToolCallID != "c1" {
		t.Errorf("history = %+v", h)
	}

	var got *llm.Message
	for _, rc := range messageRecs(r) {
		if m, ok := rc.v.(llm.Message); ok && m.Role == llm.RoleTool && m.ToolCallID == "c1" {
			got = &m
		}
	}
	if got == nil || !got.Denied || !got.IsError {
		t.Errorf("recorded tool message = %+v, want denied and error", got)
	}

	// An allowed call is not marked.
	p = &fakeProvider{scripts: [][]step{{call("c1", "echo", `{}`)}, {text("x")}}}
	a = newAgent(t, p, Config{}, okTool("echo"))
	drain(t, a, context.Background(), "go")
	if a.history[2].Denied {
		t.Errorf("allowed result marked as denied: %+v", a.history[2])
	}
}

func TestHistorySeed(t *testing.T) {
	seed := []llm.Message{{Role: llm.RoleUser, Content: "old"}, {Role: llm.RoleAssistant, Content: "reply"}}
	p := &fakeProvider{scripts: [][]step{{text("new")}}}
	a := newAgent(t, p, Config{History: seed})
	drain(t, a, context.Background(), "go")
	if got := p.reqs[0].Messages; len(got) != 3 || got[0].Content != "old" {
		t.Errorf("request messages = %+v", got)
	}
	if len(seed) != 2 {
		t.Error("seed slice was modified")
	}
}

// TestNewSeedsHistoryIDs: a resumed conversation carries the line IDs its
// messages were read from, so the Agent can later name a real line (a
// compaction's keeps_from) instead of losing the link to the session file. A
// short list is padded with "", and a list that names more lines than there are
// messages is a caller bug and an error.
func TestNewSeedsHistoryIDs(t *testing.T) {
	msgs := []llm.Message{
		{Role: llm.RoleUser, Content: "old"},
		{Role: llm.RoleAssistant, Content: "reply"},
		{Role: llm.RoleUser, Content: "next"},
	}
	tests := []struct {
		name string
		ids  []string
		want []string
	}{
		{"all", []string{"L7", "L8", "L9"}, []string{"L7", "L8", "L9"}},
		{"short is padded", []string{"L7"}, []string{"L7", "", ""}},
		{"empty", []string{}, []string{"", "", ""}},
		{"none", nil, []string{"", "", ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, err := New(Config{History: msgs, HistoryIDs: tt.ids, AllowAllTools: true})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(a.ids, tt.want) {
				t.Fatalf("ids = %v, want %v", a.ids, tt.want)
			}
			// The caller's slice is not aliased: its messages are copied, and so
			// are the IDs that go with them.
			for i := range tt.ids {
				tt.ids[i] = "mutated"
			}
			if !reflect.DeepEqual(a.ids, tt.want) {
				t.Errorf("ids after the caller's slice changed = %v, want %v", a.ids, tt.want)
			}
		})
	}

	// Two IDs for one message name a line the conversation does not have.
	if a, err := New(Config{History: msgs[:1], HistoryIDs: []string{"L7", "L8"}, AllowAllTools: true}); err == nil || a != nil {
		t.Fatalf("New = %v, %v; want an error and no agent", a, err)
	}
}

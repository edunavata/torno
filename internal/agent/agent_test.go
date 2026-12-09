package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/llm/catalog"
	"github.com/edunavata/torno/internal/tool"
)

// step is one Next() outcome; block waits for ctx cancellation, sleep delays it
// by that long (the metrics tests need a measurable model wait).
type step struct {
	chunk *llm.Chunk
	err   error
	block bool
	sleep time.Duration
}

func text(s string) step { return step{chunk: &llm.Chunk{Text: s}} }
func fin(r string) step  { return step{chunk: &llm.Chunk{FinishReason: r}} }
func call(id, name, in string) step {
	return step{chunk: &llm.Chunk{ToolCall: &llm.ToolCall{ID: id, Name: name, Input: json.RawMessage(in)}}}
}

// fakeProvider replays one script per Stream call.
type fakeProvider struct {
	scripts [][]step
	n       int
	onOpen  func(llm.Request)
	openErr func(llm.Request) error // if it returns an error, Stream fails with it (script not consumed)
	reqs    []llm.Request
}

func (p *fakeProvider) Stream(ctx context.Context, req llm.Request) (llm.Stream, error) {
	p.reqs = append(p.reqs, req)
	if p.onOpen != nil {
		p.onOpen(req)
	}
	if p.openErr != nil {
		if err := p.openErr(req); err != nil {
			return nil, err
		}
	}
	if p.n >= len(p.scripts) {
		return nil, errors.New("fake: no script left")
	}
	s := &fakeStream{ctx: ctx, steps: p.scripts[p.n]}
	p.n++
	return s, nil
}

type fakeStream struct {
	ctx   context.Context
	steps []step
}

func (s *fakeStream) Close() error { return nil }
func (s *fakeStream) Next() (llm.Chunk, error) {
	if len(s.steps) == 0 {
		return llm.Chunk{}, io.EOF
	}
	st := s.steps[0]
	s.steps = s.steps[1:]
	if st.sleep > 0 {
		time.Sleep(st.sleep)
	}
	if st.block {
		<-s.ctx.Done()
		return llm.Chunk{}, s.ctx.Err()
	}
	if st.err != nil {
		return llm.Chunk{}, st.err
	}
	if st.chunk == nil { // a pure sleep step: nothing in this chunk
		return llm.Chunk{}, nil
	}
	return *st.chunk, nil
}

type fakeTool struct {
	name   string
	schema string
	run    func(ctx context.Context, in json.RawMessage) (tool.Result, error)
	ran    int
}

func (f *fakeTool) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: f.name, Schema: json.RawMessage(f.schema)}
}
func (f *fakeTool) ReadOnly() bool                       { return true }
func (f *fakeTool) PermissionKey(json.RawMessage) string { return "" }
func (f *fakeTool) Run(ctx context.Context, in json.RawMessage) (tool.Result, error) {
	f.ran++
	return f.run(ctx, in)
}

func okTool(name string) *fakeTool {
	return &fakeTool{name: name, run: func(context.Context, json.RawMessage) (tool.Result, error) {
		return tool.Result{Content: "ok"}, nil
	}}
}

func newAgent(t *testing.T, p *fakeProvider, cfg Config, tools ...tool.Tool) *Agent {
	t.Helper()
	reg := tool.NewRegistry()
	for _, tl := range tools {
		if err := reg.Register(tl); err != nil {
			t.Fatal(err)
		}
	}
	cfg.Provider, cfg.Tools = p, reg
	cfg.AllowAllTools = cfg.Before == nil
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.backoff = func(int) time.Duration { return 0 }
	a.poolWait = 0
	return a
}

func drain(t *testing.T, a *Agent, ctx context.Context, input string) []Event {
	t.Helper()
	ch, err := a.Run(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	var evs []Event
	for e := range ch {
		evs = append(evs, e)
	}
	return evs
}

func endOf(t *testing.T, evs []Event) TurnEnd {
	t.Helper()
	te, ok := evs[len(evs)-1].(TurnEnd)
	if !ok {
		t.Fatalf("last event = %T, want TurnEnd", evs[len(evs)-1])
	}
	return te
}

func count[T Event](evs []Event) (n int) {
	for _, e := range evs {
		if _, ok := e.(T); ok {
			n++
		}
	}
	return
}

// validHistory fails if some assistant tool call has no following tool result.
func validHistory(t *testing.T, h []llm.Message) {
	t.Helper()
	for i, m := range h {
		for _, c := range m.ToolCalls {
			found := false
			for _, r := range h[i+1:] {
				if r.Role == llm.RoleTool && r.ToolCallID == c.ID {
					found = true
				}
			}
			if !found {
				t.Errorf("tool call %s has no result; history: %+v", c.ID, h)
			}
		}
	}
}

func TestLoopBasics(t *testing.T) {
	tests := []struct {
		name       string
		scripts    [][]step
		maxTurns   int
		wantReason string
		wantHist   int // messages after Run
		wantRan    int
	}{
		{"text only", [][]step{{text("hi"), fin("stop")}}, 0, "stop", 2, 0},
		{"length is retried", [][]step{{text("hi"), fin("length")}, {text("done"), fin("stop")}}, 0, "stop", 4, 0},
		{"tool then answer", [][]step{
			{call("c1", "echo", `{}`), fin("tool_calls")},
			{text("done"), fin("stop")},
		}, 0, "stop", 4, 1},
		{"max turns", [][]step{
			{call("c1", "echo", `{}`)},
			{call("c2", "echo", `{}`)},
		}, 2, "max_turns", 5, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			echo := okTool("echo")
			a := newAgent(t, &fakeProvider{scripts: tt.scripts}, Config{MaxTurns: tt.maxTurns}, echo)
			evs := drain(t, a, context.Background(), "go")
			if r := endOf(t, evs).Reason; r != tt.wantReason {
				t.Errorf("reason = %q, want %q", r, tt.wantReason)
			}
			if len(a.history) != tt.wantHist || echo.ran != tt.wantRan {
				t.Errorf("history = %d, ran = %d; want %d, %d", len(a.history), echo.ran, tt.wantHist, tt.wantRan)
			}
			if _, ok := evs[0].(TurnStart); !ok {
				t.Errorf("first event = %T", evs[0])
			}
			validHistory(t, a.history)
		})
	}
}

func TestLoopDetectedThreeInARow(t *testing.T) {
	bad := &fakeTool{name: "bad", run: func(context.Context, json.RawMessage) (tool.Result, error) {
		return tool.Result{}, errors.New("disk on fire")
	}}
	usage := func(in int) step {
		return step{chunk: &llm.Chunk{Usage: &llm.Usage{InputTokens: in, CostUSD: 0.25}}}
	}
	const args = `{"path":"x"}`
	p := &fakeProvider{scripts: [][]step{
		{call("c1", "bad", args), usage(10)},
		{call("c2", "bad", args), usage(10)},
		{call("c3", "bad", args), usage(10)},
	}}
	a := newAgent(t, p, Config{}, bad)
	evs := drain(t, a, context.Background(), "go")
	te := endOf(t, evs)
	if te.Reason != ReasonLoopDetected {
		t.Fatalf("reason = %q, want %q", te.Reason, ReasonLoopDetected)
	}
	if p.n != 3 {
		t.Errorf("model calls = %d, want 3: no call after the third failure", p.n)
	}
	if bad.ran != 3 {
		t.Errorf("tool ran %d times, want 3", bad.ran)
	}
	if n := count[Error](evs); n != 0 {
		t.Errorf("Error events = %d, want 0: a detected loop is not a failure", n)
	}
	want := llm.Usage{InputTokens: 30, CostUSD: 0.75}
	if te.Usage != want {
		t.Errorf("usage = %+v, want %+v (the Run total)", te.Usage, want)
	}
	validHistory(t, a.history)
}

func TestLoopResetsOnSuccessOrChange(t *testing.T) {
	bad := func() *fakeTool {
		return &fakeTool{name: "bad", run: func(context.Context, json.RawMessage) (tool.Result, error) {
			return tool.Result{}, errors.New("disk on fire")
		}}
	}
	byPath := func() *fakeTool {
		return &fakeTool{name: "bad", run: func(_ context.Context, in json.RawMessage) (tool.Result, error) {
			return tool.Result{}, fmt.Errorf("no such file: %s", in)
		}}
	}
	flaky := func() *fakeTool {
		n := 0
		return &fakeTool{name: "bad", run: func(context.Context, json.RawMessage) (tool.Result, error) {
			n++
			return tool.Result{}, fmt.Errorf("failure %d", n)
		}}
	}
	tests := []struct {
		name    string
		scripts [][]step
		tools   []tool.Tool
	}{
		{
			"a success resets the streak", [][]step{
				{call("c1", "bad", `{}`)},
				{call("c2", "bad", `{}`)},
				{call("c3", "echo", `{}`)},
				{call("c4", "bad", `{}`)},
				{call("c5", "bad", `{}`)},
				{text("done"), fin("stop")},
			}, []tool.Tool{bad(), okTool("echo")},
		},
		{
			"different arguments reset the streak", [][]step{
				{call("c1", "bad", `{"path":"a"}`)},
				{call("c2", "bad", `{"path":"a"}`)},
				{call("c3", "bad", `{"path":"b"}`)},
				{call("c4", "bad", `{"path":"a"}`)},
				{call("c5", "bad", `{"path":"a"}`)},
				{text("done"), fin("stop")},
			}, []tool.Tool{byPath()},
		},
		{
			"different output resets the streak", [][]step{
				{call("c1", "bad", `{}`)},
				{call("c2", "bad", `{}`)},
				{call("c3", "bad", `{}`)},
				{call("c4", "bad", `{}`)},
				{text("done"), fin("stop")},
			}, []tool.Tool{flaky()},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &fakeProvider{scripts: tt.scripts}
			a := newAgent(t, p, Config{}, tt.tools...)
			evs := drain(t, a, context.Background(), "go")
			if r := endOf(t, evs).Reason; r != "stop" {
				t.Fatalf("reason = %q, want stop: the loop must not trigger", r)
			}
			if p.n != len(tt.scripts) {
				t.Errorf("model calls = %d, want %d", p.n, len(tt.scripts))
			}
			validHistory(t, a.history)
		})
	}
}

func TestDeniedStreakStops(t *testing.T) {
	denyAll := func(context.Context, llm.ToolCall) (Decision, error) {
		return Decision{Deny: true, Reason: "not allowed here"}, nil
	}
	// Five different calls: the loop detector needs the same arguments, so only
	// the denial count can stop this run.
	var scripts [][]step
	for i := range MaxDeniedStreak {
		scripts = append(scripts, []step{call(fmt.Sprintf("c%d", i+1), "bash", fmt.Sprintf(`{"command":"go test ./pkg%d"}`, i))})
	}
	p := &fakeProvider{scripts: scripts}
	bash := okTool("bash")
	a := newAgent(t, p, Config{Before: denyAll}, bash)
	evs := drain(t, a, context.Background(), "go")
	te := endOf(t, evs)
	if te.Reason != ReasonDeniedStreak {
		t.Fatalf("reason = %q, want %q", te.Reason, ReasonDeniedStreak)
	}
	if p.n != MaxDeniedStreak {
		t.Errorf("model calls = %d, want %d: no call after the fifth denial", p.n, MaxDeniedStreak)
	}
	if bash.ran != 0 {
		t.Errorf("tool ran %d times, want 0: every call is denied", bash.ran)
	}
	if n := count[Error](evs); n != 0 {
		t.Errorf("Error events = %d, want 0: a denied streak is not a failure", n)
	}
	denied := 0
	for _, e := range evs {
		if r, ok := e.(ToolResult); ok && r.Denied {
			denied++
		}
	}
	if denied != MaxDeniedStreak {
		t.Errorf("denied results = %d, want %d", denied, MaxDeniedStreak)
	}
	validHistory(t, a.history)
}

func TestDeniedStreakResetsOnAllowed(t *testing.T) {
	calls := 0
	denyButOne := func(context.Context, llm.ToolCall) (Decision, error) {
		calls++
		if calls == 5 {
			return Decision{}, nil
		}
		return Decision{Deny: true, Reason: "not allowed here"}, nil
	}
	// Four denials, one allowed call, four denials: the streak never reaches
	// MaxDeniedStreak, so the Run is free to finish normally.
	var scripts [][]step
	for i := range 2*MaxDeniedStreak - 1 {
		name := "bash"
		if i == MaxDeniedStreak-1 {
			name = "echo"
		}
		scripts = append(scripts, []step{call(fmt.Sprintf("c%d", i+1), name, fmt.Sprintf(`{"command":"run %d"}`, i))})
	}
	scripts = append(scripts, []step{text("done"), fin("stop")})
	p := &fakeProvider{scripts: scripts}
	a := newAgent(t, p, Config{Before: denyButOne}, okTool("bash"), okTool("echo"))
	evs := drain(t, a, context.Background(), "go")
	if r := endOf(t, evs).Reason; r != "stop" {
		t.Fatalf("reason = %q, want stop: an allowed call resets the streak", r)
	}
	if p.n != len(scripts) {
		t.Errorf("model calls = %d, want %d", p.n, len(scripts))
	}
	validHistory(t, a.history)
}

func TestMidStreamRetry(t *testing.T) {
	boom := &llm.StreamError{Retryable: true, Err: errors.New("boom")}
	fatal := &llm.StreamError{Retryable: false, Err: errors.New("fatal")}
	tests := []struct {
		name        string
		scripts     [][]step
		maxRetries  int
		wantReason  string
		wantRetries int
		wantContent string
	}{
		{"retry then ok", [][]step{{text("par"), {err: boom}}, {text("full"), fin("stop")}}, 3, "stop", 1, "full"},
		{"exhausted", [][]step{{{err: boom}}, {{err: boom}}, {{err: boom}}}, 2, "error", 2, ""},
		{"no retries allowed", [][]step{{{err: boom}}}, 0, "error", 0, ""},
		{"not retryable", [][]step{{text("x"), {err: fatal}}}, 5, "error", 0, ""},
		{"plain error", [][]step{{{err: errors.New("bad json")}}}, 5, "error", 0, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newAgent(t, &fakeProvider{scripts: tt.scripts}, Config{MaxRetries: tt.maxRetries})
			evs := drain(t, a, context.Background(), "go")
			if r := endOf(t, evs).Reason; r != tt.wantReason {
				t.Errorf("reason = %q, want %q", r, tt.wantReason)
			}
			for _, e := range evs {
				if r, ok := e.(Retry); ok && !r.Discarded {
					t.Errorf("mid-stream Retry must set Discarded")
				}
			}
			if n := count[Retry](evs); n != tt.wantRetries {
				t.Errorf("Retry events = %d, want %d", n, tt.wantRetries)
			}
			if tt.wantReason == "error" {
				if count[Error](evs) != 1 {
					t.Errorf("want one Error event")
				}
				return
			}
			if got := a.history[len(a.history)-1].Content; got != tt.wantContent {
				t.Errorf("content = %q, want %q (partial must be discarded)", got, tt.wantContent)
			}
		})
	}
}

func TestProviderDataConcatenated(t *testing.T) {
	pd := func(s string) step { return step{chunk: &llm.Chunk{ProviderData: json.RawMessage(s)}} }
	tests := []struct {
		name  string
		steps []step
		want  string
	}{
		{"arrays", []step{pd(`[{"a":1}]`), pd(`[{"b":2},{"c":3}]`)}, `[{"a":1},{"b":2},{"c":3}]`},
		{"non-array wrapped", []step{pd(`{"a":1}`)}, `[{"a":1}]`},
		{"none", []step{text("x")}, ``},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newAgent(t, &fakeProvider{scripts: [][]step{tt.steps}}, Config{})
			drain(t, a, context.Background(), "go")
			if got := string(a.history[1].ProviderData); got != tt.want {
				t.Errorf("ProviderData = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMalformed(t *testing.T) {
	bad := func(id string) step {
		return step{chunk: &llm.Chunk{ToolCall: &llm.ToolCall{ID: id, Name: "echo", Input: json.RawMessage(`"{oops"`), Malformed: true}}}
	}
	tests := []struct {
		name       string
		scripts    [][]step
		wantReason string
		wantErr    bool
	}{
		{"one then recovers", [][]step{{bad("c1")}, {text("sorry")}}, "stop", false},
		{"three in a row", [][]step{{bad("c1"), bad("c2"), bad("c3"), call("c4", "echo", `{}`)}}, "error", true},
		{"good call resets counter", [][]step{
			{bad("c1"), bad("c2"), call("c3", "echo", `{}`), bad("c4"), bad("c5")},
			{text("end")},
		}, "stop", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			echo := okTool("echo")
			a := newAgent(t, &fakeProvider{scripts: tt.scripts}, Config{}, echo)
			evs := drain(t, a, context.Background(), "go")
			if r := endOf(t, evs).Reason; r != tt.wantReason {
				t.Errorf("reason = %q, want %q", r, tt.wantReason)
			}
			if got := count[Error](evs) == 1; got != tt.wantErr {
				t.Errorf("Error event = %v, want %v", got, tt.wantErr)
			}
			validHistory(t, a.history)
			for _, e := range evs {
				if r, ok := e.(ToolResult); ok && r.Call.Malformed && !r.Result.IsError {
					t.Errorf("malformed call %s got non-error result", r.Call.ID)
				}
			}
			wantRan := 0
			if tt.name == "good call resets counter" {
				wantRan = 1
			}
			if echo.ran != wantRan {
				t.Errorf("tool ran %d times, want %d (malformed must not run)", echo.ran, wantRan)
			}
		})
	}
}

func TestExecutorHooks(t *testing.T) {
	boom := errors.New("hook broke")
	tests := []struct {
		name      string
		before    func(context.Context, llm.ToolCall) (Decision, error)
		wantRan   int
		wantAfter int
		wantInRes string
	}{
		{"nil hooks allow", nil, 1, 0, "ok"},
		{"allow", func(context.Context, llm.ToolCall) (Decision, error) { return Decision{}, nil }, 1, 1, "ok"},
		{"deny", func(context.Context, llm.ToolCall) (Decision, error) {
			return Decision{Deny: true, Reason: "nope"}, nil
		}, 0, 0, "nope"},
		{"before error", func(context.Context, llm.ToolCall) (Decision, error) { return Decision{}, boom }, 0, 0, "hook broke"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			echo := okTool("echo")
			after := 0
			cfg := Config{Before: tt.before}
			if tt.name != "nil hooks allow" {
				cfg.After = func(context.Context, llm.ToolCall, tool.Result) { after++ }
			}
			p := &fakeProvider{scripts: [][]step{{call("c1", "echo", `{}`)}, {text("end")}}}
			a := newAgent(t, p, cfg, echo)
			drain(t, a, context.Background(), "go")
			if echo.ran != tt.wantRan || after != tt.wantAfter {
				t.Errorf("ran = %d, after = %d; want %d, %d", echo.ran, after, tt.wantRan, tt.wantAfter)
			}
			if got := a.history[2].Content; !strings.Contains(got, tt.wantInRes) {
				t.Errorf("result = %q, want it to contain %q", got, tt.wantInRes)
			}
		})
	}
}

func TestToolFailuresReachModel(t *testing.T) {
	failing := &fakeTool{name: "bad", run: func(context.Context, json.RawMessage) (tool.Result, error) {
		return tool.Result{}, errors.New("disk on fire")
	}}
	p := &fakeProvider{scripts: [][]step{
		{call("c1", "bad", `{}`), call("c2", "ghost", `{}`)},
		{text("end")},
	}}
	a := newAgent(t, p, Config{}, failing)
	evs := drain(t, a, context.Background(), "go")
	if r := endOf(t, evs).Reason; r != "stop" {
		t.Fatalf("reason = %q", r)
	}
	if !strings.Contains(a.history[2].Content, "disk on fire") || !strings.Contains(a.history[3].Content, "unknown tool") {
		t.Errorf("history = %+v", a.history)
	}
}

func TestCancelMidStream(t *testing.T) {
	p := &fakeProvider{scripts: [][]step{{text("partial"), {block: true}}}}
	a := newAgent(t, p, Config{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := a.Run(ctx, "go")
	if err != nil {
		t.Fatal(err)
	}
	var evs []Event
	for e := range ch {
		evs = append(evs, e)
		if _, ok := e.(TextDelta); ok {
			cancel()
		}
	}
	if r := endOf(t, evs).Reason; r != ReasonCancelled {
		t.Errorf("reason = %q", r)
	}
	if count[Error](evs) != 0 {
		t.Errorf("cancellation must not emit Error")
	}
	if h := a.history; len(h) != 2 || h[1].Role != llm.RoleAssistant || h[1].Content != llm.InterruptedText {
		t.Errorf("want user + [interrupted] only (partial text dropped): %+v", a.history)
	}
	// agent is reusable and history stays valid
	p.scripts = append(p.scripts, []step{text("again")})
	if r := endOf(t, drain(t, a, context.Background(), "next")).Reason; r != "stop" {
		t.Errorf("rerun reason = %q", r)
	}
}

func TestCancelMidTool(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	slow := &fakeTool{name: "slow", run: func(ctx context.Context, _ json.RawMessage) (tool.Result, error) {
		cancel()
		<-ctx.Done()
		return tool.Result{Content: "late"}, nil
	}}
	next := okTool("next")
	p := &fakeProvider{scripts: [][]step{{call("c1", "slow", `{}`), call("c2", "next", `{}`)}}}
	a := newAgent(t, p, Config{}, slow, next)
	evs := drain(t, a, ctx, "go")
	if r := endOf(t, evs).Reason; r != ReasonCancelled {
		t.Errorf("reason = %q", r)
	}
	if next.ran != 0 {
		t.Errorf("second tool ran after cancel")
	}
	if n := count[ToolResult](evs); n != 2 {
		t.Errorf("ToolResult events = %d, want 2", n)
	}
	validHistory(t, a.history)
	if got := a.history[2].Content; got != "late\n(run cancelled afterwards)" {
		t.Errorf("completed tool result = %q", got)
	}
	if got := a.history[3].Content; got != "cancelled by user" {
		t.Errorf("unstarted tool result = %q", got)
	}
}

func TestBusy(t *testing.T) {
	p := &fakeProvider{scripts: [][]step{{{block: true}}}}
	a := newAgent(t, p, Config{})
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := a.Run(ctx, "go")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Run(context.Background(), "again"); !errors.Is(err, ErrBusy) {
		t.Errorf("err = %v, want ErrBusy", err)
	}
	cancel()
	for range ch {
	}
	p.scripts = append(p.scripts, []step{text("ok")})
	if _, err := a.Run(context.Background(), "after"); err != nil {
		t.Errorf("Run after finish: %v", err)
	}
}

func TestUsageSummed(t *testing.T) {
	u := func(in int, c float64) step {
		return step{chunk: &llm.Chunk{Usage: &llm.Usage{InputTokens: in, CostUSD: c}}}
	}
	p := &fakeProvider{scripts: [][]step{{call("c1", "echo", `{}`), u(10, 0.5)}, {u(20, 0.25)}}}
	a := newAgent(t, p, Config{}, okTool("echo"))
	evs := drain(t, a, context.Background(), "go")
	want := llm.Usage{InputTokens: 30, CostUSD: 0.75}
	if got := endOf(t, evs).Usage; !reflect.DeepEqual(got, want) {
		t.Errorf("usage = %+v, want %+v", got, want)
	}
}

// costlyProvider returns a provider with n scripts, each asking for the echo
// tool and costing $0.10.
func costlyProvider(n int) *fakeProvider {
	p := &fakeProvider{}
	for i := range n {
		p.scripts = append(p.scripts, []step{
			call("c"+string(rune('1'+i)), "echo", `{}`),
			{chunk: &llm.Chunk{Usage: &llm.Usage{CostUSD: 0.10}}},
		})
	}
	return p
}

func TestMaxCostStopsBeforeNextCall(t *testing.T) {
	p := costlyProvider(10)
	echo := okTool("echo")
	a := newAgent(t, p, Config{MaxCostUSD: 0.25}, echo)
	evs := drain(t, a, context.Background(), "go")
	if r := endOf(t, evs).Reason; r != ReasonMaxCost {
		t.Errorf("reason = %q, want %q", r, ReasonMaxCost)
	}
	if p.n != 3 || echo.ran != 3 {
		t.Errorf("model calls = %d, tool runs = %d; want 3 and 3", p.n, echo.ran)
	}
	validHistory(t, a.history)
	if last := a.history[len(a.history)-1]; last.Role != llm.RoleTool || last.ToolCallID != "c3" {
		t.Errorf("last history message = %+v, want the result of c3", last)
	}
}

func TestMaxCostZeroUnlimited(t *testing.T) {
	p := costlyProvider(5)
	a := newAgent(t, p, Config{MaxTurns: 5}, okTool("echo"))
	evs := drain(t, a, context.Background(), "go")
	if r := endOf(t, evs).Reason; r != ReasonMaxTurns {
		t.Errorf("reason = %q, want %q", r, ReasonMaxTurns)
	}
	if p.n != 5 {
		t.Errorf("model calls = %d, want 5", p.n)
	}
}

// A consumer that stops reading must not leak the goroutine once ctx is cancelled.
func TestCancelReleasesGoroutineWithoutConsumer(t *testing.T) {
	p := &fakeProvider{scripts: [][]step{{text("a"), text("b"), text("c"), {block: true}}}}
	a := newAgent(t, p, Config{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := a.Run(ctx, "go")
	if err != nil {
		t.Fatal(err)
	}
	<-ch // TurnStart; the goroutine now blocks sending the next event
	cancel()
	deadline := time.After(5 * time.Second)
	for a.busy.Load() {
		select {
		case <-deadline:
			t.Fatal("goroutine still running after cancel with no consumer")
		case <-time.After(time.Millisecond):
		}
	}
}

func TestCostFallback(t *testing.T) {
	priced := catalog.Model{PromptPrice: 1, CompletionPrice: 2}
	tests := []struct {
		name  string
		info  catalog.Model
		usage llm.Usage
		want  float64
	}{
		{"provider cost kept", priced, llm.Usage{InputTokens: 10, CostUSD: 1}, 1},
		{"missing cost computed from catalog", priced, llm.Usage{InputTokens: 10, OutputTokens: 5}, 20},
		{"free model", catalog.Model{Free: true}, llm.Usage{InputTokens: 10}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := tt.usage
			p := &fakeProvider{scripts: [][]step{{text("hi"), {chunk: &llm.Chunk{FinishReason: "stop", Usage: &u}}}}}
			a := newAgent(t, p, Config{Model: ModelRef{ID: "m", Info: tt.info}})
			evs := drain(t, a, context.Background(), "x")
			if got := endOf(t, evs).Usage.CostUSD; got != tt.want {
				t.Fatalf("cost = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSessionIDSentToProvider(t *testing.T) {
	p := &fakeProvider{scripts: [][]step{{text("hi"), fin("stop")}}}
	a := newAgent(t, p, Config{SessionID: "sess-1"})
	drain(t, a, context.Background(), "x")
	if len(p.reqs) != 1 || p.reqs[0].SessionID != "sess-1" {
		t.Fatalf("reqs = %+v", p.reqs)
	}
}

func TestPermissionRequest(t *testing.T) {
	ask := func(context.Context, llm.ToolCall) (Decision, error) {
		return Decision{Ask: true, Reason: "needs ok"}, nil
	}
	tests := []struct {
		name      string
		reply     *Decision // nil: never answer, cancel instead
		wantRan   int
		wantInRes string
	}{
		{"allowed", &Decision{}, 1, "ok"},
		{"denied", &Decision{Deny: true, Reason: "no thanks"}, 0, "denied: no thanks"},
		{"reply still asking is denied", &Decision{Ask: true}, 0, "invalid permission reply"},
		{"cancelled while waiting", nil, 0, "cancelled by user"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			echo := okTool("echo")
			p := &fakeProvider{scripts: [][]step{{call("c1", "echo", `{}`)}, {text("end")}}}
			a := newAgent(t, p, Config{Before: ask}, echo)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ch, err := a.Run(ctx, "go")
			if err != nil {
				t.Fatal(err)
			}
			var evs []Event
			for e := range ch {
				evs = append(evs, e)
				if req, ok := e.(PermissionRequest); ok {
					if req.Call.Name != "echo" {
						t.Errorf("request for %q", req.Call.Name)
					}
					if tt.reply != nil {
						req.Reply <- *tt.reply
					} else {
						cancel()
					}
				}
			}
			if count[PermissionRequest](evs) != 1 {
				t.Fatalf("want one PermissionRequest, got %d", count[PermissionRequest](evs))
			}
			if echo.ran != tt.wantRan {
				t.Errorf("ran = %d, want %d", echo.ran, tt.wantRan)
			}
			var res tool.Result
			for _, e := range evs {
				if r, ok := e.(ToolResult); ok {
					res = r.Result
				}
			}
			if !strings.Contains(res.Content, tt.wantInRes) {
				t.Errorf("result = %q, want it to contain %q", res.Content, tt.wantInRes)
			}
			if tt.wantRan == 0 && !res.IsError {
				t.Error("refusal must be an error result for the model")
			}
		})
	}
}

func TestSchemaViolationIsMalformed(t *testing.T) {
	const schema = `{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`
	for _, tt := range []struct {
		name  string
		input string
	}{{"missing required", `{}`}, {"wrong type", `{"path":3}`}, {"not an object", `[1]`}} {
		t.Run(tt.name, func(t *testing.T) {
			rd := &fakeTool{name: "rd", schema: schema, run: okTool("rd").run}
			p := &fakeProvider{scripts: [][]step{{
				call("c1", "rd", tt.input), call("c2", "rd", tt.input), call("c3", "rd", tt.input),
			}}}
			a := newAgent(t, p, Config{}, rd)
			evs := drain(t, a, context.Background(), "go")
			if r := endOf(t, evs).Reason; r != ReasonError || count[Error](evs) != 1 {
				t.Errorf("reason = %q, want %q after 3 schema violations", r, ReasonError)
			}
			if rd.ran != 0 {
				t.Errorf("tool ran %d times, want 0", rd.ran)
			}
			validHistory(t, a.history)
		})
	}
}

func TestCheckInput(t *testing.T) {
	const schema = `{"type":"object","properties":{"s":{"type":"string"},"n":{"type":"integer"},"b":{"type":"boolean"},"a":{"type":"array"},"o":{"type":"object"},"f":{"type":"number"}},"required":["s"]}`
	tests := []struct {
		name, in string
		ok       bool
	}{
		{"all types", `{"s":"x","n":2,"b":true,"a":[],"o":{},"f":1.5}`, true},
		{"unknown property", `{"s":"x","z":1}`, true},
		{"missing required", `{"n":1}`, false},
		{"string wrong", `{"s":1}`, false},
		{"integer is fraction", `{"s":"x","n":1.5}`, false},
		{"bool wrong", `{"s":"x","b":"true"}`, false},
		{"array wrong", `{"s":"x","a":{}}`, false},
		{"object wrong", `{"s":"x","o":[]}`, false},
		{"null for string", `{"s":null}`, false},
		{"not an object", `"x"`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := checkInput(json.RawMessage(schema), json.RawMessage(tt.in)); (err == nil) != tt.ok {
				t.Errorf("err = %v, want ok=%v", err, tt.ok)
			}
		})
	}
	if checkInput(nil, json.RawMessage(`1`)) != nil {
		t.Error("empty schema must accept anything")
	}
}

func TestDiscardedAttemptUsageCounted(t *testing.T) {
	boom := &llm.StreamError{Retryable: true, Err: errors.New("boom")}
	u := func(in int) step { return step{chunk: &llm.Chunk{Usage: &llm.Usage{InputTokens: in, CostUSD: 0.1}}} }
	for _, tt := range []struct {
		name    string
		scripts [][]step
		want    int
	}{
		{"retry then ok", [][]step{{u(10), {err: boom}}, {u(20)}}, 30},
		{"exhausted", [][]step{{u(10), {err: boom}}, {u(5), {err: boom}}}, 15},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := newAgent(t, &fakeProvider{scripts: tt.scripts}, Config{MaxRetries: 1})
			if got := endOf(t, drain(t, a, context.Background(), "go")).Usage.InputTokens; got != tt.want {
				t.Errorf("input tokens = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestErrorLeavesInterruptedMarker(t *testing.T) {
	p := &fakeProvider{scripts: [][]step{{{err: errors.New("bad")}}, {text("ok")}}}
	a := newAgent(t, p, Config{})
	if r := endOf(t, drain(t, a, context.Background(), "one")).Reason; r != ReasonError {
		t.Fatalf("reason = %q", r)
	}
	if endOf(t, drain(t, a, context.Background(), "two")).Reason != "stop" {
		t.Fatal("second run failed")
	}
	want := []llm.Role{llm.RoleUser, llm.RoleAssistant, llm.RoleUser, llm.RoleAssistant}
	for i, m := range a.history {
		if m.Role != want[i] {
			t.Fatalf("roles broken at %d: %+v", i, a.history)
		}
	}
	if a.history[1].Content != llm.InterruptedText {
		t.Errorf("history[1] = %+v", a.history[1])
	}
}

// budgetProvider scripts calls tool-call turns, each asking for the echo tool
// and paying cost, plus a final turn that answers with text.
func budgetProvider(calls int, cost float64) *fakeProvider {
	p := &fakeProvider{}
	for i := 1; i <= calls; i++ {
		p.scripts = append(p.scripts, []step{
			call(fmt.Sprintf("c%d", i), "echo", `{}`),
			{chunk: &llm.Chunk{Usage: &llm.Usage{CostUSD: cost}}},
		})
	}
	return p
}

func TestBudgetNote(t *testing.T) {
	const tail = "; finish now: leave the work in a verifiable state (build and tests passing) and write your final summary]"
	tests := []struct {
		name     string
		maxTurns int
		maxCost  float64
		cost     float64 // billed per model call
		calls    int     // tool-call turns the provider scripts
		wantTurn int     // tool result that carries the note; 0 means none
		want     string  // the whole note
	}{
		{"turn limit 10", 10, 0, 0, 10, 8, "[budget: 2 turns left of 10 turns" + tail},
		{"turn limit 50", 50, 0, 0, 50, 40, "[budget: 10 turns left of 50 turns" + tail},
		{"turn limit below the minimum", 4, 0, 0, 4, 0, ""},
		{"limits not reached", 10, 0, 0, 3, 0, ""},
		{"turn and cost limit", 10, 2.5, 0.25, 10, 8, "[budget: 2 turns left of 10 turns and $0.50 left of $2.50" + tail},
		{"cost only", 4, 0.25, 0.1, 4, 2, "[budget: $0.05 left of $0.25" + tail},
		{"cost below a cent", 10, 0.009, 0.001, 10, 8, "[budget: 2 turns left of 10 turns and $0.0010 left of $0.0090" + tail},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := budgetProvider(tt.calls, tt.cost)
			p.scripts = append(p.scripts, []step{text("done"), fin("stop")})
			echo := okTool("echo")
			a := newAgent(t, p, Config{MaxTurns: tt.maxTurns, MaxCostUSD: tt.maxCost, System: "sys"}, echo)
			evs := drain(t, a, context.Background(), "go")
			validHistory(t, a.history)

			var got []int
			for i, m := range a.history {
				if !strings.Contains(m.Content, "[budget:") {
					continue
				}
				if m.Role != llm.RoleTool {
					t.Fatalf("note in a %s message at %d: %+v", m.Role, i, m)
				}
				got = append(got, i)
			}
			switch {
			case tt.wantTurn == 0 && len(got) != 0:
				t.Fatalf("note in %d messages, want none", len(got))
			case tt.wantTurn != 0 && len(got) != 1:
				t.Fatalf("note in %d messages, want exactly 1", len(got))
			case tt.wantTurn != 0:
				m := a.history[got[0]]
				if want := fmt.Sprintf("c%d", tt.wantTurn); m.ToolCallID != want {
					t.Errorf("note on %s, want %s", m.ToolCallID, want)
				}
				if want := "ok\n" + tt.want; m.Content != want {
					t.Errorf("content = %q, want %q", m.Content, want)
				}
			}

			// The note is what the model reads: it reaches a request, the system
			// prompt never carries it, and the tool result event keeps the tool's
			// own content.
			seen := false
			for _, req := range p.reqs {
				if strings.Contains(req.System, "[budget:") {
					t.Errorf("system prompt carries the note: %q", req.System)
				}
				for _, m := range req.Messages {
					if strings.Contains(m.Content, "[budget:") {
						seen = true
					}
				}
			}
			if seen != (tt.wantTurn != 0) {
				t.Errorf("note in requests = %v, want %v", seen, tt.wantTurn != 0)
			}
			for _, e := range evs {
				tr, ok := e.(ToolResult)
				if !ok {
					continue
				}
				if tr.Result.Content != "ok" {
					t.Errorf("tool result event = %q, want %q", tr.Result.Content, "ok")
				}
			}
		})
	}
}

// A Run that never makes another tool call after crossing the threshold sends
// nothing: the note rides on a tool result, and there is none.
func TestBudgetNoteNotSentWithoutToolCall(t *testing.T) {
	u := llm.Usage{CostUSD: 0.9}
	p := &fakeProvider{scripts: [][]step{{text("done"), fin("stop"), {chunk: &llm.Chunk{Usage: &u}}}}}
	a := newAgent(t, p, Config{MaxCostUSD: 1}, okTool("echo"))
	drain(t, a, context.Background(), "go")
	for _, m := range a.history {
		if strings.Contains(m.Content, "[budget:") {
			t.Fatalf("note sent without a following tool call: %+v", m)
		}
	}
}

func TestBudgetUSD(t *testing.T) {
	tests := []struct {
		in   float64
		want string
	}{
		{0, "$0.0000"},
		{0.005, "$0.0050"},
		{0.0099, "$0.0099"},
		{0.01, "$0.01"},
		{0.5, "$0.50"},
		{2.5, "$2.50"},
		{1234.5, "$1234.50"},
	}
	for _, tt := range tests {
		if got := usd(tt.in); got != tt.want {
			t.Errorf("usd(%v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestNewRequiresBefore checks that the safe path is the default: no Before
// hook is an error, unless the caller opts out with AllowAllTools.
func TestNewRequiresBefore(t *testing.T) {
	t.Parallel()
	deny := func(context.Context, llm.ToolCall) (Decision, error) { return Decision{Deny: true}, nil }
	for _, tt := range []struct {
		name    string
		cfg     Config
		wantErr bool
	}{
		{"no hook", Config{}, true},
		{"hook", Config{Before: deny}, false},
		{"explicit opt-out", Config{AllowAllTools: true}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a, err := New(tt.cfg)
			if (err != nil) != tt.wantErr || (a == nil) != tt.wantErr {
				t.Fatalf("New() = %v, %v; want error %v", a, err, tt.wantErr)
			}
		})
	}
}

// TestWarnCostUnknown checks the warning that --max-cost cannot be enforced:
// once per Run, only when a budget is set, the model is not free and the answered
// call cost nothing (the provider reported no cost and the catalog has no price).
func TestWarnCostUnknown(t *testing.T) {
	t.Parallel()
	priced := catalog.Model{PromptPrice: 1e-6, CompletionPrice: 1e-6}
	for _, tt := range []struct {
		name string
		max  float64
		info catalog.Model
		cost float64 // cost the provider reports
		want []string
	}{
		{"unknown cost", 1, catalog.Model{}, 0, []string{"cost of m is unknown; --max-cost cannot be enforced"}},
		{"no budget", 0, catalog.Model{}, 0, nil},
		{"provider reports the cost", 1, catalog.Model{}, 0.1, nil},
		{"catalog prices it", 1, priced, 0, nil},
		{"free model", 1, catalog.Model{Free: true}, 0, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			u := func() step {
				return step{chunk: &llm.Chunk{Usage: &llm.Usage{InputTokens: 1000, OutputTokens: 100, CostUSD: tt.cost}}}
			}
			p := &fakeProvider{scripts: [][]step{{call("c1", "echo", `{}`), u()}, {text("done"), u()}}}
			a := newAgent(t, p, Config{
				Model: ModelRef{ID: "m", Info: tt.info}, MaxCostUSD: tt.max,
				Warn: func(m string) { got = append(got, m) },
			}, okTool("echo"))
			drain(t, a, context.Background(), "go")
			if !slices.Equal(got, tt.want) {
				t.Errorf("warnings = %q, want %q (two turns: still one line)", got, tt.want)
			}
		})
	}
}

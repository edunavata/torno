package agent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/compact"
	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/llm/catalog"
	"github.com/edunavata/torno/internal/tool"
)

// Estimates are four runes per token: this result alone is worth more than
// compact.KeepTokens, so a split can only keep the group it belongs to.
const bigResultRunes = 4*compact.KeepTokens + 4000

// smallWindow is 20,000 tokens; at the default 0.80 threshold compaction starts
// at 16,000, which one big result reaches.
func smallWindow() ModelRef {
	return ModelRef{ID: "m", Info: catalog.Model{ContextWindow: 20000}}
}

// usageStep reports the usage of a response, like a provider does at the end.
func usageStep(in, out int) step {
	return step{chunk: &llm.Chunk{Usage: &llm.Usage{InputTokens: in, OutputTokens: out}}}
}

// bigTool returns a tool whose result fills more than compact.KeepTokens.
func bigTool(name string) *fakeTool {
	return &fakeTool{name: name, run: func(context.Context, json.RawMessage) (tool.Result, error) {
		return tool.Result{Content: strings.Repeat("x", bigResultRunes)}, nil
	}}
}

// compactionRecs returns the compaction records of a recorder.
func compactionRecs(r *fakeRecorder) []compactionRecord {
	var out []compactionRecord
	for _, rc := range r.recs {
		if rc.typ == RecordCompaction {
			out = append(out, rc.v.(compactionRecord))
		}
	}
	return out
}

func TestCompactsAboveThreshold(t *testing.T) {
	p := &fakeProvider{scripts: [][]step{
		{call("c1", "big", `{}`), usageStep(10, 1), fin(llm.FinishToolCalls)},
		{text("the summary"), usageStep(50, 2)}, // the summarizer's own request
		{text("done"), usageStep(20, 1), fin(llm.FinishStop)},
	}}
	r := &fakeRecorder{}
	a := newAgent(t, p, Config{Model: smallWindow(), Recorder: r}, bigTool("big"))
	evs := drain(t, a, context.Background(), "go")

	// A summary request went out with the older part of the history and no tools.
	if len(p.reqs) != 3 {
		t.Fatalf("requests = %d, want 3 (turn, summary, turn): %+v", len(p.reqs), p.reqs)
	}
	if got := p.reqs[1]; len(got.Messages) != 2 || got.Messages[0].Content != "go" || len(got.Tools) != 0 {
		t.Errorf("summary request = %+v, want the user message and no tools", got)
	}

	// The next request starts with the summary and keeps the recent tail.
	next := p.reqs[2].Messages
	if len(next) != 3 || !strings.HasPrefix(next[0].Content, compact.SummaryPrefix) || !strings.Contains(next[0].Content, "the summary") {
		t.Fatalf("next request = %+v, want a summary first", next)
	}
	if next[1].Role != llm.RoleAssistant || next[2].Role != llm.RoleTool || next[2].ToolCallID != "c1" {
		t.Errorf("kept tail = %+v, want the whole tool group", next[1:])
	}
	validHistory(t, a.history)

	// Compacted is emitted once, with the estimate of the history before it and
	// the estimate of the history that replaced it (the three messages the run
	// continues from; the answer is appended after the event).
	if n := count[Compacted](evs); n != 1 {
		t.Fatalf("Compacted events = %d, want 1", n)
	}
	wantAfter := compact.Estimate(a.history[:3], "", a.cfg.Tools.Specs())
	for _, e := range evs {
		c, ok := e.(Compacted)
		if !ok {
			continue
		}
		if c.Before < 16000 {
			t.Errorf("Compacted.Before = %d, want the estimate that crossed the threshold", c.Before)
		}
		if c.After != wantAfter {
			t.Errorf("Compacted.After = %d, want the estimate of the new history %d", c.After, wantAfter)
		}
	}

	// The summary message is synthetic, the kept tail keeps its record IDs. The
	// usage line of the first turn sits between the user message and the answer.
	if want := []string{"", "L3", "L4"}; !reflect.DeepEqual(a.ids[:3], want) {
		t.Errorf("ids = %v, want %v", a.ids[:3], want)
	}
	// The compaction line names the first kept message.
	recs := compactionRecs(r)
	if len(recs) != 1 || recs[0].Summary != "the summary" || recs[0].KeepsFrom != "L3" {
		t.Errorf("compaction records = %+v, want the summary and keeps_from L3", recs)
	}
	if te := endOf(t, evs); te.Reason != llm.FinishStop {
		t.Errorf("reason = %q", te.Reason)
	}
}

func TestNoCompactBelowThreshold(t *testing.T) {
	p := &fakeProvider{scripts: [][]step{
		{call("c1", "big", `{}`), usageStep(10, 1)},
		{text("done"), usageStep(20, 1), fin(llm.FinishStop)},
	}}
	r := &fakeRecorder{}
	a := newAgent(t, p, Config{Model: ModelRef{ID: "m", Info: catalog.Model{ContextWindow: 100000}}, Recorder: r}, bigTool("big"))
	evs := drain(t, a, context.Background(), "go")

	if len(p.reqs) != 2 {
		t.Fatalf("requests = %d, want 2 (no summary call)", len(p.reqs))
	}
	if got := p.reqs[1].Messages; len(got) != 3 || got[0].Content != "go" || strings.Contains(got[0].Content, compact.SummaryPrefix) {
		t.Errorf("request = %+v, want the untouched history", got)
	}
	if n := count[Compacted](evs); n != 0 {
		t.Errorf("Compacted events = %d, want 0", n)
	}
	if recs := compactionRecs(r); len(recs) != 0 {
		t.Errorf("compaction records = %+v, want none", recs)
	}
}

func TestCompactDisabled(t *testing.T) {
	p := &fakeProvider{scripts: [][]step{
		{call("c1", "big", `{}`), usageStep(10, 1)},
		{text("done"), usageStep(20, 1), fin(llm.FinishStop)},
	}}
	// The window and the history would compact; a negative threshold turns it off.
	a := newAgent(t, p, Config{Model: smallWindow(), CompactThreshold: -1}, bigTool("big"))
	evs := drain(t, a, context.Background(), "go")

	if len(p.reqs) != 2 {
		t.Fatalf("requests = %d, want 2 (no summary call)", len(p.reqs))
	}
	if n := count[Compacted](evs); n != 0 {
		t.Errorf("Compacted events = %d, want 0", n)
	}
	if got := p.reqs[1].Messages; len(got) != 3 || got[0].Content != "go" {
		t.Errorf("request = %+v, want the untouched history", got)
	}
}

func TestCompactSummaryErrorContinues(t *testing.T) {
	p := &fakeProvider{scripts: [][]step{
		{call("c1", "big", `{}`), usageStep(10, 1)},
		[]step{{err: perr(llm.KindTransient, 0)}}, // the summarizer fails
		{text("done"), usageStep(20, 1), fin(llm.FinishStop)},
	}}
	r := &fakeRecorder{}
	a := newAgent(t, p, Config{Model: smallWindow(), Recorder: r}, bigTool("big"))
	evs := drain(t, a, context.Background(), "go")

	// The Run goes on with the history it had: no Error, no turn end of its own.
	if n := count[Error](evs); n != 0 {
		t.Errorf("Error events = %d, want 0", n)
	}
	if te := endOf(t, evs); te.Reason != llm.FinishStop {
		t.Errorf("reason = %q", te.Reason)
	}
	if n := count[Compacted](evs); n != 0 {
		t.Errorf("Compacted events = %d, want 0", n)
	}
	if len(p.reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(p.reqs))
	}
	if got := p.reqs[2].Messages; len(got) != 3 || got[0].Content != "go" {
		t.Errorf("request = %+v, want the uncompacted history", got)
	}
	if recs := compactionRecs(r); len(recs) != 0 {
		t.Errorf("compaction records = %+v, want none", recs)
	}
	// The failed summary is not billed.
	if in := endOf(t, evs).Usage.InputTokens; in != 30 {
		t.Errorf("input tokens = %d, want 30 (no summary usage)", in)
	}
}

func TestCompactNeverSplitsToolGroup(t *testing.T) {
	p := &fakeProvider{scripts: [][]step{
		{call("c1", "small", `{}`), usageStep(10, 1)},
		{call("c2", "big", `{}`), usageStep(20, 1)},
		{text("the summary"), usageStep(50, 2)},
		{text("done"), usageStep(30, 1), fin(llm.FinishStop)},
	}}
	r := &fakeRecorder{}
	a := newAgent(t, p, Config{Model: smallWindow(), Recorder: r}, okTool("small"), bigTool("big"))
	evs := drain(t, a, context.Background(), "go")

	// The cut falls inside the second group: records are L1..L7, the messages
	// interleaved with one usage line per call, and the summary request is the
	// compactor's.
	if len(p.reqs) != 4 {
		t.Fatalf("requests = %d, want 4", len(p.reqs))
	}
	// The older part keeps the first group whole: its result travels with its call.
	older := p.reqs[2].Messages
	if len(older) != 4 || older[2].Role != llm.RoleTool || older[2].ToolCallID != "c1" {
		t.Errorf("summary request = %+v, want the c1 group whole", older)
	}
	// The recent part starts at the assistant that opened the second group, never
	// at its tool result.
	next := p.reqs[3].Messages
	if len(next) != 3 || next[1].Role != llm.RoleAssistant || len(next[1].ToolCalls) != 1 || next[1].ToolCalls[0].ID != "c2" {
		t.Fatalf("next request = %+v, want the summary followed by the whole c2 group", next)
	}
	if next[2].Role != llm.RoleTool || next[2].ToolCallID != "c2" {
		t.Errorf("tool result = %+v, want the result of c2", next[2])
	}
	validHistory(t, a.history)
	if recs := compactionRecs(r); len(recs) != 1 || recs[0].KeepsFrom != "L6" {
		t.Errorf("compaction records = %+v, want keeps_from L6 (the assistant, not its result)", recs)
	}
	if n := count[Compacted](evs); n != 1 {
		t.Errorf("Compacted events = %d, want 1", n)
	}
	if te := endOf(t, evs); te.Reason != llm.FinishStop {
		t.Errorf("reason = %q", te.Reason)
	}
}

func TestCompactDoesNotCountTurn(t *testing.T) {
	p := &fakeProvider{scripts: [][]step{
		{call("c1", "big", `{}`), usageStep(10, 1)},
		{text("the summary"), usageStep(50, 2)},
		{text("done"), usageStep(20, 1), fin(llm.FinishStop)},
	}}
	// Two turns: the tool turn and the answer. The summarizer's call must fit
	// between them without eating the second turn.
	a := newAgent(t, p, Config{Model: smallWindow(), MaxTurns: 2}, bigTool("big"))
	evs := drain(t, a, context.Background(), "go")

	if te := endOf(t, evs); te.Reason != llm.FinishStop {
		t.Fatalf("reason = %q, want the run to finish, not max_turns", te.Reason)
	}
	if n := count[UsageUpdate](evs); n != 2 {
		t.Errorf("UsageUpdate events = %d, want 2 (the summary call is not a turn)", n)
	}
	if n := count[Compacted](evs); n != 1 {
		t.Errorf("Compacted events = %d, want 1", n)
	}
	// Its usage is still paid for by the Run.
	if in := endOf(t, evs).Usage.InputTokens; in != 80 {
		t.Errorf("input tokens = %d, want 80 (10 + 50 summary + 20)", in)
	}
}

// TestObserveUsesLastAttempt: the tracker anchors on the attempt that answered
// the request, not on the sum of every attempt the call paid for. With the sum,
// one retried turn doubles the measured prompt and compacts too early.
func TestObserveUsesLastAttempt(t *testing.T) {
	boom := &llm.StreamError{Retryable: true, Err: errors.New("boom")}
	// 15,500 tokens: more than compact.KeepTokens, so the split has an older
	// part to summarize; 100 + 15,500 stays below the 16,000 threshold.
	big := &fakeTool{name: "big", run: func(context.Context, json.RawMessage) (tool.Result, error) {
		return tool.Result{Content: strings.Repeat("x", 15500*4)}, nil
	}}
	p := &fakeProvider{scripts: [][]step{
		{usageStep(20000, 1), {err: boom}}, // discarded, but billed
		{call("c1", "big", `{}`), usageStep(100, 1)},
		{text("done"), usageStep(10, 1), fin(llm.FinishStop)},
	}}
	a := newAgent(t, p, Config{Model: smallWindow(), MaxRetries: 1}, big)
	evs := drain(t, a, context.Background(), "go")

	// The answered attempt measured 100 tokens. Counting the discarded 20,000
	// again would cross the threshold and summarize.
	if n := count[Compacted](evs); n != 0 {
		t.Errorf("Compacted events = %d, want 0 (a discarded attempt is not the prompt size)", n)
	}
	if len(p.reqs) != 3 {
		t.Fatalf("requests = %d, want 3 (turn, retry, turn: no summary call)", len(p.reqs))
	}
	if te := endOf(t, evs); te.Reason != llm.FinishStop {
		t.Errorf("reason = %q", te.Reason)
	}
	// Billing still counts the discarded attempt.
	if in := endOf(t, evs).Usage.InputTokens; in != 20110 {
		t.Errorf("input tokens = %d, want 20110 (20000 + 100 + 10)", in)
	}
}

// TestCompactFailureNotRetried: one failed summarization disables compaction
// for the rest of the Run, so the remaining turns do not pay for the same
// failing request again.
func TestCompactFailureNotRetried(t *testing.T) {
	p := &fakeProvider{scripts: [][]step{
		{call("c1", "big", `{}`), usageStep(10, 1)},
		{usageStep(7, 0), {err: perr(llm.KindTransient, 0)}}, // the summarizer fails, billed
		{call("c2", "big", `{}`), usageStep(20, 1)},
		{text("done"), usageStep(30, 1), fin(llm.FinishStop)},
	}}
	r := &fakeRecorder{}
	a := newAgent(t, p, Config{Model: smallWindow(), Recorder: r}, bigTool("big"))
	evs := drain(t, a, context.Background(), "go")

	if len(p.reqs) != 4 {
		t.Fatalf("requests = %d, want 4 (turn, failed summary, turn, turn)", len(p.reqs))
	}
	if n := count[Compacted](evs); n != 0 {
		t.Errorf("Compacted events = %d, want 0", n)
	}
	if te := endOf(t, evs); te.Reason != llm.FinishStop {
		t.Errorf("reason = %q", te.Reason)
	}
	// The billed failed attempt is still part of the Run.
	if in := endOf(t, evs).Usage.InputTokens; in != 67 {
		t.Errorf("input tokens = %d, want 67 (10 + 7 + 20 + 30)", in)
	}
}

// TestTrackerResetAfterCompact: the baseline measured the history the summary
// replaced. Keeping it would make the next request look far bigger than it is,
// and the next compaction fire early.
func TestTrackerResetAfterCompact(t *testing.T) {
	boom := errors.New("no answer")
	p := &fakeProvider{
		scripts: [][]step{
			{call("c1", "big", `{}`), usageStep(100000, 1)},
			{text("the summary"), usageStep(50, 2)},
		},
		openErr: func(req llm.Request) error {
			if len(req.Messages) > 0 && strings.HasPrefix(req.Messages[0].Content, compact.SummaryPrefix) {
				return boom
			}
			return nil
		},
	}
	a := newAgent(t, p, Config{Model: smallWindow()}, bigTool("big"))
	evs := drain(t, a, context.Background(), "go")

	if n := count[Compacted](evs); n != 1 {
		t.Fatalf("Compacted events = %d, want 1", n)
	}
	if te := endOf(t, evs); te.Reason != ReasonError {
		t.Fatalf("reason = %q, want %q", te.Reason, ReasonError)
	}

	// The history was replaced, so the baseline that described it is gone.
	if got, want := a.tracker.Tokens(a.history, "", nil), compact.Estimate(a.history, "", nil); got != want {
		t.Errorf("Tokens after a compaction = %d, want the full estimate %d", got, want)
	}
}

// TestCompactPersistsBeforeMutating: the compaction line goes to the session
// before the history is replaced. If the session refuses it, the Run stops and
// the in-memory history is still the one the session holds.
func TestCompactPersistsBeforeMutating(t *testing.T) {
	p := &fakeProvider{scripts: [][]step{
		{call("c1", "big", `{}`), usageStep(10, 1)},
		{text("the summary"), usageStep(50, 2)},
	}}
	r := &fakeRecorder{failAt: 6} // 1..4 are the messages and the first usage line, 5 the summary's usage, 6 the compaction line
	a := newAgent(t, p, Config{Model: smallWindow(), Recorder: r}, bigTool("big"))
	evs := drain(t, a, context.Background(), "go")

	if te := endOf(t, evs); te.Reason != ReasonError {
		t.Fatalf("reason = %q, want %q", te.Reason, ReasonError)
	}
	if n := count[Error](evs); n != 1 {
		t.Errorf("Error events = %d, want 1", n)
	}
	if n := count[Compacted](evs); n != 0 {
		t.Errorf("Compacted events = %d, want 0 (nothing was replaced)", n)
	}
	if len(a.history) != 3 || a.history[0].Content != "go" {
		t.Errorf("history = %+v, want the uncompacted one", a.history)
	}
	for _, m := range a.history {
		if strings.HasPrefix(m.Content, compact.SummaryPrefix) {
			t.Errorf("history was compacted before the line was stored: %+v", a.history)
		}
	}
	if want := []string{"L1", "L3", "L4"}; !reflect.DeepEqual(a.ids, want) {
		t.Errorf("ids = %v, want %v", a.ids, want)
	}
	if len(p.reqs) != 2 {
		t.Errorf("requests = %d, want 2 (no turn after the failure)", len(p.reqs))
	}
}

// TestCancelDuringSummarize: cancelling while the summarizer is in flight ends
// the Run like a cancelled model call: no Error event, no further request.
func TestCancelDuringSummarize(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := &fakeProvider{
		scripts: [][]step{
			{call("c1", "big", `{}`), usageStep(10, 1)},
			{{block: true}}, // the summary request hangs until ctx is cancelled
		},
		onOpen: func(req llm.Request) {
			if len(req.Tools) == 0 { // the summarizer's request carries no tools
				cancel()
			}
		},
	}
	a := newAgent(t, p, Config{Model: smallWindow()}, bigTool("big"))
	evs := drain(t, a, ctx, "go")

	if te := endOf(t, evs); te.Reason != ReasonCancelled {
		t.Errorf("reason = %q, want %q", te.Reason, ReasonCancelled)
	}
	if n := count[Error](evs); n != 0 {
		t.Errorf("Error events = %d, want 0", n)
	}
	if n := count[Compacted](evs); n != 0 {
		t.Errorf("Compacted events = %d, want 0", n)
	}
	if len(p.reqs) != 2 {
		t.Errorf("requests = %d, want 2 (nothing after the cancellation)", len(p.reqs))
	}
	if len(a.history) != 3 || a.history[0].Content != "go" {
		t.Errorf("history = %+v, want the uncompacted one", a.history)
	}
}

// TestSecondCompactSkipsBridge: after a first compaction the history opens with
// the synthetic "[ok]" bridge Replace inserted. When the next cut would keep
// that bridge, it has to move into the older part: it carries no record ID, so
// a compaction line naming it as keeps_from could not be replayed.
func TestSecondCompactSkipsBridge(t *testing.T) {
	const tailTokens = 14900
	previous := compact.SummaryPrefix + strings.Repeat("s", 20000) // 5,009 tokens
	r := &fakeRecorder{}
	p := &fakeProvider{scripts: [][]step{{text("the new summary"), usageStep(50, 2)}}}
	a := newAgent(t, p, Config{Model: smallWindow(), Recorder: r})

	a.history = []llm.Message{
		{Role: llm.RoleUser, Content: previous},
		{Role: llm.RoleAssistant, Content: "[ok]"}, // the bridge of the first compaction
		{Role: llm.RoleUser, Content: "go"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "big", Input: json.RawMessage(`{}`)}}},
		{Role: llm.RoleTool, ToolCallID: "c1", Content: strings.Repeat("x", tailTokens*4)},
	}
	a.ids = []string{"", "", "L3", "L4", "L5"}

	var (
		evs    []Event
		total  llm.Usage
		failed bool
	)
	if _, err := a.maybeCompact(context.Background(), 1, &total, func(e Event) { evs = append(evs, e) }, &failed, false); err != nil {
		t.Fatalf("maybeCompact: %v", err)
	}

	// The bridge was summarized away with the older part, not kept as the tail.
	if got := p.reqs[0].Messages; len(got) != 3 || got[1].Content != "[ok]" {
		t.Errorf("summary request = %+v, want the previous summary and the bridge", got)
	}
	// The line names a real record, so the compaction can be replayed.
	recs := compactionRecs(r)
	if len(recs) != 1 || recs[0].KeepsFrom != "L3" {
		t.Errorf("compaction records = %+v, want keeps_from L3 (the user message, not the bridge)", recs)
	}
	if want := []string{"", "", "L3", "L4", "L5"}; !reflect.DeepEqual(a.ids, want) {
		t.Errorf("ids = %v, want %v", a.ids, want)
	}
	if len(a.history) != 5 || a.history[2].Content != "go" ||
		!strings.Contains(a.history[0].Content, "the new summary") {
		t.Errorf("history = %+v, want the new summary, its bridge and the kept tail", a.history)
	}
	if n := count[Compacted](evs); n != 1 {
		t.Errorf("Compacted events = %d, want 1", n)
	}
	if total.InputTokens != 50 {
		t.Errorf("input tokens = %d, want the summary's 50", total.InputTokens)
	}
}

// TestCompactAfterResumeRecords: a resumed Agent knows the line IDs of the
// messages it was resumed with, so the compaction it records names a real line
// of the session file. Without the seeded IDs there would be no keeps_from, the
// line would be skipped and a later resume could never replay the summary.
func TestCompactAfterResumeRecords(t *testing.T) {
	// What a resume reads back: a question and one tool result big enough to
	// cross the threshold on its own.
	resumed := []llm.Message{
		{Role: llm.RoleUser, Content: "old question"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "big", Input: json.RawMessage(`{}`)}}},
		{Role: llm.RoleTool, ToolCallID: "c1", Content: strings.Repeat("x", bigResultRunes)},
	}
	p := &fakeProvider{scripts: [][]step{{text("the summary"), usageStep(50, 2)}}}
	r := &fakeRecorder{}
	a := newAgent(t, p, Config{
		Model: smallWindow(), Recorder: r,
		History: resumed, HistoryIDs: []string{"L7", "L8", "L9"},
	})

	var (
		evs    []Event
		total  llm.Usage
		failed bool
	)
	if _, err := a.maybeCompact(context.Background(), 1, &total, func(e Event) { evs = append(evs, e) }, &failed, false); err != nil {
		t.Fatalf("maybeCompact: %v", err)
	}

	if n := count[Compacted](evs); n != 1 {
		t.Fatalf("Compacted events = %d, want 1", n)
	}
	// The line names the resumed message that opens the kept tail.
	recs := compactionRecs(r)
	if len(recs) != 1 || recs[0].Summary != "the summary" || recs[0].KeepsFrom != "L8" {
		t.Fatalf("compaction records = %+v, want the summary with keeps_from L8", recs)
	}
	// The summary is synthetic; the kept tail keeps the IDs it was resumed with.
	if want := []string{"", "L8", "L9"}; !reflect.DeepEqual(a.ids, want) {
		t.Errorf("ids = %v, want %v", a.ids, want)
	}
	if len(a.history) != 3 || !strings.HasPrefix(a.history[0].Content, compact.SummaryPrefix) ||
		a.history[1].Role != llm.RoleAssistant || a.history[2].ToolCallID != "c1" {
		t.Errorf("history = %+v, want the summary followed by the resumed tool group", a.history)
	}
	if total.InputTokens != 50 {
		t.Errorf("input tokens = %d, want the summary's 50", total.InputTokens)
	}
}

// overflowErr is what a provider returns when a request is bigger than the
// model's window.
func overflowErr() error {
	return &llm.ProviderError{
		Kind: llm.KindContextLength, Status: 400,
		Message: "This model's maximum context length is 20000 tokens",
	}
}

// overflowModel has a window wide enough that the threshold compaction never
// fires: an overflow test has to reach the provider with the history untouched.
func overflowModel() ModelRef {
	return ModelRef{ID: "m", Info: catalog.Model{ContextWindow: 100000}}
}

// bigResumedHistory is a resumed history with an older part worth summarizing:
// its first message alone is bigger than compact.KeepTokens.
func bigResumedHistory() ([]llm.Message, []string) {
	return []llm.Message{{Role: llm.RoleUser, Content: strings.Repeat("x", bigResultRunes)}},
		[]string{"L7"}
}

// retriesOf returns the Retry events of a Run.
func retriesOf(evs []Event) []Retry {
	var out []Retry
	for _, e := range evs {
		if r, ok := e.(Retry); ok {
			out = append(out, r)
		}
	}
	return out
}

// errOf returns the error of the first Error event.
func errOf(t *testing.T, evs []Event) error {
	t.Helper()
	for _, e := range evs {
		if e, ok := e.(Error); ok {
			return e.Err
		}
	}
	t.Fatal("no Error event")
	return nil
}

// TestOverflowCompactsAndRetries: a context-length rejection is not a failure of
// the model but of the request. The Agent compacts once, ignoring the threshold,
// and sends the same call again.
func TestOverflowCompactsAndRetries(t *testing.T) {
	history, ids := bigResumedHistory()
	rejected := false
	p := &fakeProvider{
		scripts: [][]step{
			{text("the summary"), usageStep(50, 2)}, // the summarizer's own request
			{text("done"), usageStep(20, 1), fin(llm.FinishStop)},
		},
		openErr: func(llm.Request) error {
			if rejected {
				return nil
			}
			rejected = true
			return overflowErr()
		},
	}
	r := &fakeRecorder{}
	a := newAgent(t, p, Config{Model: overflowModel(), Recorder: r, History: history, HistoryIDs: ids})
	evs := drain(t, a, context.Background(), "go")

	// The rejected call, the summary, and the same call again.
	if len(p.reqs) != 3 {
		t.Fatalf("requests = %d, want 3 (call, summary, retry): %+v", len(p.reqs), p.reqs)
	}
	// The first request was the history as it was: nothing was compacted before
	// the provider rejected it.
	if got := p.reqs[0].Messages; len(got) != 2 || got[0].Content != history[0].Content || got[1].Content != "go" {
		t.Errorf("first request = %+v, want the uncompacted history", got)
	}
	// The summarizer got the older part and no tools.
	if got := p.reqs[1]; len(got.Messages) != 2 || got.Messages[0].Content != history[0].Content || len(got.Tools) != 0 {
		t.Errorf("summary request = %+v, want the older part and no tools", got)
	}
	// The retried call was sent with the summary in front of the kept tail.
	next := p.reqs[2].Messages
	if len(next) != 3 || !strings.HasPrefix(next[0].Content, compact.SummaryPrefix) ||
		!strings.Contains(next[0].Content, "the summary") {
		t.Fatalf("retried request = %+v, want a summary first", next)
	}
	if next[1].Role != llm.RoleAssistant || next[2].Role != llm.RoleUser || next[2].Content != "go" {
		t.Errorf("kept tail = %+v, want the bridge and the user message", next[1:])
	}
	validHistory(t, a.history)

	// One forced compaction and one retry, and the Run finishes normally.
	if n := count[Compacted](evs); n != 1 {
		t.Errorf("Compacted events = %d, want 1", n)
	}
	if retries := retriesOf(evs); len(retries) != 1 || !retries[0].Discarded || retries[0].Wait != 0 {
		t.Errorf("Retry events = %+v, want one discarded retry without a wait", retries)
	}
	if n := count[Error](evs); n != 0 {
		t.Errorf("Error events = %d, want 0", n)
	}
	if te := endOf(t, evs); te.Reason != llm.FinishStop {
		t.Errorf("reason = %q, want %q", te.Reason, llm.FinishStop)
	}
	// The summary is billed to the Run like any other call.
	if in := endOf(t, evs).Usage.InputTokens; in != 70 {
		t.Errorf("input tokens = %d, want 70 (50 summary + 20 retry)", in)
	}
	// The compaction is recorded, and names the first kept message.
	if recs := compactionRecs(r); len(recs) != 1 || recs[0].Summary != "the summary" || recs[0].KeepsFrom != "L1" {
		t.Errorf("compaction records = %+v, want the summary with keeps_from L1", recs)
	}
}

// TestOverflowOnlyOncePerRun: the forced compaction is spent by the first
// rejection of a Run. A second one is fatal, whether it is the retry of the same
// call or a later turn.
func TestOverflowOnlyOncePerRun(t *testing.T) {
	t.Run("the retry is rejected again", func(t *testing.T) {
		history, ids := bigResumedHistory()
		p := &fakeProvider{
			scripts: [][]step{{text("the summary"), usageStep(50, 2)}},
			openErr: func(req llm.Request) error {
				if len(req.Tools) == 0 { // the summarizer's request carries no tools
					return nil
				}
				return overflowErr()
			},
		}
		a := newAgent(t, p, Config{Model: overflowModel(), History: history, HistoryIDs: ids}, okTool("echo"))
		evs := drain(t, a, context.Background(), "go")

		// No second compaction: call, summary, retry.
		if len(p.reqs) != 3 {
			t.Fatalf("requests = %d, want 3: %+v", len(p.reqs), p.reqs)
		}
		if n := count[Compacted](evs); n != 1 {
			t.Errorf("Compacted events = %d, want 1", n)
		}
		if retries := retriesOf(evs); len(retries) != 1 {
			t.Errorf("Retry events = %d, want 1 (nothing is retried without a compaction)", len(retries))
		}
		if n := count[Error](evs); n != 1 {
			t.Errorf("Error events = %d, want 1", n)
		}
		var pe *llm.ProviderError
		if err := errOf(t, evs); !errors.As(err, &pe) || pe.Kind != llm.KindContextLength {
			t.Errorf("error = %v, want the context-length rejection", err)
		}
		if te := endOf(t, evs); te.Reason != ReasonError {
			t.Errorf("reason = %q, want %q", te.Reason, ReasonError)
		}
	})

	t.Run("a later turn is rejected", func(t *testing.T) {
		history, ids := bigResumedHistory()
		calls := 0
		p := &fakeProvider{
			scripts: [][]step{
				{text("the summary"), usageStep(50, 2)}, // the summarizer's own request
				{call("c1", "echo", `{}`), fin(llm.FinishToolCalls)},
				{text("done"), fin(llm.FinishStop)},
			},
			openErr: func(llm.Request) error {
				calls++
				if calls == 1 || calls == 4 { // the two turns, not the summarizer
					return overflowErr()
				}
				return nil
			},
		}
		echo := okTool("echo")
		a := newAgent(t, p, Config{Model: overflowModel(), History: history, HistoryIDs: ids}, echo)
		evs := drain(t, a, context.Background(), "go")

		// The first rejection compacted and its call went through; the second
		// rejection of the same Run ends it without a second summary.
		if len(p.reqs) != 4 {
			t.Fatalf("requests = %d, want 4 (call, summary, retry, call): %+v", len(p.reqs), p.reqs)
		}
		if n := count[Compacted](evs); n != 1 {
			t.Errorf("Compacted events = %d, want 1", n)
		}
		if retries := retriesOf(evs); len(retries) != 1 {
			t.Errorf("Retry events = %d, want 1", len(retries))
		}
		if echo.ran != 1 {
			t.Errorf("tool ran %d times, want 1 (the retried call's tool)", echo.ran)
		}
		if n := count[Error](evs); n != 1 {
			t.Errorf("Error events = %d, want 1", n)
		}
		if te := endOf(t, evs); te.Reason != ReasonError {
			t.Errorf("reason = %q, want %q", te.Reason, ReasonError)
		}
	})
}

// TestOverflowNothingToCompact: with nothing older than the recent window to
// summarize there is no compaction to run, so the rejected call is not repeated.
func TestOverflowNothingToCompact(t *testing.T) {
	p := &fakeProvider{openErr: func(llm.Request) error { return overflowErr() }}
	a := newAgent(t, p, Config{Model: overflowModel()})
	evs := drain(t, a, context.Background(), "go")

	if len(p.reqs) != 1 {
		t.Fatalf("requests = %d, want 1 (no summary, no retry): %+v", len(p.reqs), p.reqs)
	}
	if n := count[Compacted](evs); n != 0 {
		t.Errorf("Compacted events = %d, want 0", n)
	}
	if retries := retriesOf(evs); len(retries) != 0 {
		t.Errorf("Retry events = %d, want 0", len(retries))
	}
	if n := count[Error](evs); n != 1 {
		t.Errorf("Error events = %d, want 1", n)
	}
	var pe *llm.ProviderError
	if err := errOf(t, evs); !errors.As(err, &pe) || pe.Kind != llm.KindContextLength {
		t.Errorf("error = %v, want the context-length rejection", err)
	}
	if te := endOf(t, evs); te.Reason != ReasonError {
		t.Errorf("reason = %q, want %q", te.Reason, ReasonError)
	}
	// The history is what the rejected call was sent with, plus the interrupted
	// marker a Run that ends with an error leaves behind.
	if len(a.history) != 2 || a.history[0].Content != "go" || a.history[1].Content != llm.InterruptedText {
		t.Errorf("history = %+v, want the user message alone", a.history)
	}
}

// TestOverflowCompactFails: when the summarization a rejection needs fails, the
// rejected call is not repeated and the Run ends with the provider's error.
func TestOverflowCompactFails(t *testing.T) {
	history, ids := bigResumedHistory()
	rejected := false
	p := &fakeProvider{
		scripts: [][]step{
			{usageStep(7, 0), {err: perr(llm.KindTransient, 0)}}, // the summarizer fails, billed
		},
		openErr: func(llm.Request) error {
			if rejected {
				return nil
			}
			rejected = true
			return overflowErr()
		},
	}
	a := newAgent(t, p, Config{Model: overflowModel(), History: history, HistoryIDs: ids})
	evs := drain(t, a, context.Background(), "go")

	if len(p.reqs) != 2 {
		t.Fatalf("requests = %d, want 2 (call, failed summary): %+v", len(p.reqs), p.reqs)
	}
	if n := count[Compacted](evs); n != 0 {
		t.Errorf("Compacted events = %d, want 0", n)
	}
	if retries := retriesOf(evs); len(retries) != 0 {
		t.Errorf("Retry events = %d, want 0 (nothing was compacted)", len(retries))
	}
	if n := count[Error](evs); n != 1 {
		t.Errorf("Error events = %d, want 1", n)
	}
	var pe *llm.ProviderError
	if err := errOf(t, evs); !errors.As(err, &pe) || pe.Kind != llm.KindContextLength {
		t.Errorf("error = %v, want the context-length rejection", err)
	}
	if te := endOf(t, evs); te.Reason != ReasonError {
		t.Errorf("reason = %q, want %q", te.Reason, ReasonError)
	}
	// The failed summarization was billed to the Run anyway.
	if in := endOf(t, evs).Usage.InputTokens; in != 7 {
		t.Errorf("input tokens = %d, want 7", in)
	}
	// The history still holds what the rejected call was sent with, plus the
	// interrupted marker a Run that ends with an error leaves behind.
	if len(a.history) != 3 || a.history[0].Content != history[0].Content ||
		a.history[1].Content != "go" || a.history[2].Content != llm.InterruptedText {
		t.Errorf("history = %+v, want the uncompacted one and [interrupted]", a.history)
	}
}

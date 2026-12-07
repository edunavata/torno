package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/edunavata/torno/internal/llm"
)

// failUsageRecorder fails only on usage lines: message lines are recorded.
type failUsageRecorder struct{ rec *fakeRecorder }

func (r *failUsageRecorder) Append(typ string, v any) (string, error) {
	if typ == RecordUsage {
		return "", errors.New("disk full")
	}
	return r.rec.Append(typ, v)
}

// TestUsageWriteFailureIsNotFatal: a failed usage line is logged and dropped,
// the Run still ends normally, the conversation keeps recording and a later Run
// is not poisoned by it.
func TestUsageWriteFailureIsNotFatal(t *testing.T) {
	p := &fakeProvider{scripts: [][]step{
		{call("c1", "echo", `{}`), usageStep(10, 1)},
		{text("done"), usageStep(20, 2)},
	}}
	r := &failUsageRecorder{&fakeRecorder{}}
	a := newAgent(t, p, Config{Recorder: r}, okTool("echo"))
	if te := endOf(t, drain(t, a, context.Background(), "go")); te.Reason != llm.FinishStop {
		t.Fatalf("reason = %q, want stop despite the failed usage line", te.Reason)
	}
	if msgs := messageRecs(r.rec); len(msgs) != 4 {
		t.Fatalf("recorded %d messages, want 4", len(msgs))
	}
	for _, rc := range r.rec.recs {
		if rc.typ != RecordMessage && rc.typ != RecordEnd {
			t.Errorf("record %+v, want a message line", rc)
		}
	}

	// The failure did not set the recorder error that stops later Runs.
	p.scripts = append(p.scripts, []step{text("again"), usageStep(5, 1)})
	if te := endOf(t, drain(t, a, context.Background(), "next")); te.Reason != llm.FinishStop {
		t.Errorf("second run reason = %q, want stop", te.Reason)
	}
}

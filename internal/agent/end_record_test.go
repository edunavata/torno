package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/edunavata/torno/internal/llm"
)

// TestEndRecordPersistsReason: every Run ends with one end line, the last line
// it writes, carrying the reason the TurnEnd reported and the number of model
// calls that were made.
func TestEndRecordPersistsReason(t *testing.T) {
	tests := []struct {
		name     string
		scripts  [][]step
		maxTurns int
		want     string // TurnEnd reason
		turns    int
	}{
		{"model finish reason", [][]step{{text("done")}}, 0, llm.FinishStop, 1},
		{"max turns", [][]step{
			{call("c1", "echo", `{}`)},
			{call("c2", "echo", `{}`)},
		}, 2, ReasonMaxTurns, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &fakeRecorder{}
			a := newAgent(t, &fakeProvider{scripts: tt.scripts}, Config{MaxTurns: tt.maxTurns, Recorder: r}, okTool("echo"))
			te := endOf(t, drain(t, a, context.Background(), "go"))
			if te.Reason != tt.want {
				t.Fatalf("reason = %q, want %q", te.Reason, tt.want)
			}

			var ends []rec
			for _, rc := range r.recs {
				if rc.typ == RecordEnd {
					ends = append(ends, rc)
				}
			}
			if len(ends) != 1 {
				t.Fatalf("end records = %+v, want exactly one", ends)
			}
			if last := r.recs[len(r.recs)-1]; last.typ != RecordEnd {
				t.Errorf("last record = %+v, want the end line", last)
			}
			want := endRecord{Reason: te.Reason, Turns: tt.turns}
			if got, ok := ends[0].v.(endRecord); !ok || got != want {
				t.Errorf("end record = %#v, want %#v", ends[0].v, want)
			}
		})
	}
}

// failEndRecorder fails only on end lines: message lines are recorded.
type failEndRecorder struct{ rec *fakeRecorder }

func (r *failEndRecorder) Append(typ string, v any) (string, error) {
	if typ == RecordEnd {
		return "", errors.New("disk full")
	}
	return r.rec.Append(typ, v)
}

// TestEndRecordWriteFailureIsNotFatal: a failed end line is logged and dropped,
// the Run still ends with the reason it had, the conversation keeps recording
// and a later Run is not poisoned by it.
func TestEndRecordWriteFailureIsNotFatal(t *testing.T) {
	p := &fakeProvider{scripts: [][]step{
		{call("c1", "echo", `{}`)},
		{text("done")},
	}}
	r := &failEndRecorder{&fakeRecorder{}}
	a := newAgent(t, p, Config{Recorder: r}, okTool("echo"))
	if te := endOf(t, drain(t, a, context.Background(), "go")); te.Reason != llm.FinishStop {
		t.Fatalf("reason = %q, want stop despite the failed end line", te.Reason)
	}
	if msgs := messageRecs(r.rec); len(msgs) != 4 {
		t.Fatalf("recorded %d messages, want 4", len(msgs))
	}
	for _, rc := range r.rec.recs {
		if rc.typ != RecordMessage {
			t.Errorf("record %+v, want a message line", rc)
		}
	}

	// The failure did not set the recorder error that stops later Runs.
	p.scripts = append(p.scripts, []step{text("again")})
	if te := endOf(t, drain(t, a, context.Background(), "next")); te.Reason != llm.FinishStop {
		t.Errorf("second run reason = %q, want stop", te.Reason)
	}
}

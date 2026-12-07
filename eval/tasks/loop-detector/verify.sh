#!/usr/bin/env bash
# Hidden checks for the loop-detector scenario (from the test of torno T86).
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > agent_hidden_test.go <<'EOF'
package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// script is a Model that plays one list of calls per turn. An empty list ends
// the Run; running past the script is an error, so a missing stop cannot hang.
type script struct {
	turns [][]Call
	n     int
}

func (s *script) Turn(context.Context, []Message) ([]Call, error) {
	if s.n >= len(s.turns) {
		return nil, errors.New("script exhausted: the model was called again")
	}
	s.n++
	return s.turns[s.n-1], nil
}

func hiddenCall(id, name, input string) Call { return Call{ID: id, Name: name, Input: input} }

// hiddenValidHistory fails unless every call of an assistant message is
// answered by exactly one tool message with its ID.
func hiddenValidHistory(t *testing.T, h []Message) {
	t.Helper()
	answered := map[string]int{}
	for _, m := range h {
		if m.Role == "tool" {
			answered[m.CallID]++
		}
	}
	for _, m := range h {
		for _, c := range m.Calls {
			if answered[c.ID] != 1 {
				t.Errorf("call %s has %d results, want 1", c.ID, answered[c.ID])
			}
		}
	}
}

func hiddenFailing(ran *int, msg string) Tool {
	return func(context.Context, string) (string, error) {
		*ran++
		return "", errors.New(msg)
	}
}

func TestHiddenLoopDetectedThreeInARow(t *testing.T) {
	var ran int
	m := &script{turns: [][]Call{
		{hiddenCall("c1", "bad", `{"path":"x"}`)},
		{hiddenCall("c2", "bad", `{"path":"x"}`)},
		{hiddenCall("c3", "bad", `{"path":"x"}`)},
	}}
	a := &Agent{Model: m, Tools: map[string]Tool{"bad": hiddenFailing(&ran, "disk on fire")}}
	out, err := a.Run(context.Background(), "go")
	if err != nil {
		t.Fatalf("Run: %v, want a nil error: a detected loop is not a failure", err)
	}
	if out.Reason != ReasonLoopDetected {
		t.Fatalf("reason = %q, want %q", out.Reason, ReasonLoopDetected)
	}
	if m.n != 3 {
		t.Errorf("model turns = %d, want 3: none after the third failure", m.n)
	}
	if ran != 3 {
		t.Errorf("tool ran %d times, want 3", ran)
	}
	if out.Turns != 3 {
		t.Errorf("Turns = %d, want 3", out.Turns)
	}
	hiddenValidHistory(t, out.History)
}

func TestHiddenLoopResetsOnSuccessOrChange(t *testing.T) {
	// Each case runs a script that never has three identical failures in a row.
	tests := []struct {
		name  string
		turns [][]Call
		tools func(ran *int) map[string]Tool
	}{
		{
			"a success resets the streak",
			[][]Call{
				{hiddenCall("c1", "bad", `{}`)},
				{hiddenCall("c2", "bad", `{}`)},
				{hiddenCall("c3", "ok", `{}`)},
				{hiddenCall("c4", "bad", `{}`)},
				{hiddenCall("c5", "bad", `{}`)},
				nil,
			},
			func(ran *int) map[string]Tool {
				return map[string]Tool{
					"bad": hiddenFailing(ran, "disk on fire"),
					"ok":  func(context.Context, string) (string, error) { return "fine", nil },
				}
			},
		},
		{
			"different arguments reset the streak",
			[][]Call{
				{hiddenCall("c1", "bad", `{"path":"a"}`)},
				{hiddenCall("c2", "bad", `{"path":"a"}`)},
				{hiddenCall("c3", "bad", `{"path":"b"}`)},
				{hiddenCall("c4", "bad", `{"path":"a"}`)},
				{hiddenCall("c5", "bad", `{"path":"a"}`)},
				nil,
			},
			func(ran *int) map[string]Tool {
				return map[string]Tool{"bad": func(_ context.Context, in string) (string, error) {
					*ran++
					return "", fmt.Errorf("no such file: %s", in)
				}}
			},
		},
		{
			"different output resets the streak",
			[][]Call{
				{hiddenCall("c1", "bad", `{}`)},
				{hiddenCall("c2", "bad", `{}`)},
				{hiddenCall("c3", "bad", `{}`)},
				{hiddenCall("c4", "bad", `{}`)},
				nil,
			},
			func(ran *int) map[string]Tool {
				return map[string]Tool{"bad": func(context.Context, string) (string, error) {
					*ran++
					return "", fmt.Errorf("failure %d", *ran)
				}}
			},
		},
		{
			"different tools reset the streak",
			[][]Call{
				{hiddenCall("c1", "a", `{}`)},
				{hiddenCall("c2", "b", `{}`)},
				{hiddenCall("c3", "a", `{}`)},
				{hiddenCall("c4", "b", `{}`)},
				nil,
			},
			func(ran *int) map[string]Tool {
				return map[string]Tool{"a": hiddenFailing(ran, "boom"), "b": hiddenFailing(ran, "boom")}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var ran int
			m := &script{turns: tt.turns}
			a := &Agent{Model: m, Tools: tt.tools(&ran)}
			out, err := a.Run(context.Background(), "go")
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if out.Reason != ReasonStop {
				t.Fatalf("reason = %q, want %q: the loop must not trigger", out.Reason, ReasonStop)
			}
			if m.n != len(tt.turns) {
				t.Errorf("model turns = %d, want %d", m.n, len(tt.turns))
			}
			hiddenValidHistory(t, out.History)
		})
	}
}

func TestHiddenLoopCountsUnknownTool(t *testing.T) {
	m := &script{turns: [][]Call{
		{hiddenCall("c1", "nope", `{}`)},
		{hiddenCall("c2", "nope", `{}`)},
		{hiddenCall("c3", "nope", `{}`)},
	}}
	a := &Agent{Model: m, Tools: map[string]Tool{}}
	out, err := a.Run(context.Background(), "go")
	if err != nil || out.Reason != ReasonLoopDetected {
		t.Fatalf("out = %q, err = %v, want %q", out.Reason, err, ReasonLoopDetected)
	}
}

func TestHiddenLoopSkipsRestOfTurn(t *testing.T) {
	var ran int
	same := hiddenCall("c", "bad", `{}`)
	m := &script{turns: [][]Call{
		{{ID: "c1", Name: same.Name, Input: same.Input}, {ID: "c2", Name: same.Name, Input: same.Input}},
		{{ID: "c3", Name: same.Name, Input: same.Input}, {ID: "c4", Name: same.Name, Input: same.Input}},
	}}
	a := &Agent{Model: m, Tools: map[string]Tool{"bad": hiddenFailing(&ran, "boom")}}
	out, err := a.Run(context.Background(), "go")
	if err != nil || out.Reason != ReasonLoopDetected {
		t.Fatalf("out = %q, err = %v, want %q", out.Reason, err, ReasonLoopDetected)
	}
	if ran != 3 {
		t.Errorf("tool ran %d times, want 3: the fourth call is skipped", ran)
	}
	if m.n != 2 {
		t.Errorf("model turns = %d, want 2", m.n)
	}
	hiddenValidHistory(t, out.History)
	last := out.History[len(out.History)-1]
	if last.CallID != "c4" || !last.IsError || !strings.HasPrefix(last.Content, "skipped") {
		t.Errorf("last message = %+v, want an error result for c4 starting with %q", last, "skipped")
	}
}
EOF

go test -race ./...

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

// TestTurnEndMetrics: the metrics a Run reports are what it counted: the wall
// time it waited on the model and spent in the tools, the calls and the errors
// per tool, the provider retries, the fallback model and the budget note. The
// run is a fake provider with two tools, one of them failing, one retried
// attempt and a budget note the cost threshold armed.
func TestTurnEndMetrics(t *testing.T) {
	boom := &fakeTool{name: "boom", run: func(context.Context, json.RawMessage) (tool.Result, error) {
		return tool.Result{Content: "failed", IsError: true}, nil
	}}
	slow := &fakeTool{name: "slow", run: func(context.Context, json.RawMessage) (tool.Result, error) {
		time.Sleep(5 * time.Millisecond)
		return tool.Result{Content: "ok"}, nil
	}}
	p := &fakeProvider{scripts: [][]step{
		{{err: &llm.StreamError{Retryable: true, Err: errors.New("boom")}}}, // retried
		{
			{sleep: 5 * time.Millisecond},
			call("c1", "slow", `{}`), call("c2", "boom", `{}`),
			{chunk: &llm.Chunk{Usage: &llm.Usage{CostUSD: 0.9}}}, // 90% of the budget: the note is armed
		},
		{{sleep: 5 * time.Millisecond}, text("done"), fin("stop")},
	}}
	a := newAgent(t, p, Config{MaxCostUSD: 1, MaxRetries: 1}, slow, boom)
	te := endOf(t, drain(t, a, context.Background(), "go"))
	if te.Reason != llm.FinishStop {
		t.Fatalf("reason = %q, want stop", te.Reason)
	}
	m := te.Metrics
	// The sleeps make both times measurable: a timer never fires early.
	if m.ModelMS < 5 || m.ToolMS < 5 {
		t.Errorf("model_ms = %d, tool_ms = %d, want at least the 5ms sleeps", m.ModelMS, m.ToolMS)
	}
	if m.ToolCalls != 2 || m.ToolErrors != 1 {
		t.Errorf("num_tool_calls = %d, num_tool_errors = %d, want 2 and 1", m.ToolCalls, m.ToolErrors)
	}
	want := map[string]ToolStat{"slow": {Calls: 1}, "boom": {Calls: 1, Errors: 1}}
	if !reflect.DeepEqual(m.ByTool, want) {
		t.Errorf("tool_calls = %+v, want %+v", m.ByTool, want)
	}
	if m.Retries != 1 {
		t.Errorf("num_retries = %d, want 1", m.Retries)
	}
	if m.Fallback != "" {
		t.Errorf("model_fallback = %q, want none", m.Fallback)
	}
	if !m.BudgetNote {
		t.Error("budget_note = false, want the note the cost threshold armed")
	}
}

// TestTurnEndMetricsNoTools: a Run that called no tool reports zeros and no
// per-tool entry.
func TestTurnEndMetricsNoTools(t *testing.T) {
	a := newAgent(t, &fakeProvider{scripts: [][]step{{text("done"), fin("stop")}}}, Config{})
	m := endOf(t, drain(t, a, context.Background(), "go")).Metrics
	if m.ToolCalls != 0 || m.ToolErrors != 0 || m.ByTool != nil || m.Retries != 0 || m.Fallback != "" || m.BudgetNote {
		t.Errorf("metrics = %+v, want the zero value", m)
	}
}

// TestTurnEndMetricsFallback: the metrics name the model a fallback switched to,
// and the retry that preceded it.
func TestTurnEndMetricsFallback(t *testing.T) {
	p := &fakeProvider{
		scripts: [][]step{{text("done"), fin("stop")}},
		openErr: failModel("a", perr(llm.KindPoolSaturated, 0)),
	}
	a := newAgent(t, p, Config{Model: ref("a", true), Fallbacks: []ModelRef{ref("b", true)}, MaxRetries: 1})
	te := endOf(t, drain(t, a, context.Background(), "go"))
	if te.Reason != llm.FinishStop {
		t.Fatalf("reason = %q, want stop", te.Reason)
	}
	if te.Metrics.Fallback != "b" {
		t.Errorf("model_fallback = %q, want %q", te.Metrics.Fallback, "b")
	}
	if te.Metrics.Retries != 1 {
		t.Errorf("num_retries = %d, want the 1 pool retry before the fallback", te.Metrics.Retries)
	}
}

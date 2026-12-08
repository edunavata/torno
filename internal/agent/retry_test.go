package agent

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/llm/catalog"
)

func perr(kind llm.ErrorKind, after time.Duration) error {
	return &llm.ProviderError{Kind: kind, Status: 429, Message: "m", RetryAfter: after}
}

func ref(id string, free bool) ModelRef { return ModelRef{ID: id, Info: catalog.Model{Free: free}} }

func TestDecide(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		attempt   int
		model     ModelRef
		fallbacks []ModelRef
		want      action
		wantInErr string
	}{
		{"pool: first a short retry", perr(llm.KindPoolSaturated, 0), 0, ref("a", true), []ModelRef{ref("b", true)}, actRetry, ""},
		{"pool: then fallback", perr(llm.KindPoolSaturated, 0), 1, ref("a", true), []ModelRef{ref("b", true)}, actFallback, ""},
		{"pool: no fallback left fails", perr(llm.KindPoolSaturated, 0), 1, ref("a", true), nil, actFail, "model a"},
		{"pool: never free to paid", perr(llm.KindPoolSaturated, 0), 1, ref("a", true), []ModelRef{ref("b", false)}, actFail, ""},
		{"pool: paid to free is fine", perr(llm.KindPoolSaturated, 0), 1, ref("a", false), []ModelRef{ref("b", true)}, actFallback, ""},
		{"own limit: short reset retries", perr(llm.KindRateLimit, 10*time.Second), 0, ref("a", true), []ModelRef{ref("b", true)}, actRetry, ""},
		{"own limit: long reset, no next, fails with the time", perr(llm.KindRateLimit, 3*time.Hour), 0, ref("a", true), nil, actFail, "resets in 3h0m0s"},
		{"own limit: long reset falls back when allowed", perr(llm.KindRateLimit, 3*time.Hour), 0, ref("a", true), []ModelRef{ref("b", true)}, actFallback, ""},
		{"own limit: long reset, free to paid refused, keeps the time", perr(llm.KindRateLimit, 3*time.Hour), 0, ref("a", true), []ModelRef{ref("b", false)}, actFail, "resets in 3h0m0s"},
		{"own limit: retries exhausted falls back to free", perr(llm.KindRateLimit, 0), 2, ref("a", true), []ModelRef{ref("b", true)}, actFallback, ""},
		{"own limit: retries exhausted, free to paid refused", perr(llm.KindRateLimit, 0), 2, ref("a", true), []ModelRef{ref("b", false)}, actFail, ""},
		{"own limit: retries exhausted, no next fails", perr(llm.KindRateLimit, 0), 2, ref("a", true), nil, actFail, "model a"},
		{"no credits: fallback only to a free model", perr(llm.KindNoCredits, 0), 0, ref("a", false), []ModelRef{ref("b", true)}, actFallback, ""},
		{"no credits: next is paid fails", perr(llm.KindNoCredits, 0), 0, ref("a", false), []ModelRef{ref("b", false)}, actFail, ""},
		{"no credits: no fallback fails", perr(llm.KindNoCredits, 0), 0, ref("a", false), nil, actFail, "insufficient credits"},
		{"unavailable model: fallback", perr(llm.KindModelUnavailable, 0), 0, ref("a", false), []ModelRef{ref("b", false)}, actFallback, ""},
		{"unavailable model: no fallback fails", perr(llm.KindModelUnavailable, 0), 0, ref("a", false), nil, actFail, ""},
		{"transient: retries", perr(llm.KindTransient, 0), 1, ref("a", true), []ModelRef{ref("b", true)}, actRetry, ""},
		{"transient: exhausted falls back", perr(llm.KindTransient, 0), 2, ref("a", true), []ModelRef{ref("b", true)}, actFallback, ""},
		{"transient: exhausted, nothing left", perr(llm.KindTransient, 0), 2, ref("a", true), nil, actFail, ""},
		{"fatal never retries", perr(llm.KindFatal, 0), 0, ref("a", true), []ModelRef{ref("b", true)}, actFail, ""},
		{"retryable stream error is transient", &llm.StreamError{Retryable: true, Err: errors.New("x")}, 0, ref("a", true), nil, actRetry, ""},
		{"non-retryable stream error", &llm.StreamError{Err: errors.New("x")}, 0, ref("a", true), nil, actFail, ""},
		{"plain error", errors.New("x"), 0, ref("a", true), []ModelRef{ref("b", true)}, actFail, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newAgent(t, &fakeProvider{}, Config{Model: tt.model, Fallbacks: tt.fallbacks, MaxRetries: 2})
			d := a.decide(tt.err, tt.attempt)
			if d.action != tt.want {
				t.Fatalf("action = %v, want %v (err %v)", d.action, tt.want, d.err)
			}
			if tt.wantInErr != "" && (d.err == nil || !strings.Contains(d.err.Error(), tt.wantInErr)) {
				t.Errorf("err = %v, want %q", d.err, tt.wantInErr)
			}
		})
	}
}

func TestPaidFallbackCeiling(t *testing.T) {
	paid := func(id string, price float64) ModelRef {
		return ModelRef{ID: id, Info: catalog.Model{CompletionPrice: price}}
	}
	tests := []struct {
		name  string
		allow bool
		next  ModelRef
		want  action
	}{
		{"flag off: cheap paid refused", false, paid("b", 0.1e-6), actFail},
		{"flag on: cheap paid", true, paid("b", 0.1e-6), actFallback},
		{"flag on: at the ceiling ($0.50)", true, paid("b", 0.50e-6), actFallback},
		{"flag on: exactly MaxFallbackCompletionPrice", true, paid("b", MaxFallbackCompletionPrice), actFallback},
		{"flag on: above the ceiling ($0.51) refused", true, paid("b", 0.51e-6), actFail},
		{"flag on: free still fine", true, ref("b", true), actFallback},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newAgent(t, &fakeProvider{}, Config{Model: ref("a", true), Fallbacks: []ModelRef{tt.next}, MaxRetries: 2, AllowPaidFallback: tt.allow})
			// Retries first: the pool 429 is retried once before it may fall back.
			if d := a.decide(perr(llm.KindPoolSaturated, 0), 0); d.action != actRetry {
				t.Fatalf("first attempt = %v, want retry", d.action)
			}
			if d := a.decide(perr(llm.KindPoolSaturated, 0), 1); d.action != tt.want {
				t.Fatalf("action = %v, want %v", d.action, tt.want)
			}
			if d := a.decide(perr(llm.KindRateLimit, 0), 2); d.action != tt.want { // 429 with retries exhausted
				t.Fatalf("rate limit: action = %v, want %v", d.action, tt.want)
			}
		})
	}
}

func TestPaidFallbackRun(t *testing.T) {
	cheap := ModelRef{ID: "b", Info: catalog.Model{CompletionPrice: 0.2e-6}}
	for _, allow := range []bool{true, false} {
		p := &fakeProvider{
			scripts: [][]step{{text("two"), fin("stop")}},
			openErr: failModel("a", perr(llm.KindPoolSaturated, 0)),
		}
		a := newAgent(t, p, Config{Model: ref("a", true), Fallbacks: []ModelRef{cheap}, MaxRetries: 5, AllowPaidFallback: allow})
		evs := drain(t, a, context.Background(), "go")
		var models []string
		for _, r := range p.reqs {
			models = append(models, r.Model)
		}
		got := strings.Join(models, ",")
		if allow && (got != "a,a,b" || endOf(t, evs).Reason != "stop") {
			t.Errorf("allow: calls %s, end %+v", got, endOf(t, evs))
		}
		if !allow && (got != "a,a" || endOf(t, evs).Reason == "stop") {
			t.Errorf("deny: calls %s, end %+v", got, endOf(t, evs))
		}
	}
}

func TestFallbackEventCarriesPrices(t *testing.T) {
	tests := []struct {
		name             string
		from, to         float64 // catalog completion prices, USD per token
		wantFrom, wantTo float64 // USD per 1M output tokens
	}{
		{"free to paid", 0, 0.2e-6, 0, 0.2},
		{"paid to cheaper", 2e-6, 0.2e-6, 2, 0.2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			primary := ModelRef{ID: "a", Info: catalog.Model{CompletionPrice: tt.from}}
			next := ModelRef{ID: "b", Info: catalog.Model{CompletionPrice: tt.to}}
			p := &fakeProvider{
				scripts: [][]step{{text("two"), fin("stop")}},
				openErr: failModel("a", perr(llm.KindPoolSaturated, 0)),
			}
			a := newAgent(t, p, Config{Model: primary, Fallbacks: []ModelRef{next}, MaxRetries: 5, AllowPaidFallback: true})
			evs := drain(t, a, context.Background(), "go")

			var fb ModelFallback
			for _, e := range evs {
				if f, ok := e.(ModelFallback); ok {
					fb = f
				}
			}
			if fb.From != "a" || fb.To != "b" ||
				math.Abs(fb.FromPrice-tt.wantFrom) > 1e-9 || math.Abs(fb.ToPrice-tt.wantTo) > 1e-9 {
				t.Fatalf("ModelFallback = %+v, want from %v and to %v per 1M", fb, tt.wantFrom, tt.wantTo)
			}
		})
	}
}

func TestRateLimitWaitHonorsRetryAfter(t *testing.T) {
	a := newAgent(t, &fakeProvider{}, Config{Model: ref("a", true), MaxRetries: 2})
	if d := a.decide(perr(llm.KindRateLimit, 20*time.Second), 0); d.action != actRetry || d.wait != 20*time.Second {
		t.Fatalf("decision = %+v", d)
	}
}

func failModel(id string, err error) func(llm.Request) error {
	return func(r llm.Request) error {
		if r.Model == id {
			return err
		}
		return nil
	}
}

// One owner of retries: the provider is called once per attempt, never nested.
func TestFallbackFlowAndSticky(t *testing.T) {
	p := &fakeProvider{
		scripts: [][]step{{text("one"), fin("stop")}, {text("two"), fin("stop")}},
		openErr: failModel("a", perr(llm.KindPoolSaturated, 0)),
	}
	a := newAgent(t, p, Config{Model: ref("a", true), Fallbacks: []ModelRef{ref("b", true)}, MaxRetries: 5})
	evs := drain(t, a, context.Background(), "go")

	var models []string
	for _, r := range p.reqs {
		models = append(models, r.Model)
	}
	if got := strings.Join(models, ","); got != "a,a,b" { // 1 short retry on a, then b
		t.Fatalf("provider calls = %s, want a,a,b", got)
	}
	var fb ModelFallback
	for _, e := range evs {
		if f, ok := e.(ModelFallback); ok {
			fb = f
		}
	}
	var pe *llm.ProviderError
	if fb.From != "a" || fb.To != "b" || !errors.As(fb.Reason, &pe) || pe.Kind != llm.KindPoolSaturated {
		t.Errorf("ModelFallback = %+v", fb)
	}
	if count[Retry](evs) != 1 || count[ModelFallback](evs) != 1 {
		t.Errorf("want one Retry and one ModelFallback, got %d and %d", count[Retry](evs), count[ModelFallback](evs))
	}
	if endOf(t, evs).Reason != "stop" || a.history[len(a.history)-1].Model != "b" {
		t.Errorf("end = %+v, last msg = %+v", endOf(t, evs), a.history[len(a.history)-1])
	}

	// Sticky: the next Run goes straight to b.
	p.reqs = nil
	drain(t, a, context.Background(), "again")
	if len(p.reqs) != 1 || p.reqs[0].Model != "b" {
		t.Errorf("second run requests = %+v, want only b", p.reqs)
	}
}

func TestFatalErrorsDoNotFallBack(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		wantInErr string
		wantCalls int
	}{
		{"no credits, next is paid", perr(llm.KindNoCredits, 0), "m", 1},
		{"fatal status", perr(llm.KindFatal, 0), "m", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &fakeProvider{openErr: func(llm.Request) error { return tt.err }}
			a := newAgent(t, p, Config{Model: ref("a", false), Fallbacks: []ModelRef{ref("b", false)}, MaxRetries: 5})
			evs := drain(t, a, context.Background(), "go")
			if len(p.reqs) != tt.wantCalls || count[Retry](evs) != 0 || count[ModelFallback](evs) != 0 {
				t.Errorf("calls = %d, events = %+v", len(p.reqs), evs)
			}
			var e Error
			for _, ev := range evs {
				if x, ok := ev.(Error); ok {
					e = x
				}
			}
			if e.Err == nil || !strings.Contains(e.Err.Error(), tt.wantInErr) || endOf(t, evs).Reason != ReasonError {
				t.Errorf("Error = %v, end = %+v", e.Err, endOf(t, evs))
			}
			validHistory(t, a.history)
		})
	}
}

// Reasoning and reasoning_details are only valid for the model that made them.
func TestFallbackDropsForeignReasoning(t *testing.T) {
	details := json.RawMessage(`[{"type":"reasoning.encrypted","data":"abc"}]`)
	var failA bool
	p := &fakeProvider{
		scripts: [][]step{
			{{chunk: &llm.Chunk{Reasoning: "thinking", ProviderData: details}}, call("c1", "echo", `{}`), fin("tool_calls")},
			{text("done"), fin("stop")},
		},
	}
	p.openErr = func(r llm.Request) error {
		if failA && r.Model == "a" {
			return perr(llm.KindModelUnavailable, 0)
		}
		return nil
	}
	a := newAgent(t, p, Config{Model: ref("a", true), Fallbacks: []ModelRef{ref("b", true)}}, okTool("echo"))

	// Turn 1 on a, tool call; then a disappears before the second model call.
	p.onOpen = func(r llm.Request) {
		if len(r.Messages) > 1 {
			failA = true
		}
	}
	// The first request has one message; the second (after the tool result) must fail on a.
	evs := drain(t, a, context.Background(), "go")
	if endOf(t, evs).Reason != "stop" {
		t.Fatalf("end = %+v", endOf(t, evs))
	}
	var toA, toB *llm.Request
	for i := range p.reqs {
		r := &p.reqs[i]
		if len(r.Messages) > 1 && r.Model == "a" && toA == nil {
			toA = r
		}
		if r.Model == "b" {
			toB = r
		}
	}
	if toA == nil || toB == nil {
		t.Fatalf("requests = %+v", p.reqs)
	}
	asst := func(r *llm.Request) llm.Message {
		for _, m := range r.Messages {
			if m.Role == llm.RoleAssistant {
				return m
			}
		}
		t.Fatal("no assistant message")
		return llm.Message{}
	}
	if m := asst(toA); m.Reasoning != "thinking" || string(m.ProviderData) != string(details) {
		t.Errorf("same model must keep reasoning, got %+v", m)
	}
	m := asst(toB)
	if m.Reasoning != "" || m.ProviderData != nil {
		t.Errorf("foreign reasoning resent to b: %+v", m)
	}
	if len(m.ToolCalls) != 1 || m.Model != "a" {
		t.Errorf("tool calls and origin must survive: %+v", m)
	}
	// History itself is untouched.
	if h := a.history[1]; h.Reasoning != "thinking" || h.ProviderData == nil {
		t.Errorf("history was modified: %+v", h)
	}
}

// Every request carries the effort of the current model, also after a fallback.
func TestRequestsCarryTheCurrentModelsEffort(t *testing.T) {
	withEffort := func(id, effort string) ModelRef { r := ref(id, true); r.Effort = effort; return r }
	tests := []struct {
		name      string
		primary   ModelRef
		fallbacks []ModelRef
		failA     bool
		want      string // "model:effort" per request
	}{
		{"primary effort", withEffort("a", "high"), nil, false, "a:high"},
		{"raw id has none", ref("a", true), nil, false, "a:"},
		{"fallback uses its own", withEffort("a", "high"), []ModelRef{withEffort("b", "low")}, true, "a:high,b:low"},
		{"fallback without effort does not inherit", withEffort("a", "high"), []ModelRef{ref("b", true)}, true, "a:high,b:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &fakeProvider{scripts: [][]step{{text("ok"), fin("stop")}}}
			if tt.failA {
				p.openErr = failModel("a", perr(llm.KindModelUnavailable, 0))
			}
			a := newAgent(t, p, Config{Model: tt.primary, Fallbacks: tt.fallbacks, MaxRetries: 5})
			drain(t, a, context.Background(), "go")
			var got []string
			for _, r := range p.reqs {
				got = append(got, r.Model+":"+r.Reasoning)
			}
			if strings.Join(got, ",") != tt.want {
				t.Fatalf("requests = %v, want %s", got, tt.want)
			}
		})
	}
}

package headless

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/agent"
	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

func events(es ...agent.Event) RunFunc {
	return func(context.Context, string) (<-chan agent.Event, error) {
		ch := make(chan agent.Event, len(es))
		for _, e := range es {
			ch <- e
		}
		close(ch)
		return ch, nil
	}
}

// testInit is the Init most tests hand to Run: the model and session the result
// assertions expect, plus the fields only the system event carries.
var testInit = Init{
	SessionID: "sid", SessionPath: "sp", Model: "m",
	PermissionMode: "default", Cwd: "/work", TornoVersion: "v0.0.0-test",
}

func TestRun(t *testing.T) {
	usage := llm.Usage{InputTokens: 3, CostUSD: 0.5}
	tests := []struct {
		name     string
		format   string
		run      RunFunc
		wantExit int
		wantOut  string // text mode: exact stdout
		wantSub  string // json mode
		wantRes  string
		wantErr  bool
	}{
		{
			name: "text success drops tool preamble", format: FormatText, wantExit: ExitOK, wantOut: "final\n",
			run: events(agent.TurnStart{}, agent.TextDelta{Text: "let me look"}, agent.ToolCallStart{},
				agent.UsageUpdate{}, agent.TextDelta{Text: "final"}, agent.UsageUpdate{},
				agent.TurnEnd{Usage: usage, Reason: "stop"}),
		},
		{
			name: "text error keeps partial text", format: FormatText, wantExit: ExitError, wantOut: "partial\n",
			run: events(agent.TextDelta{Text: "partial"}, agent.Error{Err: errors.New("boom")},
				agent.TurnEnd{Reason: agent.ReasonError}),
		},
		{
			name: "text cancelled", format: FormatText, wantExit: ExitCancelled,
			run: events(agent.TurnEnd{Reason: agent.ReasonCancelled}),
		},
		{
			name: "json success", format: FormatJSON, wantExit: ExitOK, wantSub: "success", wantRes: "ok",
			run: events(agent.TextDelta{Text: "ok"}, agent.UsageUpdate{}, agent.TurnEnd{Usage: usage, Reason: "stop"}),
		},
		{
			name: "json truncated is an error", format: FormatJSON, wantExit: ExitError, wantSub: "error_during_execution", wantRes: "cut",
			run: events(agent.TextDelta{Text: "cut"}, agent.TurnEnd{Reason: "length"}),
		},
		{
			name: "text truncated keeps partial text", format: FormatText, wantExit: ExitError, wantOut: "cut\n",
			run: events(agent.TextDelta{Text: "cut"}, agent.TurnEnd{Reason: "length"}),
		},
		{
			name: "json max turns", format: FormatJSON, wantExit: ExitMaxTurns, wantSub: "error_max_turns",
			run: events(agent.TurnEnd{Reason: agent.ReasonMaxTurns}),
		},
		{
			name: "json error", format: FormatJSON, wantExit: ExitError, wantSub: "error_during_execution",
			run: events(agent.Error{Err: errors.New("x")}, agent.TurnEnd{Reason: agent.ReasonError}),
		},
		{
			name: "json cancelled", format: FormatJSON, wantExit: ExitCancelled, wantSub: "cancelled",
			run: events(agent.TurnEnd{Reason: agent.ReasonCancelled}),
		},
		{
			name: "json discarded retry resets text", format: FormatJSON, wantExit: ExitOK, wantSub: "success", wantRes: "b",
			run: events(agent.TextDelta{Text: "a"}, agent.Retry{Discarded: true}, agent.TextDelta{Text: "b"},
				agent.TurnEnd{Reason: "stop"}),
		},
		{
			name: "channel closes without TurnEnd", format: FormatJSON, wantExit: ExitError, wantSub: "error_during_execution",
			run: events(),
		},
		{
			name: "run fails to start still emits the schema", format: FormatJSON, wantExit: ExitError, wantSub: "error_during_execution",
			run: func(context.Context, string) (<-chan agent.Event, error) { return nil, agent.ErrBusy },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			got := Run(context.Background(), &buf, nil, tt.format, nil, tt.run, "p", testInit)
			if got != tt.wantExit {
				t.Fatalf("exit = %d, want %d", got, tt.wantExit)
			}
			if tt.format == FormatText {
				if buf.String() != tt.wantOut {
					t.Fatalf("out = %q, want %q", buf.String(), tt.wantOut)
				}
				return
			}
			if tt.wantSub == "" {
				if buf.Len() != 0 {
					t.Fatalf("out = %q, want empty", buf.String())
				}
				return
			}
			var r result
			if err := json.Unmarshal(buf.Bytes(), &r); err != nil {
				t.Fatalf("invalid json %q: %v", buf.String(), err)
			}
			if r.Type != "result" || r.Subtype != tt.wantSub || r.IsError != (tt.wantExit != 0) ||
				r.Result != tt.wantRes || r.Model != "m" || r.SessionID != "sid" {
				t.Fatalf("result = %+v", r)
			}
		})
	}
}

// runOnce runs one fake run in format and returns the exit code plus, for the
// formats that encode a result object, the decoded one.
func runOnce(t *testing.T, format string, run RunFunc) (int, result) {
	t.Helper()
	var out bytes.Buffer
	code := Run(context.Background(), &out, nil, format, nil, run, "p", testInit)
	if format == FormatText {
		return code, result{}
	}
	lines := streamLines(t, out.Bytes())
	var r result
	if err := json.Unmarshal(lines[len(lines)-1], &r); err != nil {
		t.Fatal(err)
	}
	return code, r
}

// denied builds a run in which a deny rule refuses n calls and then end arrives:
// the consumer only sees the denied ToolResult of each call.
func denied(n int, end agent.Event) RunFunc {
	es := make([]agent.Event, 0, n+1)
	for range n {
		es = append(es, agent.ToolResult{
			Call:   llm.ToolCall{Name: "bash"},
			Result: tool.Result{Content: `tool "bash" denied: not allowed`, IsError: true},
			Denied: true,
		})
	}
	return events(append(es, end)...)
}

// asked builds a run in which -p mode denies n calls after asking for approval,
// with a fresh reply channel per call: the PermissionRequest and the denied
// ToolResult that answers it.
func asked(n int, end agent.Event) RunFunc {
	es := make([]agent.Event, 0, 2*n+1)
	for range n {
		call := llm.ToolCall{Name: "bash"}
		es = append(es,
			agent.PermissionRequest{Call: call, Reply: make(chan agent.Decision, 1)},
			agent.ToolResult{Call: call, Result: tool.Result{Content: `tool "bash" denied: -p mode`, IsError: true}, Denied: true},
		)
	}
	return events(append(es, end)...)
}

// allFormats is the set every exit-code test walks, so text and both JSON
// encodings agree on the code.
var allFormats = []string{FormatText, FormatJSON, FormatStreamJSON}

func TestRunExitCodeOK(t *testing.T) {
	tests := []struct {
		name string
		run  RunFunc
	}{
		{"answer", events(agent.TextDelta{Text: "ok"}, agent.TurnEnd{Reason: "stop"})},
		{"tool round trip", events(agent.ToolCallStart{}, agent.ToolResult{}, agent.TextDelta{Text: "ok"},
			agent.UsageUpdate{}, agent.TurnEnd{Reason: "stop"})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, format := range allFormats {
				code, res := runOnce(t, format, tt.run)
				if code != ExitOK {
					t.Fatalf("%s: exit = %d, want %d", format, code, ExitOK)
				}
				if format != FormatText && (res.Subtype != "success" || res.IsError || res.Error != "") {
					t.Fatalf("%s: result = %+v", format, res)
				}
			}
		})
	}
}

func TestRunExitCodeError(t *testing.T) {
	tests := []struct {
		name string
		run  RunFunc
	}{
		{"agent error", events(agent.TextDelta{Text: "partial"}, agent.Error{Err: errors.New("boom")},
			agent.TurnEnd{Reason: agent.ReasonError})},
		{"channel closes without TurnEnd", events()},
		{"truncated", events(agent.TextDelta{Text: "cut"}, agent.TurnEnd{Reason: "length"})},
		{"run fails to start", func(context.Context, string) (<-chan agent.Event, error) { return nil, agent.ErrBusy }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, format := range allFormats {
				code, res := runOnce(t, format, tt.run)
				if code != ExitError {
					t.Fatalf("%s: exit = %d, want %d", format, code, ExitError)
				}
				if format != FormatText && (res.Subtype != "error_during_execution" || !res.IsError || res.Error == "") {
					t.Fatalf("%s: result = %+v", format, res)
				}
			}
		})
	}
}

func TestRunExitCodeMaxTurns(t *testing.T) {
	for _, format := range allFormats {
		code, res := runOnce(t, format, events(agent.TurnEnd{Reason: agent.ReasonMaxTurns}))
		if code != ExitMaxTurns {
			t.Fatalf("%s: exit = %d, want %d", format, code, ExitMaxTurns)
		}
		if format != FormatText && (res.Subtype != "error_max_turns" || !res.IsError) {
			t.Fatalf("%s: result = %+v", format, res)
		}
	}
}

func TestRunExitCodeMaxCost(t *testing.T) {
	for _, format := range allFormats {
		code, res := runOnce(t, format, events(agent.TurnEnd{Reason: agent.ReasonMaxCost}))
		if code != ExitMaxCost || ExitMaxCost != 3 {
			t.Fatalf("%s: exit = %d, want 3", format, code)
		}
		if format != FormatText && (res.Subtype != "error_max_cost" || !res.IsError) {
			t.Fatalf("%s: result = %+v", format, res)
		}
	}
}

func TestRunExitCodeLoopDetected(t *testing.T) {
	tests := []struct {
		name     string
		run      RunFunc
		wantTool string // named by the error message; "" for a run with no tool result
	}{
		{"turn end alone", events(agent.TurnEnd{Reason: agent.ReasonLoopDetected}), ""},
		{"names the repeated tool", events(
			agent.ToolResult{Call: llm.ToolCall{Name: "bash"}, Result: tool.Result{Content: "boom", IsError: true}},
			agent.TurnEnd{Reason: agent.ReasonLoopDetected}), "bash"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, format := range allFormats {
				code, res := runOnce(t, format, tt.run)
				if code != ExitLoopDetected || ExitLoopDetected != 4 {
					t.Fatalf("%s: exit = %d, want 4", format, code)
				}
				if format == FormatText {
					continue
				}
				if res.Subtype != "error_loop_detected" || !res.IsError || res.Error == "" {
					t.Fatalf("%s: result = %+v", format, res)
				}
				if tt.wantTool != "" && !strings.Contains(res.Error, tt.wantTool) {
					t.Fatalf("%s: error = %q, want it to name %q", format, res.Error, tt.wantTool)
				}
			}
		})
	}
}

func TestExitCodeDeniedStreakIs5(t *testing.T) {
	run := events(agent.TurnEnd{Reason: agent.ReasonDeniedStreak})
	for _, format := range allFormats {
		code, res := runOnce(t, format, run)
		if code != ExitDeniedStreak || ExitDeniedStreak != 5 {
			t.Fatalf("%s: exit = %d, want 5", format, code)
		}
		if format != FormatText && res.Subtype != "error_denied_streak" {
			t.Fatalf("%s: subtype = %q, want error_denied_streak", format, res.Subtype)
		}
	}
}

// TestTextUsageLineOnStderr checks that in text format stdout holds exactly
// the answer and the usage line goes to the summary (stderr) writer.
func TestTextUsageLineOnStderr(t *testing.T) {
	end := agent.TurnEnd{Usage: llm.Usage{InputTokens: 1, OutputTokens: 2, CostUSD: 0.5}, Reason: "stop"}
	var out, sum bytes.Buffer
	Run(context.Background(), &out, &sum, FormatText, nil, events(agent.TextDelta{Text: "the answer"}, end), "p", testInit)
	if out.String() != "the answer\n" {
		t.Errorf("stdout = %q, want exactly the answer", out.String())
	}
	if !strings.HasPrefix(sum.String(), "model=m tokens in=1 out=2") {
		t.Errorf("stderr = %q, want the usage line", sum.String())
	}
}

func TestRunExitCodeDeniedStreak(t *testing.T) {
	tests := []struct {
		name     string
		run      RunFunc
		wantTool string // named by the error message; "" for a run with no denied result
	}{
		{"turn end alone", events(agent.TurnEnd{Reason: agent.ReasonDeniedStreak}), ""},
		{"names the last denied tool", events(
			agent.ToolResult{Call: llm.ToolCall{Name: "bash"}, Result: tool.Result{Content: `tool "bash" denied: nope`, IsError: true}, Denied: true},
			// The calls skipped after the streak are errors too, but not denials:
			// the message must still name the call the permission engine refused.
			agent.ToolResult{Call: llm.ToolCall{Name: "read"}, Result: tool.Result{Content: "skipped: too many permission denials", IsError: true}},
			agent.TurnEnd{Reason: agent.ReasonDeniedStreak}), "bash"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, format := range allFormats {
				code, res := runOnce(t, format, tt.run)
				if code != ExitDeniedStreak {
					t.Fatalf("%s: exit = %d, want %d", format, code, ExitDeniedStreak)
				}
				if format == FormatText {
					continue
				}
				if res.Subtype != "error_denied_streak" || !res.IsError || res.Error == "" {
					t.Fatalf("%s: result = %+v", format, res)
				}
				if tt.wantTool != "" && !strings.Contains(res.Error, tt.wantTool) {
					t.Fatalf("%s: error = %q, want it to name %q", format, res.Error, tt.wantTool)
				}
			}
		})
	}
}

func TestRunExitCodeCancelled(t *testing.T) {
	for _, format := range allFormats {
		code, res := runOnce(t, format, events(agent.TurnEnd{Reason: agent.ReasonCancelled}))
		if code != ExitCancelled {
			t.Fatalf("%s: exit = %d, want %d", format, code, ExitCancelled)
		}
		if format != FormatText && (res.Subtype != "cancelled" || !res.IsError) {
			t.Fatalf("%s: result = %+v", format, res)
		}
	}
}

// TestRunNumDenials covers both ways a tool result can be denied: a deny rule
// refusing the call, and the ask of -p mode. Every denied result counts, and a
// denial on its own never changes the exit code.
func TestRunNumDenials(t *testing.T) {
	tests := []struct {
		name     string
		deny     func(int, agent.Event) RunFunc
		end      agent.Event
		wantCode int
	}{
		{"deny rule denials do not change the code", denied, agent.TurnEnd{Reason: "stop"}, ExitOK},
		{"asked denials do not change the code", asked, agent.TurnEnd{Reason: "stop"}, ExitOK},
		{"the end reason still decides", denied, agent.TurnEnd{Reason: agent.ReasonMaxTurns}, ExitMaxTurns},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, format := range allFormats {
				code, res := runOnce(t, format, tt.deny(2, tt.end))
				if code != tt.wantCode {
					t.Fatalf("%s: exit = %d, want %d", format, code, tt.wantCode)
				}
				if format != FormatText && res.NumDenials != 2 {
					t.Fatalf("%s: num_denials = %d, want 2", format, res.NumDenials)
				}
			}
		})
	}
}

func TestRunJSONUsageAndTurns(t *testing.T) {
	var buf bytes.Buffer
	Run(context.Background(), &buf, nil, FormatJSON, nil, events(agent.UsageUpdate{}, agent.UsageUpdate{},
		agent.TurnEnd{Usage: llm.Usage{InputTokens: 7, CostUSD: 0.25}, Reason: "stop"}), "p", Init{Model: "m", SessionID: "s", SessionPath: "sp"})
	var r result
	if err := json.Unmarshal(buf.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.NumTurns != 2 || r.Usage.InputTokens != 7 || r.CostUSD != 0.25 {
		t.Fatalf("result = %+v", r)
	}
}

// TestRunResultMetrics: the result object carries the run metrics the agent
// counted, in both machine-readable formats.
func TestRunResultMetrics(t *testing.T) {
	end := agent.TurnEnd{Reason: "stop", Metrics: agent.Metrics{
		ModelMS: 3800, ToolMS: 410, ToolCalls: 4, ToolErrors: 1,
		ByTool: map[string]agent.ToolStat{
			"bash": {Calls: 3, Errors: 1},
			"read": {Calls: 1},
		},
		Retries: 1, Fallback: "b", BudgetNote: true,
	}}
	for _, format := range []string{FormatJSON, FormatStreamJSON} {
		t.Run(format, func(t *testing.T) {
			var out bytes.Buffer
			if code := Run(context.Background(), &out, nil, format, nil, events(end), "p", testInit); code != ExitOK {
				t.Fatalf("exit = %d", code)
			}
			line := out.Bytes()
			if format == FormatStreamJSON {
				lines := streamLines(t, out.Bytes())
				line = lines[len(lines)-1]
			}
			var got map[string]any
			if err := json.Unmarshal(line, &got); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{
				"model_ms": float64(3800), "tool_ms": float64(410),
				"num_tool_calls": float64(4), "num_tool_errors": float64(1),
				"num_retries": float64(1), "model_fallback": "b", "budget_note": true,
			}
			for k, v := range want {
				if got[k] != v {
					t.Errorf("%s = %v, want %v", k, got[k], v)
				}
			}
			wantTools := map[string]any{
				"bash": map[string]any{"calls": float64(3), "errors": float64(1)},
				"read": map[string]any{"calls": float64(1), "errors": float64(0)},
			}
			if !reflect.DeepEqual(got["tool_calls"], wantTools) {
				t.Errorf("tool_calls = %v, want %v", got["tool_calls"], wantTools)
			}
		})
	}
}

// TestRunResultMetricsNoTools: a run that called no tool, and a failure before a
// run, both report tool_calls as an empty object, never null, so a reader can
// index it.
func TestRunResultMetricsNoTools(t *testing.T) {
	var out bytes.Buffer
	if code := Run(context.Background(), &out, nil, FormatJSON, nil, events(agent.TurnEnd{Reason: "stop"}), "p", testInit); code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(out.String(), `"tool_calls":{}`) {
		t.Errorf("result = %s, want tool_calls to be an empty object", out.String())
	}

	var fail bytes.Buffer
	Fail(&fail, FormatJSON, errors.New("no usable model"), "m", "sid", "sp")
	if !strings.Contains(fail.String(), `"tool_calls":{}`) {
		t.Errorf("fail result = %s, want tool_calls to be an empty object", fail.String())
	}
}

func TestRunModelFallbackAndErrorField(t *testing.T) {
	boom := errors.New("HTTP 429: Provider returned error [provider=Google AI Studio limit_source=upstream_provider_shared_pool]")
	tests := []struct {
		name      string
		run       RunFunc
		wantModel string
		wantText  string
		wantErr   string
	}{
		{"model that answered is reported", events(agent.TextDelta{Text: "a"}, agent.ModelFallback{From: "m", To: "m2", Discarded: true},
			agent.TextDelta{Text: "b"}, agent.TurnEnd{Reason: "stop"}), "m2", "b", ""},
		{"error text reaches the json", events(agent.Error{Err: boom}, agent.TurnEnd{Reason: agent.ReasonError}), "m", "", boom.Error()},
		{"truncated message", events(agent.TurnEnd{Reason: "length"}), "m", "", "response truncated by max tokens"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			Run(context.Background(), &buf, nil, FormatJSON, nil, tt.run, "p", testInit)
			var r result
			if err := json.Unmarshal(buf.Bytes(), &r); err != nil {
				t.Fatal(err)
			}
			if r.Model != tt.wantModel || r.Result != tt.wantText || r.Error != tt.wantErr {
				t.Fatalf("result = %+v", r)
			}
			if tt.wantErr == "" && strings.Contains(buf.String(), `"error"`) {
				t.Errorf("error key must be absent on success: %s", buf.String())
			}
		})
	}
}

// The fallback log line carries the catalog prices, in USD per 1M output tokens.
func TestRunModelFallbackLogsPrices(t *testing.T) {
	var logbuf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logbuf, nil)))
	defer slog.SetDefault(prev)

	var out bytes.Buffer
	code := Run(context.Background(), &out, nil, FormatText, nil,
		events(agent.ModelFallback{From: "a", To: "b", FromPrice: 0, ToPrice: 0.2, Reason: errors.New("429")},
			agent.TextDelta{Text: "ok"}, agent.TurnEnd{Reason: "stop"}),
		"p", testInit)
	if code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
	got := logbuf.String()
	for _, want := range []string{"model fallback", "from_price_per_1m=0", "to_price_per_1m=0.2"} {
		if !strings.Contains(got, want) {
			t.Errorf("log = %q, want %q", got, want)
		}
	}
}

// Every failure path emits the same keys as success, so a harness can parse them all.
func TestFailSameSchema(t *testing.T) {
	keys := func(b []byte) []string {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		var ks []string
		for k := range m {
			if k != "error" {
				ks = append(ks, k)
			}
		}
		sort.Strings(ks)
		return ks
	}
	var ok, fail bytes.Buffer
	Run(context.Background(), &ok, nil, FormatJSON, nil, events(agent.TurnEnd{Reason: "stop"}), "p", testInit)
	if code := Fail(&fail, FormatJSON, errors.New("no usable model"), "m", "sid", "sp"); code != ExitError {
		t.Fatalf("exit = %d", code)
	}
	if a, b := strings.Join(keys(ok.Bytes()), ","), strings.Join(keys(fail.Bytes()), ","); a != b {
		t.Fatalf("keys differ:\n ok:   %s\n fail: %s", a, b)
	}
	var r result
	json.Unmarshal(fail.Bytes(), &r)
	if !r.IsError || r.Subtype != "error_during_execution" || r.Error != "no usable model" || r.Type != "result" {
		t.Fatalf("result = %+v", r)
	}
}

func TestRunSummaryLine(t *testing.T) {
	end := agent.TurnEnd{Usage: llm.Usage{InputTokens: 12, OutputTokens: 3, CachedTokens: 5, CostUSD: 0.00123}, Reason: "stop"}
	tests := []struct {
		name    string
		format  string
		summary bool
		want    string
	}{
		{"text prints the line", FormatText, true, "model=m tokens in=12 out=3 cached=5 cost=$0.0012\n"},
		{"quiet (nil writer) silences it", FormatText, false, ""},
		{"json has no line", FormatJSON, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, sum bytes.Buffer
			var sw io.Writer
			if tt.summary {
				sw = &sum
			}
			Run(context.Background(), &out, sw, tt.format, nil, events(agent.TextDelta{Text: "x"}, end), "p", testInit)
			if sum.String() != tt.want {
				t.Fatalf("summary = %q, want %q", sum.String(), tt.want)
			}
		})
	}
}

func TestRunDeniesPermissionRequests(t *testing.T) {
	reply := make(chan agent.Decision, 1)
	run := events(agent.PermissionRequest{Call: llm.ToolCall{Name: "bash"}, Reply: reply},
		agent.TextDelta{Text: "ok"}, agent.TurnEnd{Reason: "stop"})
	var out, errw bytes.Buffer
	if code := Run(context.Background(), &out, &errw, FormatText, nil, run, "p", Init{Model: "m", SessionID: "s", SessionPath: "sp"}); code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
	d := <-reply
	if !d.Deny || !strings.Contains(d.Reason, "-p mode") {
		t.Errorf("reply = %+v", d)
	}
	if !strings.Contains(d.Reason, "requires approval") || !strings.Contains(d.Reason, "do not retry") {
		t.Errorf("reason = %q, want the fallback and the hint", d.Reason)
	}
}

func TestRunDenialForwardsReason(t *testing.T) {
	const why = `subcommand "cat ~/x": path is outside the working directory`
	reply := make(chan agent.Decision, 1)
	run := events(agent.PermissionRequest{Call: llm.ToolCall{Name: "bash"}, Reason: why, Reply: reply},
		agent.TurnEnd{Reason: "stop"})
	var out bytes.Buffer
	if code := Run(context.Background(), &out, nil, FormatText, nil, run, "p", Init{Model: "m", SessionID: "s", SessionPath: "sp"}); code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
	if d := <-reply; !d.Deny || !strings.HasPrefix(d.Reason, why) {
		t.Errorf("reply = %+v, want a denial with a reason starting with %q", d, why)
	} else if rest := strings.TrimPrefix(d.Reason, why); !strings.Contains(rest, "do not retry") {
		t.Errorf("reason = %q, want the hint after %q", d.Reason, why)
	}
}

// TestRunDenialHintNamesTheAlternative checks the hint appended to a denial
// names a way forward that the -p run can really take: the read-only tools and
// the final answer, never a tool that needs approval.
func TestRunDenialHintNamesTheAlternative(t *testing.T) {
	tests := []struct {
		name   string
		reason string
	}{
		{name: "no reason"},
		{name: "reason from the engine", reason: "plan mode is read-only"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reply := make(chan agent.Decision, 1)
			run := events(agent.PermissionRequest{Call: llm.ToolCall{Name: "bash"}, Reason: tt.reason, Reply: reply},
				agent.TurnEnd{Reason: "stop"})
			var out bytes.Buffer
			if code := Run(context.Background(), &out, nil, FormatText, nil, run, "p", Init{Model: "m", SessionID: "s", SessionPath: "sp"}); code != ExitOK {
				t.Fatalf("exit = %d", code)
			}
			d := <-reply
			if !d.Deny {
				t.Fatalf("reply = %+v, want a denial", d)
			}
			if !strings.Contains(d.Reason, "read, glob and grep") || !strings.Contains(d.Reason, "final answer") {
				t.Errorf("reason = %q, want the alternative tools and the final answer", d.Reason)
			}
			if n := strings.Count(d.Reason, "do not retry"); n != 1 {
				t.Errorf("reason = %q, hint appears %d times, want 1", d.Reason, n)
			}
		})
	}
}

// denialReason runs one denied permission request and returns the reason the
// reply carried, hint included.
func denialReason(t *testing.T, init Init) string {
	t.Helper()
	reply := make(chan agent.Decision, 1)
	run := events(agent.PermissionRequest{Call: llm.ToolCall{Name: "bash"}, Reply: reply},
		agent.TurnEnd{Reason: "stop"})
	var out bytes.Buffer
	if code := Run(context.Background(), &out, nil, FormatText, nil, run, "p", init); code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
	d := <-reply
	if !d.Deny {
		t.Fatalf("reply = %+v, want a denial", d)
	}
	return d.Reason
}

// TestDenialHintPerProfile checks the hint names only the tools the profile can
// use: plan is read-only and ask denies edits and writes, so neither hint may
// offer the tools that change files. A protected path takes no tool hint at all,
// whatever the profile (C4).
func TestDenialHintPerProfile(t *testing.T) {
	tests := []struct {
		name        string
		profile     string
		reason      string
		wantTools   []string
		wantNoTools []string
	}{
		{
			name: "plan names the read-only tools", profile: "plan",
			wantTools:   []string{"read", "glob", "grep", "bash", "read-only"},
			wantNoTools: []string{"edit", "write"},
		},
		{
			name: "ask names the read-only tools and the answer", profile: "ask",
			wantTools:   []string{"read", "glob", "grep", "final answer"},
			wantNoTools: []string{"edit", "write"},
		},
		{name: "edit names the write tools", profile: "edit", wantTools: []string{"edit and write"}},
		{name: "empty profile is ask", profile: "", wantTools: []string{"final answer"}, wantNoTools: []string{"edit", "write"}},
		{name: "unknown profile is ask", profile: "nonsense", wantTools: []string{"final answer"}, wantNoTools: []string{"edit", "write"}},
		{
			name: "protected path takes no tool hint", profile: "edit",
			reason:      "protected path (/w/.git/config): only a human can change it; allow rules do not apply",
			wantTools:   []string{"read, glob and grep", "cannot be changed in this run"},
			wantNoTools: []string{"edit and write"},
		},
		{
			name: "protected path in ask too", profile: "ask",
			reason:      "protected path under --add-dir (/refs/AGENTS.md)",
			wantTools:   []string{"cannot be changed in this run"},
			wantNoTools: []string{"edit and write"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reply := make(chan agent.Decision, 1)
			run := events(agent.PermissionRequest{Call: llm.ToolCall{Name: "write"}, Reason: tt.reason, Reply: reply},
				agent.TurnEnd{Reason: "stop"})
			var out bytes.Buffer
			if code := Run(context.Background(), &out, nil, FormatText, nil, run, "p",
				Init{Model: "m", PermissionMode: tt.profile}); code != ExitOK {
				t.Fatalf("exit = %d", code)
			}
			d := <-reply
			reason := d.Reason
			if !strings.Contains(reason, "do not retry") {
				t.Errorf("reason = %q, want the first sentence in every profile", reason)
			}
			for _, want := range tt.wantTools {
				if !strings.Contains(reason, want) {
					t.Errorf("reason = %q, want it to name %q", reason, want)
				}
			}
			for _, not := range tt.wantNoTools {
				if strings.Contains(reason, not) {
					t.Errorf("reason = %q, must not name %q", reason, not)
				}
			}
		})
	}
	t.Run("empty profile gets the ask hint", func(t *testing.T) {
		ask := denialReason(t, Init{Model: "m", PermissionMode: "ask"})
		if got := denialReason(t, Init{Model: "m"}); got != ask {
			t.Errorf("reason = %q, want the ask hint %q", got, ask)
		}
	})
}

// TestStreakMessagesUseTheAgentConstants checks the loop and denied-streak
// messages carry the numbers agent enforces, not copies of them.
func TestStreakMessagesUseTheAgentConstants(t *testing.T) {
	tests := []struct {
		name   string
		msg    string
		streak int
	}{
		{name: "loop without a tool", msg: loopError(""), streak: agent.MaxLoopStreak},
		{name: "loop names the tool", msg: loopError("bash"), streak: agent.MaxLoopStreak},
		{name: "denied streak without a tool", msg: deniedStreakError(""), streak: agent.MaxDeniedStreak},
		{name: "denied streak names the tool", msg: deniedStreakError("bash"), streak: agent.MaxDeniedStreak},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if want := fmt.Sprint(tt.streak); !strings.Contains(tt.msg, want) {
				t.Errorf("message = %q, want it to contain %q", tt.msg, want)
			}
		})
	}
}

// streamLines splits the output into JSON lines, failing on anything invalid.
func streamLines(t *testing.T, b []byte) []json.RawMessage {
	t.Helper()
	var out []json.RawMessage
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("line %q is not JSON: %v", sc.Text(), err)
		}
		if _, ok := m["type"]; !ok {
			t.Fatalf("line %q has no type", sc.Text())
		}
		out = append(out, append(json.RawMessage(nil), sc.Bytes()...))
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestStreamJSONOneEventPerLine(t *testing.T) {
	reply := make(chan agent.Decision, 1)
	call := llm.ToolCall{ID: "c1", Name: "bash", Input: json.RawMessage(`{"command":"true"}`)}
	streamed := []agent.Event{
		agent.TextDelta{Text: "a"},
		agent.ToolCallStart{Call: call},
		agent.ToolResult{Call: call, Result: tool.Result{Content: "ok"}},
		agent.UsageUpdate{Usage: llm.Usage{InputTokens: 1}},
		agent.UsageUpdate{Usage: llm.Usage{InputTokens: 2}},
		agent.Compacted{Before: 100, After: 10},
		agent.Retry{Attempt: 1, Err: errors.New("429")},
		agent.ModelFallback{From: "a", To: "b"},
		agent.PermissionRequest{Call: call, Reply: reply},
	}
	run := events(append(streamed, agent.TurnEnd{Reason: "stop"})...)
	var out bytes.Buffer
	if code := Run(context.Background(), &out, nil, FormatStreamJSON, nil, run, "p", testInit); code != ExitOK {
		t.Fatalf("exit = %d", code)
	}

	lines := streamLines(t, out.Bytes())
	if want := len(streamed) + 2; len(lines) != want { // one line per event, the system event and the result
		t.Fatalf("lines = %d, want %d:\n%s", len(lines), want, out.String())
	}
	var r result
	if err := json.Unmarshal(lines[len(lines)-1], &r); err != nil {
		t.Fatal(err)
	}
	if r.Type != "result" || r.IsError || r.NumTurns != 2 || r.NumCompactions != 1 {
		t.Fatalf("result = %+v", r)
	}
}

func TestStreamJSONErrorResult(t *testing.T) {
	boom := errors.New("provider exploded")
	var out bytes.Buffer
	code := Run(context.Background(), &out, nil, FormatStreamJSON, nil,
		events(agent.TextDelta{Text: "partial"}, agent.Error{Err: boom}, agent.TurnEnd{Reason: agent.ReasonError}),
		"p", testInit)
	if code != ExitError {
		t.Fatalf("exit = %d, want %d", code, ExitError)
	}
	lines := streamLines(t, out.Bytes())
	var r result
	if err := json.Unmarshal(lines[len(lines)-1], &r); err != nil {
		t.Fatal(err)
	}
	if !r.IsError || r.Error != boom.Error() || r.Type != "result" {
		t.Fatalf("result = %+v", r)
	}
}

func TestStreamJSONCompaction(t *testing.T) {
	var out bytes.Buffer
	Run(context.Background(), &out, nil, FormatStreamJSON, nil,
		events(agent.Compacted{Before: 1000, After: 200}, agent.TurnEnd{Reason: "stop"}), "p", testInit)

	var compacted int
	for _, line := range streamLines(t, out.Bytes()) {
		var m struct {
			Type   string `json:"type"`
			Before int    `json:"before"`
			After  int    `json:"after"`
		}
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatal(err)
		}
		if m.Type != "compacted" {
			continue
		}
		compacted++
		if m.Before != 1000 || m.After != 200 {
			t.Errorf("compacted = %+v, want before 1000 and after 200", m)
		}
	}
	if compacted != 1 {
		t.Fatalf("compacted lines = %d, want 1", compacted)
	}
}

func TestStreamJSONSessionPath(t *testing.T) {
	var out bytes.Buffer
	Run(context.Background(), &out, nil, FormatStreamJSON, nil,
		events(agent.TextDelta{Text: "ok"}, agent.TurnEnd{Reason: "stop"}), "p",
		Init{Model: "m", SessionID: "sid", SessionPath: "/state/sessions/p/sid.jsonl"})

	lines := streamLines(t, out.Bytes())
	var r result
	if err := json.Unmarshal(lines[len(lines)-1], &r); err != nil {
		t.Fatal(err)
	}
	if want := "/state/sessions/p/sid.jsonl"; r.SessionPath != want {
		t.Fatalf("session_path = %q, want %q", r.SessionPath, want)
	}
}

// TestStreamJSONStartsWithSystem checks the system/init event that opens every
// stream, one table case per contract field.
func TestStreamJSONStartsWithSystem(t *testing.T) {
	init := Init{
		SessionID: "sid", SessionPath: "/state/sessions/p/sid.jsonl", Model: "m",
		PermissionMode: "acceptEdits", Cwd: "/work", TornoVersion: "v1.2.3",
	}
	var out bytes.Buffer
	Run(context.Background(), &out, nil, FormatStreamJSON, nil,
		events(agent.TextDelta{Text: "ok"}, agent.TurnEnd{Reason: "stop"}), "p", init)

	lines := streamLines(t, out.Bytes())
	first := decodeLine(t, lines[0])
	tests := []struct {
		key  string
		want any
	}{
		{"type", "system"},
		{"subtype", "init"},
		{"session_id", "sid"},
		{"session_path", "/state/sessions/p/sid.jsonl"},
		{"model", "m"},
		{"permission_mode", "acceptEdits"},
		{"cwd", "/work"},
		{"torno_version", "v1.2.3"},
	}
	for _, tt := range tests {
		if got := first[tt.key]; got != tt.want {
			t.Errorf("system %s = %v, want %v", tt.key, got, tt.want)
		}
	}
	if len(first) != len(tests) {
		t.Errorf("system event = %v, want exactly %d fields", first, len(tests))
	}
	if last := decodeLine(t, lines[len(lines)-1]); last["type"] != "result" {
		t.Errorf("last line = %v, want the result object", last)
	}
}

// TestStreamJSONEventFields checks the contract fields of the events that carry
// new or renamed ones, one table case per field.
func TestStreamJSONEventFields(t *testing.T) {
	call := llm.ToolCall{ID: "c1", Name: "bash"}
	reply := make(chan agent.Decision, 1)
	tests := []struct {
		name string
		ev   agent.Event
		typ  string
		want map[string]any
		gone []string
	}{
		{
			name: "reasoning_delta carries the text", ev: agent.ReasoningDelta{Text: "weighing it"},
			typ: "reasoning_delta", want: map[string]any{"text": "weighing it"},
		},
		{
			name: "tool_result carries denied", ev: agent.ToolResult{Call: call, Result: tool.Result{Content: "no", IsError: true}, Denied: true},
			typ: "tool_result", want: map[string]any{"denied": true},
		},
		{
			name: "tool_result denied is false when allowed", ev: agent.ToolResult{Call: call},
			typ: "tool_result", want: map[string]any{"denied": false},
		},
		{
			name: "retry carries wait_ms and error",
			ev:   agent.Retry{Attempt: 2, Wait: 1500 * time.Millisecond, Discarded: true, Err: errors.New("429")},
			typ:  "retry",
			want: map[string]any{"attempt": float64(2), "wait_ms": float64(1500), "discarded": true, "error": "429"},
			gone: []string{"wait", "err"},
		},
		{
			name: "model_fallback carries error", ev: agent.ModelFallback{From: "a", To: "b", Reason: errors.New("429")},
			typ: "model_fallback", want: map[string]any{"error": "429"}, gone: []string{"reason"},
		},
		{
			name: "permission_request carries the ask reason",
			ev:   agent.PermissionRequest{Call: call, Reason: "needs approval", Reply: reply},
			typ:  "permission_request", want: map[string]any{"reason": "needs approval"},
		},
		{
			name: "truncated carries the dropped calls", ev: agent.Truncated{Dropped: 2},
			typ: "truncated", want: map[string]any{"dropped": float64(2)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			Run(context.Background(), &out, nil, FormatStreamJSON, nil,
				events(tt.ev, agent.TurnEnd{Reason: "stop"}), "p", testInit)
			m := lineOfType(t, out.Bytes(), tt.typ)
			for k, want := range tt.want {
				if got := m[k]; got != want {
					t.Errorf("%s.%s = %v, want %v", tt.typ, k, got, want)
				}
			}
			for _, k := range tt.gone {
				if _, ok := m[k]; ok {
					t.Errorf("%s still has the old field %q: %v", tt.typ, k, m)
				}
			}
		})
	}
}

// TestRunExitCodeDenyRuleDenial checks a denial from a deny rule: counted, and
// exit 0 because the run still ends on stop.
func TestRunExitCodeDenyRuleDenial(t *testing.T) {
	run := events(
		agent.ToolResult{Call: llm.ToolCall{Name: "bash"}, Result: tool.Result{Content: `tool "bash" denied: not allowed`, IsError: true}, Denied: true},
		agent.TextDelta{Text: "ok"}, agent.TurnEnd{Reason: "stop"})
	for _, format := range allFormats {
		code, res := runOnce(t, format, run)
		if code != ExitOK {
			t.Fatalf("%s: exit = %d, want %d", format, code, ExitOK)
		}
		if format != FormatText && (res.NumDenials != 1 || res.Subtype != "success" || res.IsError) {
			t.Fatalf("%s: result = %+v", format, res)
		}
	}
}

// TestRunExitCodeUnknownFinishReason checks a provider finish reason that is
// neither stop nor length: exit 1 with error_during_execution.
func TestRunExitCodeUnknownFinishReason(t *testing.T) {
	tests := []struct {
		name   string
		reason string
	}{
		{"content filter", "content_filter"},
		{"tool calls left open", "tool_calls"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, format := range allFormats {
				code, res := runOnce(t, format, events(agent.TurnEnd{Reason: tt.reason}))
				if code != ExitError {
					t.Fatalf("%s: exit = %d, want %d", format, code, ExitError)
				}
				if format != FormatText && (res.Subtype != "error_during_execution" || !res.IsError || res.Error == "") {
					t.Fatalf("%s: result = %+v", format, res)
				}
			}
		})
	}
}

// decodeLine decodes one stream line into its fields.
func decodeLine(t *testing.T, line json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(line, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// lineOfType returns the fields of the first stream line of type typ.
func lineOfType(t *testing.T, b []byte, typ string) map[string]any {
	t.Helper()
	for _, line := range streamLines(t, b) {
		if m := decodeLine(t, line); m["type"] == typ {
			return m
		}
	}
	t.Fatalf("no %q line in:\n%s", typ, b)
	return nil
}

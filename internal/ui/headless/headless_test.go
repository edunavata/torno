package headless

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sort"
	"strings"
	"testing"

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
			got := Run(context.Background(), &buf, nil, tt.format, nil, tt.run, "p", "m", "sid", "sp")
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
	code := Run(context.Background(), &out, nil, format, nil, run, "p", "m", "sid", "sp")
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

// denied builds a run that asks permission n times and ends with end, with a
// fresh reply channel per call so the run can be replayed per format.
func denied(n int, end agent.Event) RunFunc {
	return func(context.Context, string) (<-chan agent.Event, error) {
		es := make([]agent.Event, 0, n+1)
		for range n {
			es = append(es, agent.PermissionRequest{Call: llm.ToolCall{Name: "bash"}, Reply: make(chan agent.Decision, 1)})
		}
		es = append(es, end)
		ch := make(chan agent.Event, len(es))
		for _, e := range es {
			ch <- e
		}
		close(ch)
		return ch, nil
	}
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
	Run(context.Background(), &out, &sum, FormatText, nil, events(agent.TextDelta{Text: "the answer"}, end), "p", "m", "sid", "sp")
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

func TestRunNumDenials(t *testing.T) {
	tests := []struct {
		name     string
		end      agent.Event
		wantCode int
	}{
		{"denials do not change the code", agent.TurnEnd{Reason: "stop"}, ExitOK},
		{"the end reason still decides", agent.TurnEnd{Reason: agent.ReasonMaxTurns}, ExitMaxTurns},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, format := range allFormats {
				code, res := runOnce(t, format, denied(2, tt.end))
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
		agent.TurnEnd{Usage: llm.Usage{InputTokens: 7, CostUSD: 0.25}, Reason: "stop"}), "p", "m", "s", "sp")
	var r result
	if err := json.Unmarshal(buf.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.NumTurns != 2 || r.Usage.InputTokens != 7 || r.CostUSD != 0.25 {
		t.Fatalf("result = %+v", r)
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
			Run(context.Background(), &buf, nil, FormatJSON, nil, tt.run, "p", "m", "sid", "sp")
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
		"p", "a", "sid", "sp")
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
	Run(context.Background(), &ok, nil, FormatJSON, nil, events(agent.TurnEnd{Reason: "stop"}), "p", "m", "sid", "sp")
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
			Run(context.Background(), &out, sw, tt.format, nil, events(agent.TextDelta{Text: "x"}, end), "p", "m", "sid", "sp")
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
	if code := Run(context.Background(), &out, &errw, FormatText, nil, run, "p", "m", "s", "sp"); code != ExitOK {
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
	if code := Run(context.Background(), &out, nil, FormatText, nil, run, "p", "m", "s", "sp"); code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
	if d := <-reply; !d.Deny || !strings.HasPrefix(d.Reason, why) {
		t.Errorf("reply = %+v, want a denial with a reason starting with %q", d, why)
	} else if rest := strings.TrimPrefix(d.Reason, why); !strings.Contains(rest, "do not retry") {
		t.Errorf("reason = %q, want the hint after %q", d.Reason, why)
	}
}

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
			if code := Run(context.Background(), &out, nil, FormatText, nil, run, "p", "m", "s", "sp"); code != ExitOK {
				t.Fatalf("exit = %d", code)
			}
			d := <-reply
			if !d.Deny {
				t.Fatalf("reply = %+v, want a denial", d)
			}
			if !strings.Contains(d.Reason, "read, glob and grep") || !strings.Contains(d.Reason, "edit and write") {
				t.Errorf("reason = %q, want the alternative tools", d.Reason)
			}
			if n := strings.Count(d.Reason, "do not retry"); n != 1 {
				t.Errorf("reason = %q, hint appears %d times, want 1", d.Reason, n)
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
	if code := Run(context.Background(), &out, nil, FormatStreamJSON, nil, run, "p", "m", "sid", "sp"); code != ExitOK {
		t.Fatalf("exit = %d", code)
	}

	lines := streamLines(t, out.Bytes())
	if want := len(streamed) + 1; len(lines) != want {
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
		"p", "m", "sid", "sp")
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
		events(agent.Compacted{Before: 1000, After: 200}, agent.TurnEnd{Reason: "stop"}), "p", "m", "sid", "sp")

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
		events(agent.TextDelta{Text: "ok"}, agent.TurnEnd{Reason: "stop"}), "p", "m", "sid", "/state/sessions/p/sid.jsonl")

	lines := streamLines(t, out.Bytes())
	var r result
	if err := json.Unmarshal(lines[len(lines)-1], &r); err != nil {
		t.Fatal(err)
	}
	if want := "/state/sessions/p/sid.jsonl"; r.SessionPath != want {
		t.Fatalf("session_path = %q, want %q", r.SessionPath, want)
	}
}

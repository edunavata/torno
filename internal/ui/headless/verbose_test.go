package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/agent"
	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

// tsRE matches the HH:MM:SS prefix every verbose line carries.
var tsRE = regexp.MustCompile(`^\d\d:\d\d:\d\d `)

// timingRE matches the value of the duration fields of a result object:
// duration_ms is wall clock and model_ms and tool_ms come from the agent's
// counters, so two runs of the same events differ in nothing else.
var timingRE = regexp.MustCompile(`("(?:duration_ms|model_ms|tool_ms)":)[-0-9.eE+]+`)

// normalizeTimings blanks the duration fields of every result object in b, so
// two runs of the same events compare byte for byte on everything else.
func normalizeTimings(t *testing.T, b []byte) []byte {
	t.Helper()
	if !timingRE.Match(b) {
		t.Fatalf("no timing field to normalize in the output:\n%s", b)
	}
	return timingRE.ReplaceAll(b, []byte("${1}0"))
}

// TestVerboseWritesStderrOnly checks that the verbose lines never reach the
// run's writer: a harness reading json or stream-json must still see only its
// own objects.
func TestVerboseWritesStderrOnly(t *testing.T) {
	var stdout, stderr bytes.Buffer
	run := events(
		agent.TurnStart{},
		agent.TextDelta{Text: "hello"},
		agent.ToolCallStart{Call: llm.ToolCall{Name: "bash", Input: json.RawMessage(`{"command":"echo hi"}`)}},
		agent.ToolResult{Result: tool.Result{Content: "hi"}},
		agent.UsageUpdate{},
		agent.TurnEnd{Usage: llm.Usage{InputTokens: 1, OutputTokens: 2, CostUSD: 0.0001}, Reason: "stop"},
	)
	code := Run(context.Background(), &stdout, nil, FormatStreamJSON, NewVerbose(&stderr, false),
		run, "p", testInit)
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d", code, ExitOK)
	}

	// Every stdout line is one stream-json envelope, as before the flag.
	lines := streamLines(t, stdout.Bytes())
	if want := 6; len(lines) != want { // system, text, tool call, tool result, usage, result
		t.Fatalf("stdout lines = %d, want %d:\n%s", len(lines), want, stdout.String())
	}
	for _, s := range []string{"assistant:", "▸", "✓", "turn 1 in="} {
		if strings.Contains(stdout.String(), s) {
			t.Errorf("stdout contains the verbose text %q:\n%s", s, stdout.String())
		}
	}

	// The lines went to stderr instead.
	got := stderr.String()
	for _, want := range []string{"assistant: hello", "▸ tool bash echo hi", "✓ tool",
		"turn 1 in=0 out=0 cached=0 (0%) cost=$0.0000", "end stop, 1 turns, $0.0001"} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr = %q, want %q", got, want)
		}
	}
}

// TestVerboseTruncated checks the line a truncation prints: the loop retried the
// turn instead of ending the run.
func TestVerboseTruncated(t *testing.T) {
	var stderr bytes.Buffer
	run := events(
		agent.Truncated{Dropped: 2},
		agent.TurnEnd{Reason: "stop"},
	)
	if code := Run(context.Background(), &bytes.Buffer{}, nil, FormatText,
		NewVerbose(&stderr, false), run, "p", testInit); code != ExitOK {
		t.Fatalf("exit = %d, want %d", code, ExitOK)
	}
	got := stderr.String()
	for _, want := range []string{"truncated, retrying", "2 incomplete tool calls dropped"} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr = %q, want %q", got, want)
		}
	}
}

// TestVerboseNoColorWhenNotTTY checks that the escape sequences appear only
// when the writer was declared a terminal.
func TestVerboseNoColorWhenNotTTY(t *testing.T) {
	log := events(
		agent.TextDelta{Text: "hi"},
		agent.ToolCallStart{Call: llm.ToolCall{Name: "read", Input: json.RawMessage(`{"path":"a.go"}`)}},
		agent.ToolResult{Result: tool.Result{Content: "ok"}},
		agent.TurnEnd{Usage: llm.Usage{InputTokens: 1}, Reason: "stop"},
	)
	tests := []struct {
		name    string
		color   bool
		wantEsc bool
	}{
		{"pipe", false, false},
		{"tty", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			if code := Run(context.Background(), &bytes.Buffer{}, nil, FormatText,
				NewVerbose(&stderr, tt.color), log, "p", testInit); code != ExitOK {
				t.Fatalf("exit = %d, want %d", code, ExitOK)
			}
			got := stderr.String()
			if strings.Contains(got, "\x1b[") != tt.wantEsc {
				t.Fatalf("stderr escape sequences = %v, want %v:\n%q", !tt.wantEsc, tt.wantEsc, got)
			}
		})
	}
}

// TestVerboseTruncates checks that every free-form field is cut to 200 runes on
// one line, and that streamed deltas of one kind become a single line.
func TestVerboseTruncates(t *testing.T) {
	long := strings.Repeat("x", 300)
	cut := strings.Repeat("x", maxVerbose-1) + "…"

	var stderr bytes.Buffer
	run := events(
		agent.TextDelta{Text: long[:100]},
		agent.TextDelta{Text: long[100:]},
		agent.ReasoningDelta{Text: "line one\nline two"},
		agent.ToolCallStart{Call: llm.ToolCall{Name: "bash", Input: json.RawMessage(`{"command":"` + long + `"}`)}},
		agent.ToolResult{Call: llm.ToolCall{Name: "bash"}, Result: tool.Result{Content: long, IsError: true}},
		agent.Retry{Attempt: 2, Err: errors.New(long)},
		agent.ModelFallback{From: "a", To: "b", FromPrice: 2, ToPrice: 0.2, Reason: errors.New(long)},
		agent.Compacted{Before: 1000, After: 200},
		agent.Error{Err: errors.New(long)},
		agent.TurnEnd{Usage: llm.Usage{InputTokens: 1, CostUSD: 0.0012}, Reason: "stop"},
	)
	if code := Run(context.Background(), &bytes.Buffer{}, nil, FormatText, NewVerbose(&stderr, false),
		run, "p", testInit); code != ExitOK {
		t.Fatalf("exit = %d, want %d", code, ExitOK)
	}

	got := stderr.String()
	if strings.Contains(got, "x"+strings.Repeat("x", maxVerbose-1)) {
		t.Errorf("a field kept more than %d runes:\n%s", maxVerbose, got)
	}
	// assistant text, tool command, tool error, retry error, fallback reason and
	// the error line all exceed the limit and end with the marker.
	if n, want := strings.Count(got, cut), 6; n != want {
		t.Errorf("truncated fields = %d, want %d:\n%s", n, want, got)
	}

	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	for _, line := range lines {
		if !tsRE.MatchString(line) {
			t.Errorf("line without an HH:MM:SS prefix: %q", line)
		}
	}
	// The two deltas are one line; the reasoning newline does not split a line.
	var assistant, reasoning int
	for _, line := range lines {
		if strings.Contains(line, "assistant: "+cut) {
			assistant++
		}
		if strings.Contains(line, "reasoning: line one line two") {
			reasoning++
		}
	}
	if assistant != 1 {
		t.Errorf("assistant lines = %d, want 1 (consecutive deltas are one line)", assistant)
	}
	if reasoning != 1 {
		t.Errorf("reasoning lines = %d, want 1 on a single line", reasoning)
	}
	for _, want := range []string{
		"▸ tool bash " + cut,
		"✗ tool bash: " + cut,
		"retry 2 in 0s: " + cut,
		"fallback a -> b ($2.00 -> $0.20 per 1M): " + cut,
		"compacted 1000 -> 200 tokens",
		"error: " + cut,
		"end stop, 0 turns, $0.0012",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr = %q, want %q", got, want)
		}
	}
}

// TestVerboseResultLineHasToolName checks that the ✓ and ✗ result lines carry
// the tool name, taken from the result's own call or, when that carries none,
// from the name recorded for the call id at the start line.
func TestVerboseResultLineHasToolName(t *testing.T) {
	var stderr bytes.Buffer
	run := events(
		agent.ToolCallStart{Call: llm.ToolCall{ID: "1", Name: "bash"}},
		agent.ToolResult{Call: llm.ToolCall{ID: "1", Name: "bash"}, Result: tool.Result{Content: "ok"}},
		agent.ToolCallStart{Call: llm.ToolCall{ID: "2", Name: "read"}},
		agent.ToolResult{Call: llm.ToolCall{ID: "2"}, Result: tool.Result{Content: "boom", IsError: true}},
		agent.TurnEnd{Reason: "stop"},
	)
	if code := Run(context.Background(), &bytes.Buffer{}, nil, FormatText, NewVerbose(&stderr, false),
		run, "p", testInit); code != ExitOK {
		t.Fatalf("exit = %d, want %d", code, ExitOK)
	}

	got := stderr.String()
	for _, want := range []string{"✓ tool bash", "✗ tool read: boom"} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr = %q, want %q", got, want)
		}
	}
}

// TestVerboseTurnLines checks the start line, one line per model call and the
// end line: the usage of each call is printed as it happens, not only its total.
func TestVerboseTurnLines(t *testing.T) {
	var stderr bytes.Buffer
	v := NewVerbose(&stderr, false)
	v.Start("acme/model", "/tmp/s.jsonl")
	run := events(
		agent.UsageUpdate{Usage: llm.Usage{InputTokens: 10, OutputTokens: 5, CachedTokens: 2, CostUSD: 0.001}},
		agent.UsageUpdate{Usage: llm.Usage{InputTokens: 20, OutputTokens: 7, CachedTokens: 3, CostUSD: 0.002}},
		agent.TurnEnd{Usage: llm.Usage{CostUSD: 0.003}, Reason: "stop"},
	)
	if code := Run(context.Background(), &bytes.Buffer{}, nil, FormatText, v,
		run, "p", testInit); code != ExitOK {
		t.Fatalf("exit = %d, want %d", code, ExitOK)
	}

	got := stderr.String()
	for _, want := range []string{
		"model=acme/model session=/tmp/s.jsonl",
		"turn 1 in=10 out=5 cached=2 (20%) cost=$0.0010",
		"turn 2 in=20 out=7 cached=3 (15%) cost=$0.0020",
		"end stop, 2 turns, $0.0030",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr = %q, want %q", got, want)
		}
	}
	if strings.Contains(got, "usage in=") {
		t.Errorf("stderr still has the old usage line:\n%s", got)
	}
}

// TestVerboseShowsCachedPercent checks that the per-turn line spells out how
// much of the input the provider served from its cache, and that the percentage
// is verbose-only: stdout stays exactly what it is without -v.
func TestVerboseShowsCachedPercent(t *testing.T) {
	tests := []struct {
		name  string
		usage llm.Usage
		want  string
	}{
		{
			"cache hit",
			llm.Usage{InputTokens: 1000, OutputTokens: 40, CachedTokens: 750, CostUSD: 0.0123},
			"cached=750 (75%)",
		},
		{"no input tokens", llm.Usage{}, "cached=0 (0%)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := events(
				agent.TextDelta{Text: "ok"},
				agent.UsageUpdate{Usage: tt.usage},
				agent.TurnEnd{Usage: tt.usage, Reason: "stop"},
			)
			var stdout, stderr bytes.Buffer
			if code := Run(context.Background(), &stdout, nil, FormatText, NewVerbose(&stderr, false),
				run, "p", testInit); code != ExitOK {
				t.Fatalf("exit = %d, want %d", code, ExitOK)
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.want)
			}

			// Without -v: same stdout, and no percentage anywhere.
			var plain bytes.Buffer
			if code := Run(context.Background(), &plain, nil, FormatText, nil,
				run, "p", testInit); code != ExitOK {
				t.Fatalf("plain exit = %d, want %d", code, ExitOK)
			}
			if stdout.String() != plain.String() {
				t.Errorf("stdout changed with -v:\n off: %q\n  on: %q", plain.String(), stdout.String())
			}
			if strings.Contains(stdout.String(), "%") {
				t.Errorf("stdout carries a percentage:\n%s", stdout.String())
			}
		})
	}
}

// TestVerboseDeniedReason checks that a denied call shows the tool, the call
// text and why it was denied, and falls back to a default reason when the
// request carries none.
func TestVerboseDeniedReason(t *testing.T) {
	tests := []struct {
		name   string
		reason string
		want   string
	}{
		{
			"with reason",
			`subcommand "rm -rf x": not allowed in acceptEdits`,
			`✗ denied bash rm -rf x: subcommand "rm -rf x": not allowed in acceptEdits`,
		},
		{
			"without reason",
			"",
			"✗ denied bash rm -rf x: requires approval (-p mode)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			v := NewVerbose(&stderr, false)
			v.event(agent.PermissionRequest{
				Call:   llm.ToolCall{Name: "bash", Input: json.RawMessage(`{"command":"rm -rf x"}`)},
				Reason: tt.reason,
			})
			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.want)
			}
		})
	}
}

// TestVerboseSkipsEmptyAssistant checks that a turn with reasoning and tool
// calls but no assistant text prints no empty "assistant:" line: empty and
// whitespace-only deltas are dropped.
func TestVerboseSkipsEmptyAssistant(t *testing.T) {
	var stderr bytes.Buffer
	run := events(
		agent.ReasoningDelta{Text: "weighing the options"},
		agent.TextDelta{Text: ""},
		agent.TextDelta{Text: "\n \t "},
		agent.ToolCallStart{Call: llm.ToolCall{Name: "bash", Input: json.RawMessage(`{"command":"echo hi"}`)}},
		agent.TurnEnd{Reason: "stop"},
	)
	if code := Run(context.Background(), &bytes.Buffer{}, nil, FormatText, NewVerbose(&stderr, false),
		run, "p", testInit); code != ExitOK {
		t.Fatalf("exit = %d, want %d", code, ExitOK)
	}

	got := stderr.String()
	for _, want := range []string{"reasoning: weighing the options", "▸ tool bash echo hi"} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr = %q, want %q", got, want)
		}
	}
	if strings.Contains(got, "assistant:") {
		t.Errorf("stderr has an assistant line for empty text:\n%s", got)
	}
}

// TestVerboseSingleLinePerDenial checks that a denied call prints one line: the
// denial from PermissionRequest, carrying the reason, and no second error line
// from its ToolResult.
func TestVerboseSingleLinePerDenial(t *testing.T) {
	call := llm.ToolCall{Name: "bash", Input: json.RawMessage(`{"command":"rm -rf x"}`)}
	reason := `subcommand "rm -rf x": not allowed in acceptEdits`

	var stderr bytes.Buffer
	run := events(
		agent.ToolCallStart{Call: call},
		// Run answers the request itself, so the channel must be buffered.
		agent.PermissionRequest{Call: call, Reason: reason, Reply: make(chan agent.Decision, 1)},
		agent.ToolResult{Call: call, Denied: true, Result: tool.Result{
			Content: `bash denied: subcommand "rm -rf x": not allowed in acceptEdits`,
			IsError: true,
		}},
		agent.TurnEnd{Reason: "stop"},
	)
	if code := Run(context.Background(), &bytes.Buffer{}, nil, FormatText, NewVerbose(&stderr, false),
		run, "p", testInit); code != ExitOK {
		t.Fatalf("exit = %d, want %d", code, ExitOK)
	}

	got := stderr.String()
	if n, want := strings.Count(got, "✗ denied"), 1; n != want {
		t.Errorf("denied lines = %d, want %d:\n%s", n, want, got)
	}
	if !strings.Contains(got, "✗ denied bash rm -rf x: "+reason) {
		t.Errorf("stderr = %q, want the denial with its reason", got)
	}
	if strings.Contains(got, "✗ tool") {
		t.Errorf("stderr has a second error line for the denied call:\n%s", got)
	}
}

// TestNoVerboseUnchanged checks that a nil Verbose leaves the output exactly as
// it was, and that the same run with verbose on does not alter it either.
func TestNoVerboseUnchanged(t *testing.T) {
	answer := events(agent.TextDelta{Text: "final"}, agent.UsageUpdate{},
		agent.TurnEnd{Reason: "stop"})
	tests := []struct {
		name   string
		format string
		lines  int    // expected stdout lines for the json formats
		text   string // expected stdout for text
	}{
		{"text", FormatText, 0, "final\n"},
		{"json", FormatJSON, 1, ""},
		{"stream-json", FormatStreamJSON, 4, ""}, // system, text_delta, usage_update and result
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			if code := Run(context.Background(), &out, nil, tt.format, nil, answer, "p", testInit); code != ExitOK {
				t.Fatalf("exit = %d, want %d", code, ExitOK)
			}
			if tt.text != "" {
				if out.String() != tt.text {
					t.Fatalf("out = %q, want %q", out.String(), tt.text)
				}
				return
			}
			if got := len(streamLines(t, out.Bytes())); got != tt.lines {
				t.Fatalf("stdout lines = %d, want %d:\n%s", got, tt.lines, out.String())
			}

			// The same run with verbose on keeps stdout byte for byte, once the
			// timings are normalized: they are wall clock, not output.
			var out2, stderr bytes.Buffer
			if code := Run(context.Background(), &out2, nil, tt.format, NewVerbose(&stderr, false),
				answer, "p", testInit); code != ExitOK {
				t.Fatalf("verbose exit = %d, want %d", code, ExitOK)
			}
			if got, want := normalizeTimings(t, out2.Bytes()), normalizeTimings(t, out.Bytes()); !bytes.Equal(got, want) {
				t.Fatalf("stdout changed with verbose on:\n off: %q\n  on: %q", want, got)
			}
			if stderr.Len() == 0 {
				t.Error("verbose on wrote nothing to its writer")
			}
		})
	}
}

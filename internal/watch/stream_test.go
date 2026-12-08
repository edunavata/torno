package watch

import (
	"encoding/json"
	"strings"
	"testing"
)

func renderStream(t *testing.T, opt Options, input string) (string, int) {
	t.Helper()
	if opt.Home == "" {
		opt.Home = "/home/u"
	}
	var b strings.Builder
	code, err := Stream(strings.NewReader(input), &b, opt)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	return b.String(), code
}

const resultSuccess = `{"type":"result","subtype":"success","is_error":false,"result":"done",` +
	`"num_turns":3,"num_denials":0,"num_compactions":0,"duration_ms":100,` +
	`"model_ms":80,"tool_ms":10,"num_tool_calls":2,"num_tool_errors":1,` +
	`"tool_calls":{"bash":{"calls":1,"errors":1},"read":{"calls":1,"errors":0}},` +
	`"num_retries":1,"model_fallback":"","budget_note":false,` +
	`"total_cost_usd":0.0012,` +
	`"usage":{"input_tokens":100,"output_tokens":200,"cached_tokens":5},` +
	`"model":"m","session_id":"s","session_path":"p"}`

func TestStream(t *testing.T) {
	status0 := "[turn 0 · $0.0000 · 0s]\n"
	cases := []struct {
		name     string
		thinking ThinkingMode
		input    string
		want     string
	}{
		{
			name:  "system",
			input: `{"type":"system","subtype":"init","session_id":"s","model":"m/x","cwd":"/home/u/proj","torno_version":"v1"}`,
			want:  "model: m/x\ncwd: ~/proj\ntorno: v1\n" + status0,
		},
		{
			name:  "text deltas stream together",
			input: `{"type":"text_delta","text":"hello "}` + "\n" + `{"type":"text_delta","text":"world\n"}`,
			want:  "hello world\n" + status0,
		},
		{
			name:  "reasoning cut to four lines",
			input: `{"type":"reasoning_delta","text":"r1\nr2\nr3\nr4\nr5\n"}` + "\n" + `{"type":"text_delta","text":"ans"}`,
			want:  "r1\nr2\nr3\nr4\nans\n" + status0,
		},
		{
			name:     "reasoning full",
			thinking: ThinkingFull,
			input:    `{"type":"reasoning_delta","text":"r1\nr2\nr3\nr4\nr5\n"}` + "\n" + `{"type":"text_delta","text":"ans"}`,
			want:     "r1\nr2\nr3\nr4\nr5\nans\n" + status0,
		},
		{
			name:     "reasoning off",
			thinking: ThinkingOff,
			input:    `{"type":"reasoning_delta","text":"secret"}` + "\n" + `{"type":"text_delta","text":"ans"}`,
			want:     "ans\n" + status0,
		},
		{
			name:  "tool call start",
			input: `{"type":"tool_call_start","call":{"id":"c1","name":"bash","input":{"command":"go build ./..."}}}`,
			want:  "→ bash(go build ./...)\n[turn 0 · $0.0000 · 0s · last: bash]\n",
		},
		{
			name:  "tool result",
			input: `{"type":"tool_result","call":{"id":"c1","name":"bash","input":{"command":"x"}},"result":{"content":"ok\nl2\nl3\nl4","is_error":false},"denied":false}`,
			want:  "✓ ok\n   l2\n   l3\n(+1 lines)\n" + status0,
		},
		{
			name:  "tool result denied error",
			input: `{"type":"tool_result","call":{"id":"c1","name":"bash","input":{"command":"x"}},"result":{"content":"no","is_error":true},"denied":true}`,
			want:  "✗ denied no\n" + status0,
		},
		{
			name:  "usage update",
			input: `{"type":"usage_update","usage":{"input_tokens":10,"output_tokens":20,"cost_usd":0.002}}`,
			want:  "[turn 1 · $0.0020 · 0s]\n",
		},
		{
			name:  "compacted",
			input: `{"type":"compacted","before":100,"after":20}`,
			want:  "compacted: 100 → 20 tokens\n" + status0,
		},
		{
			name:  "retry",
			input: `{"type":"retry","attempt":2,"wait_ms":500,"error":"429"}`,
			want:  "retry: attempt 2, wait 500ms: 429\n" + status0,
		},
		{
			name:  "model fallback",
			input: `{"type":"model_fallback","from":"a","to":"b","discarded":true}`,
			want:  "model fallback: a → b\n" + status0,
		},
		{
			name:  "permission request",
			input: `{"type":"permission_request","call":{"id":"c1","name":"bash","input":{"command":"rm -rf /"}},"reason":"needs approval"}`,
			want:  "permission: bash(rm -rf /) reason=needs approval\n" + status0,
		},
		{
			name:  "error",
			input: `{"type":"error","error":"boom"}`,
			want:  "error: boom\n" + status0,
		},
		{
			name:  "unknown type and fields are ignored",
			input: `{"type":"future","x":1}` + "\n" + `{"type":"text_delta","text":"hi","extra":true}`,
			want:  "hi\n" + status0,
		},
		{
			name:  "result",
			input: resultSuccess,
			want: "result: subtype=success is_error=false turns=3 cost=$0.0012 tokens in=100 out=200 cached=5 denials=0 tool_errors=1\n" +
				"metrics: model_ms=80 tool_ms=10 tool_calls=2 retries=1 fallback=\"\"\n" +
				"tools: bash 1/1, read 1/0\n" +
				"[turn 3 · $0.0012 · 0s]\n",
		},
		{
			name: "result without tool calls",
			input: `{"type":"result","subtype":"success","is_error":false,"num_turns":1,` +
				`"total_cost_usd":0.5,"usage":{"input_tokens":1},"tool_calls":{}}`,
			want: "result: subtype=success is_error=false turns=1 cost=$0.5000 tokens in=1 out=0 cached=0 denials=0 tool_errors=0\n" +
				"metrics: model_ms=0 tool_ms=0 tool_calls=0 retries=0 fallback=\"\"\n" +
				"[turn 1 · $0.5000 · 0s]\n",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, _ := renderStream(t, Options{Thinking: c.thinking}, c.input)
			if got != c.want {
				t.Errorf("\n got %q\nwant %q", got, c.want)
			}
		})
	}
}

func TestStreamEventResultDecodes(t *testing.T) {
	var e streamEvent
	if err := json.Unmarshal([]byte(resultSuccess), &e); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if e.Type != "result" || e.NumTurns != 3 || e.CostUSD != 0.0012 || e.Usage == nil || e.Usage.InputTokens != 100 {
		t.Fatalf("decoded: %+v usage=%+v", e, e.Usage)
	}
	if e.ToolCalls["bash"].Calls != 1 || e.ToolCalls["read"].Errors != 0 {
		t.Fatalf("tool_calls: %+v", e.ToolCalls)
	}
}

func TestStreamExitCodes(t *testing.T) {
	errorResult := `{"type":"result","subtype":"error_during_execution","is_error":true,"error":"boom",` +
		`"num_turns":1,"total_cost_usd":0.1,"usage":{"input_tokens":1},"tool_calls":{}}`
	cases := []struct {
		name  string
		input string
		want  int
	}{
		{"success", resultSuccess, 0},
		{"error result", errorResult, 1},
		{"no result", `{"type":"text_delta","text":"hi"}`, 2},
		{"empty stream", "", 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, code := renderStream(t, Options{}, c.input)
			if code != c.want {
				t.Errorf("exit code: got %d, want %d", code, c.want)
			}
		})
	}
}

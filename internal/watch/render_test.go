package watch

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/session"
)

func sessionRecord(t *testing.T, typ string, v any) session.Line {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return session.Line{V: session.Version, Type: typ, Data: data}
}

func renderSession(t *testing.T, opt Options, lines ...session.Line) string {
	t.Helper()
	if opt.Home == "" {
		opt.Home = "/home/u"
	}
	var b strings.Builder
	r := newSessionRender(&b, opt)
	r.header(lines)
	for _, l := range lines {
		r.render(l)
	}
	r.finish()
	return b.String()
}

func TestRenderSession(t *testing.T) {
	meta := sessionRecord(t, session.TypeMeta, session.Meta{Model: "m/x", CWD: "/home/u/proj", Torno: "v1"})
	status0 := "[turn 0 · $0.0000 · 0s]\n"

	cases := []struct {
		name     string
		thinking ThinkingMode
		lines    []session.Line
		want     string
	}{
		{
			name:  "header without a user message",
			lines: []session.Line{meta},
			want:  "title: \nmodel: m/x\ncwd: ~/proj\n" + status0,
		},
		{
			name: "user message keeps three lines and titles the header",
			lines: []session.Line{
				meta,
				sessionRecord(t, session.TypeMessage, llm.Message{Role: llm.RoleUser, Content: "l1\nl2\nl3\nl4\nl5"}),
			},
			want: "title: l1\nmodel: m/x\ncwd: ~/proj\n" +
				"user: l1\n      l2\n      l3\n(+2 lines)\n" + status0,
		},
		{
			name: "assistant cuts reasoning to four lines",
			lines: []session.Line{
				sessionRecord(t, session.TypeMessage, llm.Message{
					Role: llm.RoleAssistant, Reasoning: "r1\nr2\nr3\nr4\nr5", Content: "answer",
				}),
			},
			want: "thinking: r1\n          r2\n          r3\n          r4\n(+1 lines)\n" +
				"assistant: answer\n" + status0,
		},
		{
			name:     "thinking full shows all",
			thinking: ThinkingFull,
			lines: []session.Line{
				sessionRecord(t, session.TypeMessage, llm.Message{Role: llm.RoleAssistant, Reasoning: "r1\nr2\nr3\nr4\nr5", Content: "answer"}),
			},
			want: "thinking: r1\n          r2\n          r3\n          r4\n          r5\n" +
				"assistant: answer\n" + status0,
		},
		{
			name:     "thinking off hides it",
			thinking: ThinkingOff,
			lines: []session.Line{
				sessionRecord(t, session.TypeMessage, llm.Message{Role: llm.RoleAssistant, Reasoning: "secret", Content: "answer"}),
			},
			want: "assistant: answer\n" + status0,
		},
		{
			name: "tool calls",
			lines: []session.Line{
				sessionRecord(t, session.TypeMessage, llm.Message{
					Role: llm.RoleAssistant,
					ToolCalls: []llm.ToolCall{
						{Name: "bash", Input: json.RawMessage(`{"command":"go test ./..."}`)},
						{Name: "read", Input: json.RawMessage(`{"path":"/a/b"}`)},
					},
				}),
			},
			want: "→ bash(go test ./...)\n→ read(/a/b)\n" + "[turn 0 · $0.0000 · 0s · last: read]\n",
		},
		{
			name: "tool result error and denied",
			lines: []session.Line{
				sessionRecord(t, session.TypeMessage, llm.Message{
					Role: llm.RoleTool, IsError: true, Denied: true,
					Content: "ok\nline2\nline3\nline4\nline5",
				}),
			},
			want: "✗ denied ok\n   line2\n   line3\n(+2 lines)\n" + status0,
		},
		{
			name: "tool result success",
			lines: []session.Line{
				sessionRecord(t, session.TypeMessage, llm.Message{Role: llm.RoleTool, Content: "ok"}),
			},
			want: "✓ ok\n" + status0,
		},
		{
			name: "compaction",
			lines: []session.Line{
				sessionRecord(t, session.TypeCompaction, session.Compaction{Summary: strings.Repeat("x", 42)}),
			},
			want: "compaction: 42 chars\n" + status0,
		},
		{
			name: "usage and end accumulate the status",
			lines: []session.Line{
				sessionRecord(t, session.TypeUsage, session.Usage{Turn: 1, CostUSD: 0.002}),
				sessionRecord(t, session.TypeUsage, session.Usage{Turn: 2, CostUSD: 0.001}),
				sessionRecord(t, session.TypeEnd, session.End{
					Reason: "stop", Turns: 2, CostUSD: 0.003,
					InputTokens: 100, OutputTokens: 200, CachedTokens: 10, Denials: 1, ToolErrors: 2,
				}),
			},
			want: "end: reason=stop turns=2 cost=$0.0030 tokens in=100 out=200 cached=10 denials=1 tool_errors=2\n" +
				"[turn 2 · $0.0030 · 0s]\n",
		},
		{
			name: "unknown line type and fields are ignored",
			lines: []session.Line{
				{V: 1, Type: "future", Data: json.RawMessage(`{"whatever":1}`)},
			},
			want: status0,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := renderSession(t, Options{Thinking: c.thinking}, c.lines...)
			if got != c.want {
				t.Errorf("\n got %q\nwant %q", got, c.want)
			}
		})
	}
}

func TestRenderSessionElapsedFromFirstLine(t *testing.T) {
	meta := sessionRecord(t, session.TypeMeta, session.Meta{Model: "m/x", CWD: "/home/u/proj", Torno: "v1"})
	meta.Time = time.Now().Add(-90 * time.Second)
	got := renderSession(t, Options{}, meta)
	want := "title: \nmodel: m/x\ncwd: ~/proj\nstarted: " + meta.Time.Format(time.RFC3339) +
		"\n[turn 0 · $0.0000 · 1m]\n"
	if got != want {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
}

func TestRenderSessionHeader(t *testing.T) {
	start := time.Now().Add(-90 * time.Second)
	meta := sessionRecord(t, session.TypeMeta, session.Meta{Model: "m/x", CWD: "/home/u/proj", Torno: "v1"})
	meta.Time = start
	user := sessionRecord(t, session.TypeMessage, llm.Message{Role: llm.RoleUser, Content: "## fix the thing\nmore"})
	end := sessionRecord(t, session.TypeEnd, session.End{Reason: "stop", Turns: 2, CostUSD: 0.5})
	end.Time = start.Add(90 * time.Second)

	got := renderSession(t, Options{}, meta, user, end)
	want := "title: fix the thing\nmodel: m/x\ncwd: ~/proj\nstarted: " + start.Format(time.RFC3339) + "\n" +
		"end: reason=stop turns=2 cost=$0.5000 duration=1m\n" +
		"user: ## fix the thing\n      more\n" +
		"[turn 0 · $0.0000 · 1m]\n"
	if got != want {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
}

func TestRenderSessionEndIncludesStatus(t *testing.T) {
	got := renderSession(t, Options{},
		sessionRecord(t, session.TypeUsage, session.Usage{Turn: 1, CostUSD: 0.5}),
		sessionRecord(t, session.TypeEnd, session.End{Reason: "stop", Turns: 1, CostUSD: 0.5}),
	)
	want := "end: reason=stop turns=1 cost=$0.5000 tokens in=0 out=0 cached=0 denials=0 tool_errors=0\n" +
		"[turn 1 · $0.5000 · 0s]\n"
	if got != want {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
}

func TestToolSummary(t *testing.T) {
	long := `{"a":"` + strings.Repeat("z", 200) + `"}`
	cases := []struct {
		name string
		call llm.ToolCall
		want string
	}{
		{"bash", llm.ToolCall{Name: "bash", Input: json.RawMessage(`{"command":"ls -la"}`)}, "ls -la"},
		{"read", llm.ToolCall{Name: "read", Input: json.RawMessage(`{"path":"/x/y.go"}`)}, "/x/y.go"},
		{"edit", llm.ToolCall{Name: "edit", Input: json.RawMessage(`{"path":"a.go"}`)}, "a.go"},
		{"grep compact", llm.ToolCall{Name: "grep", Input: json.RawMessage(`{ "pattern" : "x" }`)}, `{"pattern":"x"}`},
		{"malformed", llm.ToolCall{Name: "bash", Malformed: true, Input: json.RawMessage(`"not json"`)}, `"not json"`},
	}
	for _, c := range cases {
		if got := toolSummary(c.call); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	got := toolSummary(llm.ToolCall{Name: "grep", Input: json.RawMessage(long)})
	if !strings.HasSuffix(got, "…") {
		t.Errorf("long summary not cut: %q", got)
	}
	if r := []rune(got); len(r) != maxToolJSON+1 {
		t.Errorf("cut length: got %d runes, want %d", len(r), maxToolJSON+1)
	}
}

func TestLineStream(t *testing.T) {
	cases := []struct {
		name   string
		max    int
		chunks []string
		want   string
	}{
		{"unlimited", 0, []string{"a\nb\n"}, "a\nb\n"},
		{"partial line stays open", 0, []string{"ab", "cd\n"}, "abcd\n"},
		{"cut drops the rest", 2, []string{"1\n2\n3\n4\n"}, "1\n2\n"},
		{"cut allows a line in progress to finish", 2, []string{"1\n2", "x\n3\n"}, "1\n2x\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var b strings.Builder
			s := newLineStream(&b, identity, c.max)
			for _, chunk := range c.chunks {
				s.write(chunk)
			}
			if got := b.String(); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestCut(t *testing.T) {
	if got := cut("héllo", 3); got != "hél…" {
		t.Errorf("got %q", got)
	}
	if got := cut("ab", 5); got != "ab" {
		t.Errorf("got %q", got)
	}
}

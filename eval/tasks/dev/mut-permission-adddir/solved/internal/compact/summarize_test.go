package compact

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/llm"
)

// fakeStream replays one fixed response.
type fakeStream struct{ chunks []llm.Chunk }

func (s *fakeStream) Next() (llm.Chunk, error) {
	if len(s.chunks) == 0 {
		return llm.Chunk{}, io.EOF
	}
	c := s.chunks[0]
	s.chunks = s.chunks[1:]
	return c, nil
}

func (s *fakeStream) Close() error { return nil }

// fakeProvider records every request it receives and replays chunks, or fails
// with err before opening the stream.
type fakeProvider struct {
	chunks []llm.Chunk
	err    error
	reqs   []llm.Request
}

func (p *fakeProvider) Stream(_ context.Context, req llm.Request) (llm.Stream, error) {
	p.reqs = append(p.reqs, req)
	if p.err != nil {
		return nil, p.err
	}
	return &fakeStream{chunks: p.chunks}, nil
}

var _ llm.Provider = (*fakeProvider)(nil)

func TestSummarizeSendsTrimmedHistory(t *testing.T) {
	usage := llm.Usage{InputTokens: 120, OutputTokens: 30, CostUSD: 0.001}
	p := &fakeProvider{chunks: []llm.Chunk{
		{Text: "## Goal\n"},
		{Text: "do the thing"},
		{FinishReason: llm.FinishStop, Usage: &usage},
	}}
	older := []llm.Message{
		{Role: llm.RoleUser, Content: "read big.txt"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{
			{ID: "c1", Name: "read", Input: json.RawMessage(`{"path":"big.txt"}`)},
		}},
		{Role: llm.RoleTool, ToolCallID: "c1", Content: strings.Repeat("one line of output\n", 100)},
		{Role: llm.RoleAssistant, Content: "it is large"},
	}

	got, gotUsage, err := Summarize(context.Background(), p, "m1", older)
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if want := "## Goal\ndo the thing"; got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
	if gotUsage != usage {
		t.Errorf("usage = %+v, want %+v", gotUsage, usage)
	}

	if len(p.reqs) != 1 {
		t.Fatalf("provider called %d times, want 1", len(p.reqs))
	}
	req := p.reqs[0]
	if req.Model != "m1" {
		t.Errorf("model = %q, want %q", req.Model, "m1")
	}
	if len(req.Tools) != 0 {
		t.Errorf("tools = %+v, want none", req.Tools)
	}

	want := append(TrimOldToolOutputs(older), llm.Message{Role: llm.RoleUser, Content: summaryPrompt})
	if !reflect.DeepEqual(req.Messages, want) {
		t.Errorf("messages = %+v, want %+v", req.Messages, want)
	}
	// The tool result is a marker, not the whole output, and keeps its pairing.
	last := req.Messages[len(req.Messages)-1]
	if last.Role != llm.RoleUser || last.Content != summaryPrompt {
		t.Errorf("last message = %+v, want the summary prompt", last)
	}
	toolMsg := req.Messages[2]
	if toolMsg.Content != TrimmedToolOutput || toolMsg.ToolCallID != "c1" || toolMsg.Role != llm.RoleTool {
		t.Errorf("tool message = %+v, want the marker with role and ToolCallID kept", toolMsg)
	}
	// The prompt must name the five sections the summary carries.
	for _, section := range []string{"Goal", "Decisions", "Done", "Remaining", "Files touched"} {
		if !strings.Contains(summaryPrompt, section) {
			t.Errorf("summaryPrompt does not name %q", section)
		}
	}
}

func TestSummarizeEmpty(t *testing.T) {
	tests := []struct {
		name   string
		chunks []llm.Chunk
	}{
		{"no chunks", nil},
		{"blank text", []llm.Chunk{{Text: "\n  "}, {FinishReason: llm.FinishStop}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &fakeProvider{chunks: tt.chunks}
			got, _, err := Summarize(context.Background(), p, "m1", nil)
			if err == nil {
				t.Fatalf("Summarize = %q, want an error", got)
			}
		})
	}
}

func TestSummarizeProviderError(t *testing.T) {
	wantErr := &llm.ProviderError{Kind: llm.KindTransient, Status: 503, Message: "boom"}
	p := &fakeProvider{err: wantErr}

	got, usage, err := Summarize(context.Background(), p, "m1", []llm.Message{{Role: llm.RoleUser, Content: "hi"}})
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if got != "" || usage != (llm.Usage{}) {
		t.Errorf("got (%q, %+v), want empty text and usage", got, usage)
	}
	if len(p.reqs) != 1 {
		t.Errorf("provider called %d times, want 1 (no retries)", len(p.reqs))
	}
}

func TestReplace(t *testing.T) {
	user := func(s string) llm.Message { return llm.Message{Role: llm.RoleUser, Content: s} }
	assistant := func(s string) llm.Message { return llm.Message{Role: llm.RoleAssistant, Content: s} }
	tool := func(id, s string) llm.Message {
		return llm.Message{Role: llm.RoleTool, ToolCallID: id, Content: s}
	}
	call := llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read"}}}

	tests := []struct {
		name   string
		recent []llm.Message
		want   []llm.Message
	}{
		{
			name:   "summary first, then recent",
			recent: []llm.Message{assistant("hi"), user("more")},
			want: []llm.Message{
				user(SummaryPrefix + "s"),
				assistant("hi"),
				user("more"),
			},
		},
		{
			name:   "recent starting with a user message gets a synthetic assistant",
			recent: []llm.Message{user("and now?"), assistant("ok")},
			want: []llm.Message{
				user(SummaryPrefix + "s"),
				assistant("[ok]"),
				user("and now?"),
				assistant("ok"),
			},
		},
		{
			name:   "tool group stays paired",
			recent: []llm.Message{call, tool("c1", "output")},
			want: []llm.Message{
				user(SummaryPrefix + "s"),
				call,
				tool("c1", "output"),
			},
		},
		{
			name:   "empty recent",
			recent: nil,
			want:   []llm.Message{user(SummaryPrefix + "s")},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := append([]llm.Message(nil), tt.recent...)

			got := Replace("s", tt.recent)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Replace = %+v, want %+v", got, tt.want)
			}
			if !reflect.DeepEqual(tt.recent, before) {
				t.Errorf("recent was modified: %+v, want %+v", tt.recent, before)
			}

			// The result is a new slice: it does not alias recent.
			got[len(got)-1].Content = "changed"
			if !reflect.DeepEqual(tt.recent, before) {
				t.Errorf("result aliases recent: recent = %+v, want %+v", tt.recent, before)
			}
		})
	}
}

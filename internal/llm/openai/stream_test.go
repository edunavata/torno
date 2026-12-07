package openai

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/llm"
)

// drainStream reads the chunks of body. contentType is the one of the response,
// named in the error of a body that is not an event stream.
func drainStream(t *testing.T, body io.ReadCloser, contentType string) ([]llm.Chunk, error) {
	t.Helper()
	s := newStream(context.Background(), body, contentType)
	defer s.Close()
	var out []llm.Chunk
	for {
		c, err := s.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		out = append(out, c)
	}
}

func drain(t *testing.T, file string) ([]llm.Chunk, error) {
	t.Helper()
	f, err := os.Open("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	return drainStream(t, f, "")
}

func TestStreamOK(t *testing.T) {
	tests := []struct {
		file string
		want []llm.Chunk
	}{
		{"text.sse", []llm.Chunk{
			{Text: "Hel"}, {Text: "lo"},
			{FinishReason: llm.FinishStop, Usage: &llm.Usage{InputTokens: 10, OutputTokens: 2, CachedTokens: 4,
				CacheWriteTokens: 1, ReasoningTokens: 3, CostUSD: 0.0015}},
		}},
		{"multi_tool.sse", []llm.Chunk{
			{ToolCall: &llm.ToolCall{ID: "c1", Name: "read", Input: []byte(`{"path":"a"}`)}},
			{ToolCall: &llm.ToolCall{ID: "c2", Name: "glob", Input: []byte(`{"pattern":"*"}`)}},
			{FinishReason: llm.FinishToolCalls},
		}},
		{"reasoning.sse", []llm.Chunk{
			{Reasoning: "think ", ProviderData: []byte(`[{"type":"reasoning.text","text":"think ","index":0}]`)},
			{Reasoning: "more", ProviderData: []byte(`[{"type":"reasoning.encrypted","data":"abc","index":1}]`)},
			{Text: "ok"},
			{FinishReason: llm.FinishLength},
		}},
		{"late_tool_call.sse", []llm.Chunk{ // calls arriving after finish_reason are still delivered
			{ToolCall: &llm.ToolCall{ID: "c1", Name: "read", Input: []byte(`{"path":"a"}`)}},
			{ToolCall: &llm.ToolCall{ID: "c2", Name: "glob", Input: []byte(`{"pattern":"*"}`)}},
			{FinishReason: llm.FinishToolCalls},
		}},
		{"tool_bad_args.sse", []llm.Chunk{
			{ToolCall: &llm.ToolCall{ID: "c1", Name: "read", Input: []byte(`"{\"pa"`), Malformed: true}},
			{FinishReason: llm.FinishToolCalls},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			got, err := drain(t, tt.file)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestStreamGeneratesMissingToolCallID(t *testing.T) {
	got, err := drain(t, "tool_no_id_stop.sse")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !strings.HasPrefix(got[0].ToolCall.ID, "call_") {
		t.Fatalf("got %+v", got)
	}
	if got[1].FinishReason != llm.FinishToolCalls { // stop + tool calls normalizes to tool_calls
		t.Errorf("finish = %q", got[1].FinishReason)
	}
}

func TestStreamErrors(t *testing.T) {
	tests := []struct {
		file      string
		wantText  string
		wantInErr string
	}{
		{"midstream_error.sse", "par", "upstream died"},
		{"bad_json.sse", "a", "invalid JSON"},
		{"truncated.sse", "a", "unexpected EOF"},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			got, err := drain(t, tt.file)
			var se *llm.StreamError
			if !errors.As(err, &se) || !se.Retryable {
				t.Fatalf("err = %v, want retryable *llm.StreamError", err)
			}
			if !strings.Contains(err.Error(), tt.wantInErr) {
				t.Errorf("err = %v, want %q", err, tt.wantInErr)
			}
			if len(got) != 1 || got[0].Text != tt.wantText {
				t.Errorf("chunks before error = %+v", got)
			}
		})
	}
}

func TestStreamContentFilterNotRetryable(t *testing.T) {
	got, err := drain(t, "content_filter.sse")
	var se *llm.StreamError
	if !errors.As(err, &se) || se.Retryable {
		t.Fatalf("err = %v, want non-retryable *llm.StreamError", err)
	}
	if !strings.Contains(err.Error(), "content filter") || len(got) != 1 {
		t.Errorf("err = %v, chunks = %+v", err, got)
	}
}

// TestStreamSSEFirstLine checks that a body declared as an event stream is
// parsed whatever its first line is: every SSE field starts a stream, not only
// "data:".
func TestStreamSSEFirstLine(t *testing.T) {
	const chunk = `data: {"choices":[{"delta":{"content":"hi"},"finish_reason":"stop"}]}`
	tests := []struct{ name, body string }{
		{"retry field", "retry: 3000\n\n" + chunk + "\n\n"},
		{"id field", "id: 1\n" + chunk + "\n\n"},
		{"retry field without a colon", "retry\n\n" + chunk + "\n\n"},
		{"comment keep-alive", ": keep-alive\n\n" + chunk + "\n\n"},
	}
	want := []llm.Chunk{{Text: "hi"}, {FinishReason: llm.FinishStop}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := drainStream(t, io.NopCloser(strings.NewReader(tt.body)), "text/event-stream")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v\nwant %+v", got, want)
			}
		})
	}
}

// TestStreamJSONBodyNotSSE checks that a body that is not an event stream still
// fails with the same error, whatever the first line looks like.
func TestStreamJSONBodyNotSSE(t *testing.T) {
	body, err := os.ReadFile("testdata/error_402.json") // a recorded plain-JSON body
	if err != nil {
		t.Fatal(err)
	}
	_, err = drainStream(t, io.NopCloser(bytes.NewReader(body)), "application/json")
	var se *llm.StreamError
	if !errors.As(err, &se) || !se.Retryable {
		t.Fatalf("err = %v, want a retryable *llm.StreamError", err)
	}
	if !strings.Contains(err.Error(), "expected an SSE stream") || !strings.Contains(err.Error(), "application/json") {
		t.Errorf("err = %v, want the SSE error naming the Content-Type", err)
	}
}

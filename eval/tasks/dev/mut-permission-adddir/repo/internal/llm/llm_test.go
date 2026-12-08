package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"testing"
)

type fakeStream struct{ chunks []Chunk }

func (s *fakeStream) Next() (Chunk, error) {
	if len(s.chunks) == 0 {
		return Chunk{}, io.EOF
	}
	c := s.chunks[0]
	s.chunks = s.chunks[1:]
	return c, nil
}
func (s *fakeStream) Close() error { return nil }

type fakeProvider struct{ chunks []Chunk }

func (p fakeProvider) Stream(context.Context, Request) (Stream, error) {
	return &fakeStream{p.chunks}, nil
}

var _ Provider = fakeProvider{}

func TestStreamEndsWithEOF(t *testing.T) {
	want := []Chunk{{Text: "hi"}, {FinishReason: "stop", Usage: &Usage{InputTokens: 3}}}
	s, err := fakeProvider{want}.Stream(context.Background(), Request{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var got []Chunk
	for {
		c, err := s.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, c)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// Message goes to the session JSONL: it must round-trip, ProviderData byte for byte.
func TestMessageJSONRoundTrip(t *testing.T) {
	tests := []Message{
		{Role: RoleUser, Content: "hola"},
		{Role: RoleAssistant, Reasoning: "think", ProviderData: json.RawMessage(`[{"type":"x","n":1}]`),
			ToolCalls: []ToolCall{{ID: "c1", Name: "read", Input: json.RawMessage(`{"path":"a"}`)}}},
		{Role: RoleTool, Content: "ok", ToolCallID: "c1"},
	}
	for _, m := range tests {
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		var got Message
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, m) {
			t.Errorf("round trip: got %+v, want %+v", got, m)
		}
	}
}

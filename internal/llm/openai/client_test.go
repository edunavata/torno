package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edunavata/torno/internal/llm"
)

func serveStatus(t *testing.T, status int, header http.Header, body []byte) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		for k, v := range header {
			w.Header()[k] = v
		}
		w.WriteHeader(status)
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// The client makes exactly one attempt and classifies the failure: retrying is
// the agent's job.
func TestStreamHTTPStatus(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		fixture string
		header  http.Header
		want    llm.ErrorKind
		wantErr string
	}{
		{"429 shared pool", 429, "error_429_pool.json", nil, llm.KindPoolSaturated, "google/gemma-4-31b-it:free is temporarily rate-limited"},
		{"429 own limit", 429, "error_429_own.json", http.Header{"Retry-After": {"7"}}, llm.KindRateLimit, "HTTP 429"},
		{"402", 402, "error_402.json", nil, llm.KindNoCredits, "insufficient credits"},
		{"404 no endpoints", 404, "error_404_no_endpoints.json", nil, llm.KindModelUnavailable, "No endpoints found"},
		{"400 context length", 400, "error_400_context_length.json", nil, llm.KindContextLength, "maximum context length"},
		{"502", 502, "error_502.json", nil, llm.KindTransient, "DeepInfra"},
		{"408", 408, "error_502.json", nil, llm.KindTransient, "HTTP 408"},
		{"401", 401, "error_402.json", nil, llm.KindFatal, "HTTP 401"},
		{"403", 403, "error_402.json", nil, llm.KindFatal, "HTTP 403"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := os.ReadFile("testdata/" + tt.fixture)
			if err != nil {
				t.Fatal(err)
			}
			srv, calls := serveStatus(t, tt.status, tt.header, body)
			_, err = New(srv.URL, "k").Stream(context.Background(), llm.Request{})
			var pe *llm.ProviderError
			if !errors.As(err, &pe) || pe.Kind != tt.want || pe.Status != tt.status {
				t.Fatalf("err = %#v, want kind %v status %d", err, tt.want, tt.status)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %q, want %q", err, tt.wantErr)
			}
			if calls.Load() != 1 {
				t.Errorf("calls = %d, want 1 (no retries in the client)", calls.Load())
			}
		})
	}
}

func TestClientStreamOK(t *testing.T) {
	sse, err := os.ReadFile("testdata/text.sse")
	if err != nil {
		t.Fatal(err)
	}
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-key" || r.URL.Path != "/chat/completions" {
			t.Errorf("bad request: %s %v", r.URL.Path, r.Header)
		}
		json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write(sse)
	}))
	defer srv.Close()
	s, err := New(srv.URL, "secret-key").Stream(context.Background(), llm.Request{Model: "m", SessionID: "sess", Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var text string
	for {
		ch, err := s.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		text += ch.Text
	}
	if text != "Hello" {
		t.Errorf("text = %q", text)
	}
	if gotBody["model"] != "m" || gotBody["session_id"] != "sess" || gotBody["stream"] != true {
		t.Errorf("body = %v", gotBody)
	}
}

func TestStreamNetworkErrorIsTransient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // connection refused
	_, err := New(url, "k").Stream(context.Background(), llm.Request{})
	var pe *llm.ProviderError
	if !errors.As(err, &pe) || pe.Kind != llm.KindTransient || pe.Status != 0 {
		t.Fatalf("err = %#v, want transient ProviderError", err)
	}
}

func TestStreamContextCancelled(t *testing.T) {
	srv, _ := serveStatus(t, 500, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New(srv.URL, "k").Stream(ctx, llm.Request{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

// reasoning and reasoning_details go back to the API exactly as stored.
func TestBuildRequestResendsReasoning(t *testing.T) {
	details := json.RawMessage(`[{"type":"reasoning.encrypted","data":"abc","index":1}]`)
	b, err := buildRequest(llm.Request{
		System: "sys",
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: "q"},
			{Role: llm.RoleAssistant, Reasoning: "think", ProviderData: details,
				ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read", Input: json.RawMessage(`{"path":"a"}`)}}},
			{Role: llm.RoleTool, Content: "ok", ToolCallID: "c1"},
		},
		Tools: []llm.ToolSpec{{Name: "read", Description: "d", Schema: json.RawMessage(`{"type":"object"}`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Messages []struct {
			Role             string          `json:"role"`
			Content          *string         `json:"content"`
			Reasoning        string          `json:"reasoning"`
			ReasoningDetails json.RawMessage `json:"reasoning_details"`
			ToolCalls        []struct {
				ID       string `json:"id"`
				Function struct{ Name, Arguments string }
			} `json:"tool_calls"`
		}
		Tools []struct{ Type string }
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	a := got.Messages[2]
	if len(got.Messages) != 4 || got.Messages[0].Role != "system" || a.Reasoning != "think" ||
		string(a.ReasoningDetails) != string(details) || a.Content != nil ||
		a.ToolCalls[0].Function.Arguments != `{"path":"a"}` || len(got.Tools) != 1 {
		t.Errorf("unexpected body: %s", b)
	}
}

func TestBuildRequestOmitsIsError(t *testing.T) {
	b, err := buildRequest(llm.Request{Messages: []llm.Message{
		{Role: llm.RoleTool, Content: "boom", ToolCallID: "c1", IsError: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "is_error") {
		t.Errorf("is_error sent to the provider: %s", b)
	}
}

func TestBuildRequestSessionID(t *testing.T) {
	tests := []struct {
		name, id string
		want     bool
	}{{"set", "sess-1", true}, {"empty omitted", "", false}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := buildRequest(llm.Request{SessionID: tt.id})
			if err != nil {
				t.Fatal(err)
			}
			var m map[string]any
			if err := json.Unmarshal(b, &m); err != nil {
				t.Fatal(err)
			}
			v, ok := m["session_id"]
			if ok != tt.want || (ok && v != tt.id) {
				t.Errorf("session_id = %v (present %v), body %s", v, ok, b)
			}
		})
	}
}

func TestBuildRequestMalformedToolCallResendsOriginal(t *testing.T) {
	b, err := buildRequest(llm.Request{Messages: []llm.Message{{Role: llm.RoleAssistant,
		ToolCalls: []llm.ToolCall{{ID: "c", Name: "read", Input: json.RawMessage(`"{\"pa"`), Malformed: true}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"arguments":"{\"pa"`) {
		t.Errorf("body = %s", b)
	}
}

func TestListModels(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"ok", 200, `{"data":[]}`, ""},
		{"401", 401, `{"error":{"message":"bad key"}}`, "HTTP 401: bad key"},
		{"500 not retried", 500, `oops`, "HTTP 500"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path != "/models" || r.Header.Get("Authorization") != "Bearer secret-key" {
					t.Errorf("bad request: %s %v", r.URL.Path, r.Header)
				}
				w.WriteHeader(tt.status)
				io.WriteString(w, tt.body)
			}))
			defer srv.Close()
			got, err := New(srv.URL, "secret-key").ListModels(context.Background())
			if tt.wantErr == "" {
				if err != nil || string(got) != tt.body {
					t.Fatalf("got %q, %v", got, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
			if calls.Load() != 1 {
				t.Errorf("calls = %d, want 1", calls.Load())
			}
		})
	}
}

func TestBuildRequestAsksForUsage(t *testing.T) {
	b, err := buildRequest(llm.Request{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"stream_options":{"include_usage":true}`, `"usage":{"include":true}`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("body lacks %s: %s", want, b)
		}
	}
}

func TestStreamSendsReasoningEffort(t *testing.T) {
	sse, err := os.ReadFile("testdata/text.sse")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, reasoning string
		want            string // expected effort; "" means the key must be absent
	}{
		{"set", "high", "high"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var raw map[string]json.RawMessage
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				json.NewDecoder(r.Body).Decode(&raw)
				w.Header().Set("Content-Type", "text/event-stream")
				w.Write(sse)
			}))
			defer srv.Close()
			s, err := New(srv.URL, "k").Stream(context.Background(), llm.Request{Model: "m", Reasoning: tt.reasoning, Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}})
			if err != nil {
				t.Fatal(err)
			}
			s.Close()
			got, present := raw["reasoning"]
			if tt.want == "" {
				if present {
					t.Fatalf("reasoning key present: %s", got)
				}
				return
			}
			var r struct{ Effort string }
			if err := json.Unmarshal(got, &r); err != nil || r.Effort != tt.want {
				t.Fatalf("reasoning = %s, err %v", got, err)
			}
		})
	}
}

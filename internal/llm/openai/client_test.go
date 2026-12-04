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
	"time"

	"github.com/edunavata/torno/internal/llm"
)

func newTestClient(url string, retries int) (*Client, *[]time.Duration) {
	c := New(url, "secret-key", retries)
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	return c, &waits
}

func TestStreamHTTPStatus(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		header    http.Header
		wantCalls int32
		wantWait0 time.Duration // minimum first wait
		wantErr   string
	}{
		{"429 retries then gives up", 429, http.Header{"Retry-After": {"7"}}, 3, 7 * time.Second, "giving up after 3 attempts"},
		{"500 retries", 500, nil, 3, 0, "HTTP 500"},
		{"502 retries", 502, nil, 3, 0, "HTTP 502"},
		{"503 retries", 503, nil, 3, 0, "HTTP 503"},
		{"408 retries", 408, nil, 3, 0, "HTTP 408"},
		{"400 never", 400, nil, 1, 0, "HTTP 400"},
		{"401 never", 401, nil, 1, 0, "HTTP 401"},
		{"402 clear error", 402, nil, 1, 0, "insufficient credits"},
		{"403 never", 403, nil, 1, 0, "HTTP 403"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				for k, v := range tt.header {
					w.Header()[k] = v
				}
				w.WriteHeader(tt.status)
				io.WriteString(w, `{"error":{"message":"boom"}}`)
			}))
			defer srv.Close()
			c, waits := newTestClient(srv.URL, 2)
			var onRetry int
			_, err := c.Stream(context.Background(), llm.Request{OnRetry: func(int, time.Duration, error) { onRetry++ }})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
			var ae *APIError
			if !errors.As(err, &ae) || ae.Status != tt.status {
				t.Errorf("err not *APIError with status %d: %v", tt.status, err)
			}
			if calls.Load() != tt.wantCalls {
				t.Errorf("calls = %d, want %d", calls.Load(), tt.wantCalls)
			}
			if onRetry != len(*waits) || onRetry != int(tt.wantCalls)-1 {
				t.Errorf("OnRetry = %d, waits = %d, calls = %d", onRetry, len(*waits), tt.wantCalls)
			}
			if len(*waits) > 0 && (*waits)[0] < tt.wantWait0 {
				t.Errorf("first wait %v < %v", (*waits)[0], tt.wantWait0)
			}
		})
	}
}

func TestStreamRecoversAfterRetry(t *testing.T) {
	sse, err := os.ReadFile("testdata/text.sse")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-key" || r.URL.Path != "/chat/completions" {
			t.Errorf("bad request: %s %v", r.URL.Path, r.Header)
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write(sse)
	}))
	defer srv.Close()
	c, _ := newTestClient(srv.URL, 3)
	s, err := c.Stream(context.Background(), llm.Request{Model: "m", SessionID: "sess", Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}})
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
	if text != "Hello" || calls.Load() != 2 {
		t.Errorf("text = %q, calls = %d", text, calls.Load())
	}
	if gotBody["model"] != "m" || gotBody["session_id"] != "sess" || gotBody["stream"] != true {
		t.Errorf("body = %v", gotBody)
	}
}

func TestStreamNetworkErrorRetries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // connection refused
	c, waits := newTestClient(url, 2)
	_, err := c.Stream(context.Background(), llm.Request{})
	if err == nil || len(*waits) != 2 {
		t.Fatalf("err = %v, waits = %v", err, *waits)
	}
}

func TestStreamContextCancelled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	c := New(srv.URL, "k", 5)
	c.sleep = func(ctx context.Context, _ time.Duration) error { cancel(); return ctx.Err() }
	_, err := c.Stream(ctx, llm.Request{})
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
			got, err := New(srv.URL, "secret-key", 2).ListModels(context.Background())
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

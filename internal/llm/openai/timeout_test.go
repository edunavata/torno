package openai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/llm"
)

// settleGoroutines fails the test if the goroutine count does not return to base.
func settleGoroutines(t *testing.T, base int) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if runtime.NumGoroutine() <= base {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	buf := make([]byte, 1<<16)
	t.Fatalf("goroutines = %d, want <= %d\n%s", runtime.NumGoroutine(), base, buf[:runtime.Stack(buf, true)])
}

func stallingServer(t *testing.T, sendChunk bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body) // lets the server notice the client hanging up
		if sendChunk {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
			w.(http.Flusher).Flush()
		}
		<-r.Context().Done() // stall until the client gives up
	}))
}

func TestStreamIdleTimeout(t *testing.T) {
	base := runtime.NumGoroutine()
	srv := stallingServer(t, true)
	c := New(srv.URL, "k")
	c.idleTimeout = 50 * time.Millisecond

	s, err := c.Stream(context.Background(), llm.Request{})
	if err != nil {
		t.Fatal(err)
	}
	ch, err := s.Next()
	if err != nil || ch.Text != "hi" {
		t.Fatalf("first chunk = %+v, %v", ch, err)
	}
	_, err = s.Next()
	var se *llm.StreamError
	if !errors.As(err, &se) || !se.Retryable || !strings.Contains(err.Error(), "idle") {
		t.Fatalf("err = %v, want retryable idle StreamError", err)
	}
	s.Close()
	srv.Close()
	c.transport.CloseIdleConnections()
	settleGoroutines(t, base)
}

func TestStreamIdleTimeoutNotAfterClose(t *testing.T) {
	srv := stallingServer(t, true)
	defer srv.Close()
	c := New(srv.URL, "k")
	c.idleTimeout = 30 * time.Millisecond
	s, err := c.Stream(context.Background(), llm.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Next(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	time.Sleep(100 * time.Millisecond) // the timer must not fire after Close
	if s.(*stream).body.(*idleBody).idle.Load() {
		t.Error("idle fired after Close")
	}
}

func TestStreamContextCancelIsNotIdle(t *testing.T) {
	srv := stallingServer(t, true)
	defer srv.Close()
	c := New(srv.URL, "k")
	c.idleTimeout = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	s, err := c.Stream(ctx, llm.Request{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Next(); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(30*time.Millisecond, cancel)
	_, err = s.Next()
	var se *llm.StreamError
	if !errors.Is(err, context.Canceled) || errors.As(err, &se) || strings.Contains(err.Error(), "idle") {
		t.Fatalf("err = %v, want plain context.Canceled", err)
	}
}

func TestStreamHeaderTimeout(t *testing.T) {
	base := runtime.NumGoroutine()
	srv := stallingServer(t, false)
	c := New(srv.URL, "k")
	c.transport.ResponseHeaderTimeout = 50 * time.Millisecond

	_, err := c.Stream(context.Background(), llm.Request{})
	var pe *llm.ProviderError
	if !errors.As(err, &pe) || pe.Kind != llm.KindTransient {
		t.Fatalf("err = %#v, want transient ProviderError", err)
	}
	srv.Close()
	c.transport.CloseIdleConnections()
	settleGoroutines(t, base)
}

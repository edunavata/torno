#!/usr/bin/env bash
# Hidden checks for the stream-idle-timeout scenario (from the test of torno T25).
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > stream_hidden_test.go <<'EOF'
package stream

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
)

// hiddenCtx bounds a test so that a missing timeout fails it instead of
// hanging it.
func hiddenCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// hiddenStalling serves one chunk (or none) and then stalls until the client
// gives up.
func hiddenStalling(t *testing.T, sendChunk bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if sendChunk {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: hi\n\n")
			w.(http.Flusher).Flush()
		}
		<-r.Context().Done()
	}))
}

func hiddenSettle(t *testing.T, base int) {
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

func TestHiddenStreamIdleTimeout(t *testing.T) {
	base := runtime.NumGoroutine()
	srv := hiddenStalling(t, true)
	c := New(srv.URL)
	c.IdleTimeout = 50 * time.Millisecond

	s, err := c.Stream(hiddenCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Next()
	if err != nil || got != "hi" {
		t.Fatalf("first chunk = %q, %v", got, err)
	}
	_, err = s.Next()
	var se *Error
	if !errors.As(err, &se) || !se.Retryable || !strings.Contains(err.Error(), "idle") {
		t.Fatalf("err = %v, want a retryable idle *Error", err)
	}
	s.Close()
	srv.Close()
	hiddenSettle(t, base)
}

func TestHiddenStreamHeaderTimeout(t *testing.T) {
	base := runtime.NumGoroutine()
	srv := hiddenStalling(t, false)
	c := New(srv.URL)
	c.HeaderTimeout = 50 * time.Millisecond

	start := time.Now()
	_, err := c.Stream(hiddenCtx(t))
	var se *Error
	if !errors.As(err, &se) || !se.Retryable {
		t.Fatalf("err = %#v, want a retryable *Error", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("Stream took %s, want about the header timeout", d)
	}
	srv.Close()
	hiddenSettle(t, base)
}

func TestHiddenStreamContextCancelIsNotIdle(t *testing.T) {
	srv := hiddenStalling(t, true)
	defer srv.Close()
	c := New(srv.URL)
	c.IdleTimeout = time.Hour
	ctx, cancel := context.WithCancel(hiddenCtx(t))
	s, err := c.Stream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Next(); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(30*time.Millisecond, cancel)
	_, err = s.Next()
	var se *Error
	if !errors.Is(err, context.Canceled) || errors.As(err, &se) || strings.Contains(err.Error(), "idle") {
		t.Fatalf("err = %v, want a plain context.Canceled", err)
	}
}

func TestHiddenStreamKeepsSendingIsNotIdle(t *testing.T) {
	// 6 chunks 40ms apart last 240ms, longer than the 200ms idle timeout: only
	// the silence between chunks counts. The 5x margin keeps a loaded machine
	// (several race-enabled tests at once) from failing a correct solution.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 0; i < 6; i++ {
			fmt.Fprintf(w, "data: chunk %d\n\n", i)
			w.(http.Flusher).Flush()
			time.Sleep(40 * time.Millisecond)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	c := New(srv.URL)
	c.IdleTimeout = 200 * time.Millisecond
	c.HeaderTimeout = 200 * time.Millisecond

	s, err := c.Stream(hiddenCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i < 6; i++ {
		got, err := s.Next()
		if want := fmt.Sprintf("chunk %d", i); err != nil || got != want {
			t.Fatalf("chunk %d = %q, %v, want %q", i, got, err, want)
		}
	}
	if _, err := s.Next(); err != io.EOF {
		t.Fatalf("after the last chunk: %v, want io.EOF", err)
	}
}
EOF

go test -race ./...

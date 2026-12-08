//go:build unix

package watch

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/session"
)

// syncBuffer is a writer safe to read while another goroutine appends.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// waitFor polls until out contains want.
func waitFor(t *testing.T, out *syncBuffer, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(out.String(), want) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q in %q", want, out.String())
}

// newSessionFile creates an empty session file and returns its path.
func newSessionFile(t *testing.T, id string) string {
	t.Helper()
	dir := session.Dir(t.TempDir(), "/home/u/proj")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatalf("create: %v", err)
	}
	return path
}

func TestShowFollowsAndStopsOnEnd(t *testing.T) {
	path := newSessionFile(t, "aaaaaaaa-1111-4111-8111-111111111111")

	// Hold the exclusive lock the writer would hold, so the session reads as
	// active and Show follows it.
	lock, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatalf("flock: %v", err)
	}

	out := &syncBuffer{}
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		done <- Show(ctx, out, path, Options{Poll: time.Millisecond, Home: "/home/u"})
	}()

	appendLine(t, path, sessionLine(t, session.TypeMeta, session.Meta{Model: "m/x", CWD: "/home/u/proj", Torno: "v1"}))
	waitFor(t, out, "model: m/x")

	// A partial line must not be rendered until its newline arrives.
	appendRaw(t, path, `{"v":1,"type":"message","data":{"role":"user","content":"part`)
	if strings.Contains(out.String(), "user: part") {
		t.Fatalf("partial line rendered early: %q", out.String())
	}
	appendRaw(t, path, "ial\"}}\n")
	waitFor(t, out, "user: partial")

	appendLine(t, path, sessionLine(t, session.TypeUsage, session.Usage{Turn: 1, CostUSD: 0.5}))
	appendLine(t, path, sessionLine(t, session.TypeEnd, session.End{Reason: "stop", Turns: 1, CostUSD: 0.5}))

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Show: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("Show did not stop on the end line: %q", out.String())
	}

	// The header is written as soon as the meta line arrives, which is before
	// the first user message: the title stays empty here.
	want := "title: \nmodel: m/x\ncwd: ~/proj\n" +
		"user: partial\n" +
		"end: reason=stop turns=1 cost=$0.5000 tokens in=0 out=0 cached=0 denials=0 tool_errors=0\n" +
		"[turn 1 · $0.5000 · 0s]\n"
	if got := out.String(); got != want {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
}

func TestShowNoFollowExits(t *testing.T) {
	path := newSessionFile(t, "bbbbbbbb-1111-4111-8111-111111111111")
	appendLine(t, path, sessionLine(t, session.TypeMeta, session.Meta{Model: "m/x", CWD: "/home/u/proj", Torno: "v1"}))
	appendLine(t, path, sessionLine(t, session.TypeMessage, map[string]any{"role": "user", "content": "hello"}))

	lock, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatalf("flock: %v", err)
	}

	out := &syncBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- Show(context.Background(), out, path, Options{NoFollow: true, Home: "/home/u"})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Show: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("Show followed despite --no-follow: %q", out.String())
	}
	if !strings.Contains(out.String(), "user: hello") {
		t.Errorf("got %q", out.String())
	}
}

func TestShowInactivePrintsAndExits(t *testing.T) {
	path := newSessionFile(t, "cccccccc-1111-4111-8111-111111111111")
	appendLine(t, path, sessionLine(t, session.TypeMeta, session.Meta{Model: "m/x", CWD: "/home/u/proj", Torno: "v1"}))

	out := &syncBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- Show(context.Background(), out, path, Options{Poll: time.Millisecond, Home: "/home/u"})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Show: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("Show did not exit for an inactive session: %q", out.String())
	}
	if !strings.Contains(out.String(), "model: m/x") {
		t.Errorf("got %q", out.String())
	}
}

// appendLine appends one complete session line.
func appendLine(t *testing.T, path, line string) {
	t.Helper()
	appendRaw(t, path, line+"\n")
}

// appendRaw appends bytes to path.
func appendRaw(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatalf("open append: %v", err)
	}
	defer f.Close()
	if _, err := f.WriteString(s); err != nil {
		t.Fatalf("append: %v", err)
	}
}

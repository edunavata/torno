package netproxy

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// harness is a Server wired to fake DNS, counting its dials and collecting events.
type harness struct {
	srv    *Server
	dials  atomic.Int32
	mu     sync.Mutex
	events []Event
}

func (h *harness) Events() []Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Event(nil), h.events...)
}

// newHarness allows entries; "example.com" resolves to a public address and
// "internal.test" to a private one. Upstreams in tests are loopback IP literals
// that the entries allow, the only way past the address classes.
func newHarness(t *testing.T, entries ...string) *harness {
	t.Helper()
	d := newTestDialer(t, entries, fakeResolver{"example.com": {"93.184.216.34"}, "internal.test": {"10.0.0.1"}})
	h := &harness{}
	d.rewrite = func(addr string) string {
		h.dials.Add(1)
		return addr
	}
	h.srv = NewServer(d)
	h.srv.OnEvent = func(ev Event) {
		h.mu.Lock()
		h.events = append(h.events, ev)
		h.mu.Unlock()
	}
	return h
}

// serve returns the client end of a loopback TCP connection that srv serves,
// and a channel closed when Serve returns.
func serve(t *testing.T, ctx context.Context, srv *Server) (net.Conn, <-chan struct{}) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback: %v", err)
	}
	defer l.Close()
	cl, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })
	sc, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); srv.Serve(ctx, sc) }()
	t.Cleanup(func() {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("Serve did not return")
		}
	})
	return cl, done
}

// roundTrip sends raw, reads the whole reply and waits for Serve to return.
func roundTrip(t *testing.T, srv *Server, raw string) (status int, body string) {
	t.Helper()
	cl, done := serve(t, context.Background(), srv)
	go cl.Write([]byte(raw)) // the server may close before reading it all
	cl.SetReadDeadline(time.Now().Add(5 * time.Second))
	br := bufio.NewReader(cl)
	status = readReply(t, br)
	for {
		l, err := br.ReadString('\n')
		if err != nil || l == "\r\n" {
			break
		}
	}
	b, _ := io.ReadAll(br)
	<-done
	return status, string(b)
}

func readReply(t *testing.T, br *bufio.Reader) int {
	t.Helper()
	line, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("reading status line: %v (got %q)", err, line)
	}
	f := strings.Fields(line)
	if len(f) < 2 {
		t.Fatalf("status line %q", line)
	}
	n, _ := strconv.Atoi(f[1])
	return n
}

// startEcho listens on loopback; for each connection it sends "hi", reads to
// EOF, answers "got:<data>" and closes. upstreamEOF gets the data the upstream
// received once its connection ended (the proxy closed or half-closed it).
func startEcho(t *testing.T) (addr string, upstreamEOF chan string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback: %v", err)
	}
	t.Cleanup(func() { l.Close() })
	upstreamEOF = make(chan string, 8)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				io.WriteString(c, "hi")
				data, _ := io.ReadAll(c)
				upstreamEOF <- string(data)
				io.WriteString(c, "got:"+string(data))
			}()
		}
	}()
	return l.Addr().String(), upstreamEOF
}

func connectReq(target string, headers ...string) string {
	return "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n" + strings.Join(headers, "") + "\r\n"
}

func TestConnectTunnel(t *testing.T) {
	addr, _ := startEcho(t)
	h := newHarness(t, addr)
	cl, done := serve(t, context.Background(), h.srv)
	cl.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(cl, connectReq(addr, "Proxy-Authorization: Basic c2VjcmV0\r\n"))
	br := bufio.NewReader(cl)
	if st := readReply(t, br); st != 200 {
		t.Fatalf("status %d, want 200", st)
	}
	if l, _ := br.ReadString('\n'); l != "\r\n" {
		t.Fatalf("200 reply has headers: %q", l)
	}
	// upstream to client first, then client to upstream, then half-close.
	hi := make([]byte, 2)
	if _, err := io.ReadFull(br, hi); err != nil || string(hi) != "hi" {
		t.Fatalf("got %q, %v; want hi", hi, err)
	}
	io.WriteString(cl, "hello")
	cl.(*net.TCPConn).CloseWrite() // half-close: the answer must still arrive
	rest, err := io.ReadAll(br)
	if err != nil || string(rest) != "got:hello" {
		t.Fatalf("got %q, %v; want got:hello", rest, err)
	}
	<-done
	evs := h.Events()
	if len(evs) != 1 {
		t.Fatalf("events %+v", evs)
	}
	_, p, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(p)
	want := Event{Host: "127.0.0.1", Port: port, Status: 200, Allowed: true, Up: 5, Down: 11}
	if evs[0] != want {
		t.Errorf("event %+v, want %+v", evs[0], want)
	}
}

func TestConnectRefusals(t *testing.T) {
	long := strings.Repeat("a", 5000)
	many := strings.Repeat("X-Pad: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\r\n", 150)
	tests := []struct {
		name       string
		raw        string
		status     int
		body       string // substring of the reply body
		wantCode   string
		wantDialed bool
	}{
		{"not allowed", connectReq("other.test:443"), 403, "other.test:443 is not in network_allow", CodeNotAllowed, false},
		{"wrong port", connectReq("example.com:80"), 403, "example.com:80 is not in network_allow", CodeNotAllowed, false},
		{"private resolution", connectReq("internal.test:443"), 403, "private address", CodeBadAddress, false},
		{"port zero", connectReq("example.com:0"), 400, "invalid port", CodeBadPort, false},
		{"no port", connectReq("example.com"), 400, "", "", false},
		{"userinfo target", connectReq("a@example.com:443"), 400, "", CodeBadRequest, false},
		{"absolute-form target", "CONNECT https://example.com:443/ HTTP/1.1\r\n\r\n", 400, "", CodeBadRequest, false},

		{"GET", "GET / HTTP/1.1\r\nHost: example.com\r\n\r\n", 405, "only HTTPS via CONNECT is supported", CodeBadRequest, false},
		{"GET absolute", "GET http://example.com/ HTTP/1.1\r\n\r\n", 405, "only HTTPS via CONNECT", CodeBadRequest, false},
		{"POST", "POST http://example.com/ HTTP/1.1\r\nContent-Length: 4\r\n\r\nabcd", 405, "only HTTPS via CONNECT", CodeBadRequest, false},
		{"lowercase method", "connect example.com:443 HTTP/1.1\r\n\r\n", 405, "only HTTPS via CONNECT", CodeBadRequest, false},

		{"garbage line", "hello\r\n\r\n", 400, "malformed request line", CodeBadRequest, false},
		{"double space", "CONNECT  example.com:443 HTTP/1.1\r\n\r\n", 400, "malformed request line", CodeBadRequest, false},
		{"http 1.0", "CONNECT example.com:443 HTTP/1.0\r\n\r\n", 400, "HTTP/1.1", CodeBadRequest, false},
		{"bare LF", "CONNECT example.com:443 HTTP/1.1\n\n", 400, "CRLF", CodeBadRequest, false},
		{"NUL in header", "CONNECT example.com:443 HTTP/1.1\r\nX: a\x00b\r\n\r\n", 400, "control characters", CodeBadRequest, false},
		{"header without colon", connectReq("example.com:443", "Broken\r\n"), 400, "malformed header", CodeBadRequest, false},
		{"space before colon", connectReq("example.com:443", "X-A : b\r\n"), 400, "malformed header", CodeBadRequest, false},
		{"obs-fold", connectReq("example.com:443", "X-A: b\r\n c\r\n"), 400, "folded", CodeBadRequest, false},
		{"transfer-encoding", connectReq("example.com:443", "Transfer-Encoding: chunked\r\n"), 400, "Transfer-Encoding", CodeBadRequest, false},
		{"content-length", connectReq("example.com:443", "Content-Length: 5\r\n"), 400, "body", CodeBadRequest, false},
		{"duplicate content-length", connectReq("example.com:443", "Content-Length: 0\r\nContent-Length: 0\r\n"), 400, "body", CodeBadRequest, false},
		{"host mismatch", "CONNECT example.com:443 HTTP/1.1\r\nHost: other.test:443\r\n\r\n", 400, "Host does not match", CodeBadRequest, false},
		{"host mismatch port", "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com\r\n\r\n", 400, "Host does not match", CodeBadRequest, false},
		{"duplicate host", connectReq("example.com:443", "Host: example.com:443\r\n"), 400, "Host does not match", CodeBadRequest, false},
		{"pipelined bytes", connectReq("example.com:443") + "\x16\x03\x01clienthello", 400, "before the tunnel", CodeBadRequest, false},
		{"pipelined request", connectReq("example.com:443") + "GET / HTTP/1.1\r\n\r\n", 400, "before the tunnel", CodeBadRequest, false},

		{"huge line", "CONNECT example.com:443 HTTP/1.1\r\nX: " + long + "\r\n\r\n", 431, "too large", CodeBadRequest, false},
		{"many headers", "CONNECT example.com:443 HTTP/1.1\r\n" + many + "\r\n", 431, "too large", CodeBadRequest, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, "example.com:443", "example.com:8443", "internal.test")
			status, body := roundTrip(t, h.srv, tt.raw)
			if status != tt.status || !strings.Contains(body, tt.body) {
				t.Errorf("got %d %q, want %d containing %q", status, body, tt.status, tt.body)
			}
			if n := h.dials.Load(); n != 0 {
				t.Errorf("%d dials, want 0", n)
			}
			evs := h.Events()
			if len(evs) != 1 || evs[0].Status != tt.status || evs[0].Allowed || evs[0].Up != 0 {
				t.Fatalf("events %+v", evs)
			}
			if tt.wantCode != "" && evs[0].Code != tt.wantCode {
				t.Errorf("code %q, want %q", evs[0].Code, tt.wantCode)
			}
		})
	}
}

func TestConnectDeniedBodyIsReason(t *testing.T) {
	h := newHarness(t, "example.com:443")
	status, body := roundTrip(t, h.srv, connectReq("other.test:443"))
	ev := h.Events()[0]
	if status != 403 || body != ev.Reason+"\n" || ev.Host != "other.test" || ev.Port != 443 {
		t.Errorf("status %d body %q event %+v", status, body, ev)
	}
}

func TestConnectDialError(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback: %v", err)
	}
	addr := l.Addr().String()
	l.Close() // nothing listens there now
	h := newHarness(t, addr)
	status, body := roundTrip(t, h.srv, connectReq(addr))
	if status != 502 {
		t.Fatalf("status %d, want 502 (%q)", status, body)
	}
	if strings.Contains(body, "refused") || strings.Contains(body, "dial tcp") {
		t.Errorf("502 body leaks details: %q", body)
	}
	evs := h.Events()
	if len(evs) != 1 || !evs[0].Allowed || evs[0].Code != CodeDialError || evs[0].Err == nil {
		t.Errorf("events %+v", evs)
	}
}

// Bytes that arrive while the proxy dials are not tunnel data: 400, and the
// upstream connection is closed without a 200.
func TestConnectBytesDuringDial(t *testing.T) {
	addr, upstreamEOF := startEcho(t)
	h := newHarness(t, addr)
	cl, done := serve(t, context.Background(), h.srv)
	d := h.srv.Dialer
	hook := d.rewrite
	d.rewrite = func(a string) string {
		io.WriteString(cl, "\x16\x03\x01early") // the client does not wait for the 200
		time.Sleep(100 * time.Millisecond)
		return hook(a)
	}
	cl.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(cl, connectReq(addr))
	br := bufio.NewReader(cl)
	if st := readReply(t, br); st != 400 {
		t.Fatalf("status %d, want 400", st)
	}
	<-done
	select {
	case got := <-upstreamEOF:
		if got != "" {
			t.Errorf("upstream received %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Error("upstream not closed")
	}
}

func TestConnectLimit(t *testing.T) {
	addr, _ := startEcho(t)
	h := newHarness(t, addr)
	h.srv.sem = make(chan struct{}, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var held []net.Conn
	for range 2 {
		cl, _ := serve(t, ctx, h.srv)
		cl.SetDeadline(time.Now().Add(5 * time.Second))
		io.WriteString(cl, connectReq(addr))
		if st := readReply(t, bufio.NewReader(cl)); st != 200 {
			t.Fatalf("status %d, want 200", st)
		}
		held = append(held, cl)
	}
	status, _ := roundTrip(t, h.srv, connectReq(addr))
	if status != 503 {
		t.Fatalf("status %d, want 503", status)
	}
	if evs := h.Events(); evs[len(evs)-1].Code != CodeLimit {
		t.Errorf("last event %+v", evs[len(evs)-1])
	}
	// Closing a tunnel frees its slot.
	held[0].Close()
	deadline := time.Now().Add(5 * time.Second)
	for len(h.srv.sem) == 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(h.srv.sem) == 2 {
		t.Error("slot not released after the tunnel closed")
	}
}

func TestConnectIdleTimeout(t *testing.T) {
	addr, upstreamEOF := startEcho(t)
	h := newHarness(t, addr)
	h.srv.idle = 150 * time.Millisecond
	cl, done := serve(t, context.Background(), h.srv)
	cl.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(cl, connectReq(addr))
	br := bufio.NewReader(cl)
	if st := readReply(t, br); st != 200 {
		t.Fatalf("status %d", st)
	}
	br.ReadString('\n') // blank line
	start := time.Now()
	// The echo server sent "hi" at once; after that nothing moves.
	if b, err := io.ReadAll(br); err != nil || string(b) != "hi" {
		t.Fatalf("client read %q, %v; want hi then EOF", b, err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("took %v to close an idle tunnel", d)
	}
	<-done
	select {
	case <-upstreamEOF:
	case <-time.After(2 * time.Second):
		t.Error("upstream not closed")
	}
}

// Traffic in one direction only keeps the tunnel alive.
func TestConnectIdleCountsBothDirections(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback: %v", err)
	}
	defer l.Close()
	go func() { // upstream: send a byte every 60 ms, 6 times, then close
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		for range 6 {
			time.Sleep(60 * time.Millisecond)
			c.Write([]byte("x"))
		}
	}()
	h := newHarness(t, l.Addr().String())
	h.srv.idle = 150 * time.Millisecond
	cl, _ := serve(t, context.Background(), h.srv)
	cl.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(cl, connectReq(l.Addr().String()))
	br := bufio.NewReader(cl)
	readReply(t, br)
	br.ReadString('\n')
	if b, err := io.ReadAll(br); err != nil || string(b) != "xxxxxx" {
		t.Errorf("got %q, %v; want six bytes before the close", b, err)
	}
}

func TestConnectHeaderTimeout(t *testing.T) {
	h := newHarness(t, "example.com:443")
	h.srv.headerTimeout = 100 * time.Millisecond
	cl, done := serve(t, context.Background(), h.srv)
	cl.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(cl, "CONNECT example.com:443 HTTP/1.1\r\nHost: exam") // then stall
	if st := readReply(t, bufio.NewReader(cl)); st != 408 {
		t.Errorf("status %d, want 408", st)
	}
	<-done
}

func TestConnectClientGoneBeforeRequest(t *testing.T) {
	h := newHarness(t, "example.com:443")
	cl, done := serve(t, context.Background(), h.srv)
	cl.Close()
	<-done
	if evs := h.Events(); len(evs) != 0 {
		t.Errorf("events %+v, want none", evs)
	}
}

func TestConnectContextCancel(t *testing.T) {
	addr, upstreamEOF := startEcho(t)
	h := newHarness(t, addr)
	ctx, cancel := context.WithCancel(context.Background())
	cl, done := serve(t, ctx, h.srv)
	cl.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(cl, connectReq(addr))
	br := bufio.NewReader(cl)
	readReply(t, br)
	br.ReadString('\n')
	io.ReadFull(br, make([]byte, 2)) // "hi": the tunnel is live
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not return after cancel")
	}
	if _, err := io.ReadAll(br); err != nil && !strings.Contains(err.Error(), "reset") {
		t.Errorf("client not closed: %v", err)
	}
	select {
	case <-upstreamEOF:
	case <-time.After(2 * time.Second):
		t.Error("upstream not closed")
	}
}

// A canceled context also ends a request that is still being read.
func TestConnectContextCancelDuringHeaders(t *testing.T) {
	h := newHarness(t, "example.com:443")
	ctx, cancel := context.WithCancel(context.Background())
	cl, done := serve(t, ctx, h.srv)
	io.WriteString(cl, "CONNECT example.com")
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not return after cancel")
	}
}

// With no OnEvent the decisions go to slog, with host and port and nothing from the request.
func TestConnectDefaultsToSlog(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	h := newHarness(t, "example.com:443")
	h.srv.OnEvent = nil
	status, _ := roundTrip(t, h.srv, connectReq("other.test:443", "Proxy-Authorization: Basic SECRETVALUE\r\n"))
	if status != http.StatusForbidden {
		t.Fatalf("status %d", status)
	}
	got := buf.String()
	for _, want := range []string{"net.deny", "level=WARN", "host=other.test", "port=443", "status=403", "code=not_allowed"} {
		if !strings.Contains(got, want) {
			t.Errorf("log %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "SECRETVALUE") || strings.Contains(got, "Proxy-Authorization") {
		t.Errorf("log leaks request content: %q", got)
	}
}

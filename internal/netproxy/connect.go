package netproxy

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Limits of the CONNECT server. They are constants, not configuration.
const (
	// maxTunnels is the number of connections one Server handles at once, from
	// the first byte to the close of the tunnel. The excess gets 503. The
	// design caps a command at 64 live connections.
	maxTunnels = 64
	// idleTimeout closes an established tunnel after this long without a byte
	// in either direction. Long enough for a slow registry download or a
	// server that thinks before it answers, short enough to free the slot.
	idleTimeout = 5 * time.Minute
	// headerTimeout is the total time to receive the request line and headers.
	headerTimeout = 10 * time.Second
	// maxHeaderBytes caps the request line plus headers, CRLFs included.
	// Larger requests get 431.
	maxHeaderBytes = 8 << 10
	// writeTimeout bounds one reply to a client that does not read.
	writeTimeout = 5 * time.Second
)

// Event codes added to the Decision codes. Status is the HTTP status sent.
const (
	CodeLimit     = "limit"      // 503, too many concurrent tunnels
	CodeDialError = "dial_error" // 502, allowed by policy but the connect failed
)

// Event describes one CONNECT attempt. It is reported once per connection:
// when it is refused or fails, or when an established tunnel closes (then
// Up and Down are final). It carries nothing beyond host:port: no headers, no
// request bytes, no resolved address.
type Event struct {
	Host    string // normalised target host; empty when no target was parsed
	Port    int
	Status  int    // HTTP status sent to the client; 200 for an established tunnel
	Allowed bool   // the policy allowed the target (also true for a 502)
	Code    string // Decision code or Code* constant; "" when Status is 200
	Reason  string // one line safe for the log and the model; "" when Status is 200
	Up      int64  // bytes client to upstream
	Down    int64  // bytes upstream to client
	Err     error  // operational detail (dial failure); for the log only, never sent to the client
}

// Server answers HTTP CONNECT requests on connections it is given, one request
// per connection. Use NewServer. Safe for concurrent use by many Serve calls.
type Server struct {
	Dialer *Dialer
	// OnEvent receives every Event. Nil logs through slog.Default: net.deny at
	// INFO for refusals and failures, net.allow at DEBUG for tunnels.
	OnEvent func(Event)

	sem           chan struct{}
	idle          time.Duration // test hooks, default to the constants
	headerTimeout time.Duration
}

// NewServer returns a Server that consults d.
func NewServer(d *Dialer) *Server {
	return &Server{Dialer: d, sem: make(chan struct{}, maxTunnels), idle: idleTimeout, headerTimeout: headerTimeout}
}

// Serve handles one client connection: it reads one request, answers it and,
// for an allowed CONNECT, pipes bytes both ways until either side closes, the
// tunnel is idle, or ctx ends. It returns when the tunnel is over; conn and
// the upstream connection are always closed.
//
// Replies: 200 tunnel; 400 malformed (bad request line or header, a body,
// Transfer-Encoding, Host different from the target, bytes after the headers,
// bad target or port); 403 denied by policy (body is Decision.Reason); 405 not
// CONNECT; 408 headers too slow; 431 headers over maxHeaderBytes; 502 the
// connect failed (generic body); 503 too many tunnels.
func (s *Server) Serve(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()

	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	default:
		s.refuse(conn, Event{}, http.StatusServiceUnavailable, CodeLimit, "too many concurrent tunnels")
		return
	}

	conn.SetReadDeadline(time.Now().Add(s.headerTimeout))
	br := bufio.NewReaderSize(conn, 4096)
	target, herr := readHead(br)
	if herr != nil {
		if herr.status != 0 {
			s.refuse(conn, Event{}, herr.status, CodeBadRequest, herr.reason)
		}
		return
	}
	conn.SetReadDeadline(time.Time{})

	up, dec, err := s.Dialer.Dial(ctx, target)
	ev := Event{Host: dec.Host, Port: dec.Port, Allowed: dec.Allowed, Code: dec.Code, Reason: dec.Reason}
	switch {
	case !dec.Allowed:
		status := http.StatusForbidden
		if dec.Code != CodeNotAllowed && dec.Code != CodeBadAddress {
			status = http.StatusBadRequest
		}
		s.refuse(conn, ev, status, dec.Code, dec.Reason)
		return
	case err != nil:
		ev.Err = err
		s.refuse(conn, ev, http.StatusBadGateway, CodeDialError, "connection to "+net.JoinHostPort(dec.Host, strconv.Itoa(dec.Port))+" failed")
		return
	}
	defer up.Close()
	defer context.AfterFunc(ctx, func() { up.Close() })()

	// Bytes sent before the 200 are not tunnel data (already-buffered ones
	// were caught by readHead). A real read with a 1 ms deadline sees what
	// arrived while we were dialing; a past deadline would never try the read.
	conn.SetReadDeadline(time.Now().Add(time.Millisecond))
	if n, _ := conn.Read(make([]byte, 1)); n > 0 {
		s.refuse(conn, ev, http.StatusBadRequest, CodeBadRequest, "data sent before the tunnel was established")
		return
	}
	conn.SetReadDeadline(time.Time{})

	conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	conn.SetWriteDeadline(time.Time{})

	ev.Status, ev.Code, ev.Reason = http.StatusOK, "", ""
	ev.Up, ev.Down = s.pipe(conn, up)
	s.report(ev)
}

// refuse sends an error reply and reports the event.
func (s *Server) refuse(conn net.Conn, ev Event, status int, code, reason string) {
	ev.Status, ev.Code, ev.Reason = status, code, reason
	body := reason + "\n"
	extra := ""
	if status == http.StatusMethodNotAllowed {
		extra = "Allow: CONNECT\r\n"
	}
	conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	fmt.Fprintf(conn, "HTTP/1.1 %d %s\r\n%sContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
		status, http.StatusText(status), extra, len(body), body)
	s.report(ev)
}

func (s *Server) report(ev Event) {
	if s.OnEvent != nil {
		s.OnEvent(ev)
		return
	}
	attrs := []slog.Attr{slog.String("host", ev.Host), slog.Int("port", ev.Port), slog.Int("status", ev.Status)}
	if ev.Status == http.StatusOK {
		attrs = append(attrs, slog.Int64("up", ev.Up), slog.Int64("down", ev.Down))
		slog.LogAttrs(context.Background(), slog.LevelDebug, "net.allow", attrs...)
		return
	}
	attrs = append(attrs, slog.String("code", ev.Code), slog.String("reason", ev.Reason))
	if ev.Err != nil {
		attrs = append(attrs, slog.String("error", ev.Err.Error()))
	}
	slog.LogAttrs(context.Background(), slog.LevelInfo, "net.deny", attrs...)
}

// pipe copies both ways and returns the byte counts (client to upstream,
// upstream to client). When a side reaches EOF the other side gets a write
// half-close (a connection without CloseWrite is closed whole); any other
// error closes both.
func (s *Server) pipe(client, up net.Conn) (upN, downN int64) {
	var last atomic.Int64
	last.Store(time.Now().UnixNano())
	var wg sync.WaitGroup
	for _, h := range []struct {
		dst, src net.Conn
		n        *int64
	}{{up, client, &upN}, {client, up, &downN}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.copyHalf(h.dst, h.src, &last, h.n)
		}()
	}
	wg.Wait()
	return upN, downN
}

func (s *Server) copyHalf(dst, src net.Conn, last *atomic.Int64, n *int64) {
	buf := make([]byte, 32<<10)
	for {
		src.SetReadDeadline(time.Now().Add(s.idle))
		m, err := src.Read(buf)
		if m > 0 {
			last.Store(time.Now().UnixNano())
			dst.SetWriteDeadline(time.Now().Add(s.idle))
			if _, werr := dst.Write(buf[:m]); werr != nil {
				dst.Close()
				src.Close()
				return
			}
			*n += int64(m)
		}
		if err == nil {
			continue
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() && time.Since(time.Unix(0, last.Load())) < s.idle {
			continue // the other direction moved data recently: the tunnel is not idle
		}
		if cw, ok := dst.(interface{ CloseWrite() error }); ok && errors.Is(err, io.EOF) {
			cw.CloseWrite()
		} else {
			dst.Close()
			src.Close()
		}
		return
	}
}

// httpErr is a parse failure. status 0 means: say nothing, just close.
type httpErr struct {
	status int
	reason string
}

func bad(reason string) *httpErr { return &httpErr{http.StatusBadRequest, reason} }

// readHead reads the request line and headers and returns the CONNECT target.
// It is strict on purpose: the proxy never forwards headers, so anything odd
// is refused rather than interpreted. A missing Host header is accepted (the
// target is the authority); a present one must equal the target.
func readHead(br *bufio.Reader) (string, *httpErr) {
	total := 0
	next := func() (string, *httpErr) {
		b, err := br.ReadSlice('\n')
		total += len(b)
		var ne net.Error
		switch {
		case errors.Is(err, bufio.ErrBufferFull), err == nil && total > maxHeaderBytes:
			return "", &httpErr{http.StatusRequestHeaderFieldsTooLarge, "request headers too large"}
		case errors.As(err, &ne) && ne.Timeout():
			return "", &httpErr{http.StatusRequestTimeout, "timed out reading the request"}
		case err != nil:
			return "", &httpErr{} // client went away
		case !bytes.HasSuffix(b, []byte("\r\n")):
			return "", bad("lines must end in CRLF")
		}
		l := string(b[:len(b)-2])
		if strings.IndexFunc(l, func(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f }) >= 0 {
			return "", bad("control characters in the request")
		}
		return l, nil
	}

	line, herr := next()
	if herr != nil {
		return "", herr
	}
	parts := strings.Split(line, " ")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" {
		return "", bad("malformed request line")
	}
	if parts[0] != "CONNECT" {
		return "", &httpErr{http.StatusMethodNotAllowed, "only HTTPS via CONNECT is supported"}
	}
	if parts[2] != "HTTP/1.1" {
		return "", bad("only HTTP/1.1 is supported")
	}
	target := parts[1]

	hosts, lengths := 0, 0
	for {
		line, herr := next()
		if herr != nil {
			return "", herr
		}
		if line == "" {
			break
		}
		if line[0] == ' ' || line[0] == '\t' {
			return "", bad("folded headers are not allowed")
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok || name == "" || strings.ContainsAny(name, " \t") {
			return "", bad("malformed header")
		}
		value = strings.Trim(value, " \t")
		switch strings.ToLower(name) {
		case "transfer-encoding":
			return "", bad("Transfer-Encoding is not allowed")
		case "content-length":
			if lengths++; lengths > 1 || value != "0" {
				return "", bad("a request body is not allowed")
			}
		case "host":
			if hosts++; hosts > 1 || !strings.EqualFold(value, target) {
				return "", bad("Host does not match the CONNECT target")
			}
		}
	}
	if br.Buffered() > 0 {
		return "", bad("data sent before the tunnel was established")
	}
	return target, nil
}

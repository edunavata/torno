//go:build linux

package netproxy

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// pair returns the host end for Receive and the sandbox end as a UnixConn.
func pair(t *testing.T) (host *os.File, sandbox *net.UnixConn) {
	t.Helper()
	h, s, err := NewSocketpair()
	if errors.Is(err, syscall.EPERM) {
		t.Skip("socketpair denied: running under the sandbox's seccomp filter")
	}
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.FileConn(s)
	s.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return h, c.(*net.UnixConn)
}

// send writes one message with a one-byte payload carrying fds.
func send(t *testing.T, c *net.UnixConn, fds ...int) {
	t.Helper()
	var oob []byte
	if len(fds) > 0 {
		oob = syscall.UnixRights(fds...)
	}
	if _, _, err := c.WriteMsgUnix([]byte{0}, oob, nil); err != nil {
		t.Fatal(err)
	}
}

// tcpFd returns the client side of a connected loopback TCP socket as a raw
// fd the caller closes, and the accepted end the test keeps.
func tcpFd(t *testing.T) (fd int, peer net.Conn) {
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
	sc, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sc.Close() })
	f, err := cl.(*net.TCPConn).File()
	cl.Close() // only the descriptor in f keeps the client socket alive
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fd, err = syscall.Dup(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	return fd, sc
}

// runReceive starts Receive and returns a channel with its result.
func runReceive(ctx context.Context, host *os.File, serve ServeFunc) <-chan error {
	done := make(chan error, 1)
	go func() { done <- Receive(ctx, host, serve) }()
	return done
}

func wait(t *testing.T, done <-chan error, what string) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not return", what)
		return nil
	}
}

func openFds(t *testing.T) int {
	t.Helper()
	ents, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("no /proc/self/fd: %v", err)
	}
	return len(ents)
}

// Everything the relay accepts is served by Server end to end: the relay
// passes the connection, Server reads CONNECT, dials the allowed loopback
// literal and pipes bytes; nothing leaks afterwards.
func TestRelayEndToEnd(t *testing.T) { noLeak(t, "run", relayEndToEnd) }

func relayEndToEnd(t *testing.T) {
	addr, _ := startEcho(t)
	h := newHarness(t, addr)

	host, sb := pair(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	recv := runReceive(ctx, host, h.srv.Serve)
	rel := make(chan error, 1)
	go func() { rel <- relay(ctx, l, sb) }()

	for i := 0; i < 3; i++ { // the relay keeps going after the first connection
		cl, err := net.Dial("tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		cl.SetDeadline(time.Now().Add(5 * time.Second))
		io.WriteString(cl, connectReq(addr))
		br := bufio.NewReader(cl)
		if st := readReply(t, br); st != 200 {
			t.Fatalf("conn %d: status %d, want 200", i, st)
		}
		if l, _ := br.ReadString('\n'); l != "\r\n" {
			t.Fatalf("200 reply has headers: %q", l)
		}
		io.WriteString(cl, "hello")
		cl.(*net.TCPConn).CloseWrite()
		got, err := io.ReadAll(br)
		if err != nil || string(got) != "higot:hello" {
			t.Fatalf("conn %d: got %q, %v; want higot:hello", i, got, err)
		}
		cl.Close()
	}

	// A destination the policy refuses is refused by the host, through the same path.
	cl, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	cl.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(cl, connectReq("example.org:443"))
	if st := readReply(t, bufio.NewReader(cl)); st != 403 {
		t.Fatalf("status %d, want 403", st)
	}
	cl.Close()

	cancel()
	if err := wait(t, recv, "Receive"); err != nil {
		t.Errorf("Receive: %v", err)
	}
	if err := wait(t, rel, "relay"); err != nil {
		t.Errorf("relay: %v", err)
	}
}

// noLeak runs f as a subtest (so its cleanups run) and checks that it left no
// descriptor open.
func noLeak(t *testing.T, name string, f func(t *testing.T)) {
	t.Helper()
	before := openFds(t)
	t.Run(name, f)
	assertFds(t, before)
}

func assertFds(t *testing.T, before int) {
	t.Helper()
	var after int
	for i := 0; i < 50; i++ { // closes by goroutines settle shortly after return
		if after = openFds(t); after <= before {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("open fds: %d before, %d after", before, after)
}

// What the host does with descriptors it should not trust: the bad one is
// closed and ignored, and the next good one is still served.
func TestReceiveValidation(t *testing.T) {
	listening := func(t *testing.T) int {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Skipf("no loopback: %v", err)
		}
		t.Cleanup(func() { l.Close() })
		f, _ := l.(*net.TCPListener).File()
		defer f.Close()
		fd, _ := syscall.Dup(int(f.Fd()))
		return fd
	}
	tests := []struct {
		name string
		fds  func(t *testing.T) []int
	}{
		{"no fd", func(*testing.T) []int { return nil }},
		{"unix socket", func(t *testing.T) []int {
			p, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
			if err != nil {
				t.Fatal(err)
			}
			syscall.Close(p[1])
			return []int{p[0]}
		}},
		{"pipe", func(t *testing.T) []int {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			w.Close()
			fd, _ := syscall.Dup(int(r.Fd()))
			r.Close()
			return []int{fd}
		}},
		{"regular file", func(t *testing.T) []int {
			fd, err := syscall.Open("/dev/null", syscall.O_RDONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			return []int{fd}
		}},
		{"udp socket", func(t *testing.T) []int {
			fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0)
			if err != nil {
				t.Fatal(err)
			}
			return []int{fd}
		}},
		{"listening tcp socket", func(t *testing.T) []int { return []int{listening(t)} }},
		{"two fds", func(t *testing.T) []int {
			a, _ := tcpFd(t)
			b, _ := tcpFd(t)
			return []int{a, b}
		}},
	}
	for _, tt := range tests {
		noLeak(t, tt.name, func(t *testing.T) {
			host, sb := pair(t)
			var served atomic.Int32
			got := make(chan net.Conn, 1)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := runReceive(ctx, host, func(_ context.Context, c net.Conn) {
				served.Add(1)
				got <- c
			})
			bad := tt.fds(t)
			send(t, sb, bad...)
			closeFds(bad) // our copies; the host got its own
			good, _ := tcpFd(t)
			send(t, sb, good)
			syscall.Close(good)
			select {
			case c := <-got:
				c.Close()
			case <-time.After(5 * time.Second):
				t.Fatal("the good descriptor after the bad one was not served")
			}
			if n := served.Load(); n != 1 {
				t.Errorf("served %d connections, want only the good one", n)
			}
			sb.Close()
			if err := wait(t, done, "Receive"); err != nil {
				t.Errorf("Receive: %v", err)
			}
		})
	}
}

// More descriptors than a message may carry is an error, not a quiet drop,
// and the descriptors the kernel truncated are not left open.
func TestReceiveTruncated(t *testing.T) { noLeak(t, "run", receiveTruncated) }

func receiveTruncated(t *testing.T) {
	host, sb := pair(t)
	done := runReceive(context.Background(), host, func(context.Context, net.Conn) { t.Error("served") })
	var fds []int
	for i := 0; i < maxFdsPerMsg+2; i++ {
		fd, _ := tcpFd(t)
		fds = append(fds, fd)
	}
	send(t, sb, fds...)
	closeFds(fds)
	if err := wait(t, done, "Receive"); err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Errorf("Receive: %v, want a truncation error", err)
	}
}

// The cap on connections in the callback: the excess is closed unserved.
func TestReceiveInFlightCap(t *testing.T) {
	host, sb := pair(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var started atomic.Int32
	release := make(chan struct{})
	done := runReceive(ctx, host, func(_ context.Context, c net.Conn) {
		started.Add(1)
		<-release
	})
	peers := make([]net.Conn, 0, maxInFlight+1)
	for i := 0; i <= maxInFlight; i++ {
		fd, peer := tcpFd(t)
		peers = append(peers, peer)
		send(t, sb, fd)
		syscall.Close(fd)
	}
	// The last peer sees EOF when the host closes the excess connection.
	last := peers[len(peers)-1]
	last.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := last.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("excess connection: read %v, want EOF", err)
	}
	// The excess is closed as soon as the slots are taken, but the goroutine of
	// the connection that took the last slot may not have incremented started yet.
	deadline := time.Now().Add(5 * time.Second)
	for started.Load() < maxInFlight && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := started.Load(); n != maxInFlight {
		t.Errorf("%d callbacks started, want %d", n, maxInFlight)
	}
	close(release)
	cancel()
	wait(t, done, "Receive")
}

// Cancelling ctx and the peer closing each end both loops.
func TestLoopsEnd(t *testing.T) {
	noLeak(t, "ctx", func(t *testing.T) {
		host, sb := pair(t)
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Skipf("no loopback: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		recv := runReceive(ctx, host, func(context.Context, net.Conn) {})
		rel := make(chan error, 1)
		go func() { rel <- relay(ctx, l, sb) }()
		time.Sleep(50 * time.Millisecond)
		cancel()
		if err := wait(t, recv, "Receive"); err != nil {
			t.Errorf("Receive: %v", err)
		}
		if err := wait(t, rel, "relay"); err != nil {
			t.Errorf("relay: %v", err)
		}
	})
	noLeak(t, "host closes", func(t *testing.T) {
		host, sb := pair(t)
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Skipf("no loopback: %v", err)
		}
		rel := make(chan error, 1)
		go func() { rel <- relay(context.Background(), l, sb) }()
		host.Close()
		if err := wait(t, rel, "relay"); err != nil {
			t.Errorf("relay: %v", err)
		}
		if c, err := net.Dial("tcp", l.Addr().String()); err == nil {
			c.Close()
			t.Error("the relay's listener is still open")
		}
	})
	t.Run("sandbox closes", func(t *testing.T) {
		host, sb := pair(t)
		var calls sync.WaitGroup
		calls.Add(1)
		recv := runReceive(context.Background(), host, func(ctx context.Context, c net.Conn) {
			defer calls.Done()
			<-ctx.Done() // Receive ends the callbacks when the pair closes
		})
		fd, _ := tcpFd(t)
		send(t, sb, fd)
		syscall.Close(fd)
		time.Sleep(50 * time.Millisecond)
		sb.Close()
		if err := wait(t, recv, "Receive"); err != nil {
			t.Errorf("Receive: %v", err)
		}
		calls.Wait()
	})
}

// Relay refuses anything but a loopback IP literal, before touching the fd.
func TestRelayAddress(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:3128", ":3128", "[::]:3128", "192.0.2.1:3128", "localhost:3128", "127.0.0.1", "10.0.0.1:1"} {
		if err := Relay(context.Background(), -1, addr); err == nil || !strings.Contains(err.Error(), "loopback") {
			t.Errorf("Relay(%q) = %v, want a loopback error", addr, err)
		}
	}
}

// RelayListener refuses a listener that is not on loopback, and closes it.
func TestRelayListenerAddress(t *testing.T) {
	l, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Skipf("no network: %v", err)
	}
	if err := RelayListener(context.Background(), -1, l); err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("RelayListener on 0.0.0.0 = %v, want a loopback error", err)
	}
	if _, err := l.Accept(); err == nil {
		t.Fatal("listener left open")
	}
}

// Relay (fd number and address) works: it listens where told and ends on ctx.
func TestRelayFd(t *testing.T) {
	host, sb := pair(t)
	f, _ := sb.File() // a dup for Relay to own
	fd, _ := syscall.Dup(int(f.Fd()))
	f.Close()
	p, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback: %v", err)
	}
	addr := p.Addr().String()
	p.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rel := make(chan error, 1)
	go func() { rel <- Relay(ctx, fd, addr) }()
	var cl net.Conn
	for i := 0; i < 100; i++ {
		if cl, err = net.Dial("tcp", addr); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	got := make(chan net.Conn, 1)
	recv := runReceive(ctx, host, func(_ context.Context, c net.Conn) { got <- c })
	select {
	case c := <-got:
		c.Close()
	case <-time.After(5 * time.Second):
		t.Fatal("connection not received")
	}
	cancel()
	wait(t, rel, "relay")
	wait(t, recv, "Receive")
}

// The relay in a real bwrap sandbox with its own network namespace and the
// socketpair inherited as fd 3: the relay listens on loopback inside, the
// command connects, and the host serves the connection. (The D-058 filter is
// not applied here: that program is private to internal/shell. T178 wires the
// real one and keeps this case under it.)
func TestRelayInBwrap(t *testing.T) {
	if os.Getenv("TORNO_RELAY_HELPER") != "" {
		return
	}
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("bwrap not installed")
	}
	if out, err := exec.Command(bwrap, "--unshare-all", "--ro-bind", "/", "/", "true").CombinedOutput(); err != nil {
		t.Skipf("bwrap unusable: %v: %s", err, out)
	}
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	addr, _ := startEcho(t)
	h := newHarness(t, addr)
	host, sb := pair(t)
	sf, _ := sb.File()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	recv := runReceive(ctx, host, h.srv.Serve)

	// Inside: the relay (this test binary in helper mode) runs in the
	// background; the test command asks it for a tunnel through bash's /dev/tcp.
	script := `"$HELPER" -test.run='^TestRelayHelper$' &
for i in $(seq 50); do (exec 5<>/dev/tcp/127.0.0.1/3128) 2>/dev/null && break; sleep 0.1; done
exec 5<>/dev/tcp/127.0.0.1/3128
printf 'CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n' "$ADDR" "$ADDR" >&5
head -c 40 <&5 | head -1 | tr -d '\r'`
	cmd := exec.CommandContext(ctx, bwrap, "--unshare-all", "--die-with-parent", "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc",
		"--setenv", "HELPER", self, "--setenv", "ADDR", addr, "--setenv", "TORNO_RELAY_HELPER", "3", "bash", "-c", script)
	cmd.ExtraFiles = []*os.File{sf}
	out, err := cmd.CombinedOutput()
	sf.Close()
	sb.Close()
	if err != nil {
		t.Fatalf("bwrap: %v: %s", err, out)
	}
	if !strings.Contains(string(out), "HTTP/1.1 200") {
		t.Fatalf("output %q, want a 200 reply through the relay", out)
	}
	cancel()
	wait(t, recv, "Receive")
}

// TestRelayHelper is the relay process of TestRelayInBwrap: it does nothing
// unless TORNO_RELAY_HELPER names the inherited descriptor.
func TestRelayHelper(t *testing.T) {
	v := os.Getenv("TORNO_RELAY_HELPER")
	if v == "" {
		t.Skip("helper for TestRelayInBwrap")
	}
	fd, _ := strconv.Atoi(v)
	if err := Relay(context.Background(), fd, RelayAddr); err != nil {
		t.Fatal(err)
	}
}

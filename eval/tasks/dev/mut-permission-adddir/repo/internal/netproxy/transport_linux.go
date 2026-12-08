//go:build linux

package netproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
)

// NewSocketpair returns the two ends of an anonymous, close-on-exec socketpair
// for one command: the host keeps host and gives it to Receive; sandbox goes to
// the child (exec.Cmd.ExtraFiles) and the caller closes its own copy after
// start, so that the host sees the pair close when the sandbox ends.
// SOCK_SEQPACKET keeps one message per descriptor.
func NewSocketpair() (host, sandbox *os.File, err error) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("socketpair: %w", err)
	}
	return os.NewFile(uintptr(fds[0]), "netproxy-host"), os.NewFile(uintptr(fds[1]), "netproxy-sandbox"), nil
}

// Receive reads messages from sock, the host end of the socketpair, until the
// peer closes it or ctx ends. Each message must carry exactly one descriptor,
// which must be a TCP-like socket (AF_INET or AF_INET6, SOCK_STREAM, not
// listening); it is wrapped as a net.Conn and passed to serve in its own
// goroutine, at most maxInFlight at a time. Anything else (no descriptor,
// several, a pipe, a unix socket, a datagram socket, too many in flight) is
// closed and logged, and the loop goes on. A message that overflows
// maxFdsPerMsg (MSG_CTRUNC) or any read error other than a close ends the loop
// with an error: failing closed costs the command only its own network.
// Received descriptors are close-on-exec (Go reads with MSG_CMSG_CLOEXEC).
//
// Receive takes ownership of sock and closes it. It returns nil when the peer
// closed or ctx ended, after every serve call has returned; serve must return
// when ctx ends (Server.Serve does).
func Receive(ctx context.Context, sock *os.File, serve ServeFunc) error {
	c, err := net.FileConn(sock)
	sock.Close()
	if err != nil {
		return fmt.Errorf("netproxy receive: %w", err)
	}
	uc, ok := c.(*net.UnixConn)
	if !ok {
		c.Close()
		return fmt.Errorf("netproxy receive: socket is %T, not a unix socket", c)
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { // order matters: unblock the read, end the tunnels, wait for them
		uc.Close()
		cancel()
		wg.Wait()
	}()
	defer context.AfterFunc(ctx, func() { uc.Close() })()

	slots := make(chan struct{}, maxInFlight)
	buf := make([]byte, 1) // the payload is one byte; extra bytes are read as empty messages
	oob := make([]byte, syscall.CmsgSpace(4*maxFdsPerMsg))
	for {
		_, oobn, flags, _, err := uc.ReadMsgUnix(buf, oob)
		fds := parseFds(oob[:oobn]) // before the error check: they are ours to close
		if err != nil {
			closeFds(fds)
			if ctx.Err() != nil || errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return fmt.Errorf("netproxy receive: %w", err)
		}
		if flags&syscall.MSG_CTRUNC != 0 {
			closeFds(fds)
			return errors.New("netproxy receive: control message truncated (too many descriptors)")
		}
		if len(fds) != 1 {
			closeFds(fds)
			if len(fds) > 0 { // a bare payload byte is not worth a log line
				slog.Warn("net.fd rejected", "reason", fmt.Sprintf("message carried %d descriptors, want 1", len(fds)))
			}
			continue
		}
		conn, err := adopt(fds[0])
		if err != nil {
			slog.Warn("net.fd rejected", "reason", err.Error())
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			conn.Close()
			slog.Warn("net.fd rejected", "reason", "too many connections in flight")
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			defer conn.Close()
			serve(ctx, conn)
		}()
	}
}

// parseFds extracts every descriptor from the control data. The kernel builds
// these messages, so a parse error cannot happen; it would only lose fds.
func parseFds(oob []byte) []int {
	msgs, _ := syscall.ParseSocketControlMessage(oob)
	var fds []int
	for i := range msgs {
		if f, err := syscall.ParseUnixRights(&msgs[i]); err == nil {
			fds = append(fds, f...)
		}
	}
	return fds
}

func closeFds(fds []int) {
	for _, fd := range fds {
		syscall.Close(fd)
	}
}

// adopt validates a received descriptor and turns it into a net.Conn. On any
// failure the descriptor is closed.
func adopt(fd int) (net.Conn, error) {
	if err := checkSocket(fd); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "netproxy-conn") // owns fd; FileConn dups it
	defer f.Close()
	conn, err := net.FileConn(f)
	if err != nil {
		return nil, fmt.Errorf("wrapping descriptor: %w", err)
	}
	return conn, nil
}

func checkSocket(fd int) error {
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return fmt.Errorf("fstat: %w", err)
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFSOCK {
		return errors.New("descriptor is not a socket")
	}
	opt := func(name int) int {
		v, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, name)
		if err != nil {
			return -1
		}
		return v
	}
	if d := opt(syscall.SO_DOMAIN); d != syscall.AF_INET && d != syscall.AF_INET6 {
		return fmt.Errorf("socket domain %d is not inet or inet6", d)
	}
	if t := opt(syscall.SO_TYPE); t != syscall.SOCK_STREAM {
		return fmt.Errorf("socket type %d is not a stream", t)
	}
	if opt(syscall.SO_ACCEPTCONN) != 0 {
		return errors.New("socket is listening")
	}
	return nil
}

// Relay runs the sandbox half: it listens on addr, which must be a loopback IP
// literal with a port (RelayAddr), and for every accepted connection sends the
// connection's descriptor over fd, the inherited socketpair end, and closes its
// own copy. It takes ownership of fd. It returns nil when the host closes the
// socketpair or ctx ends, and an error when the listener or the send fails;
// in every case the listener is closed, so the command has no network.
//
// It creates no unix socket (it uses the inherited one) and so runs under the
// D-058 seccomp filter. See the notes in transport.go on why it never reads
// the bytes.
func Relay(ctx context.Context, fd int, addr string) error {
	ap, err := netip.ParseAddrPort(addr)
	if err != nil || !ap.Addr().IsLoopback() {
		return fmt.Errorf("netproxy relay: %q is not a loopback IP literal with a port", addr)
	}
	l, err := net.Listen("tcp", ap.String())
	if err != nil {
		return fmt.Errorf("netproxy relay: %w", err)
	}
	return RelayListener(ctx, fd, l)
}

// RelayListener is Relay with the listener already open, so a caller can know
// the port is bound before it starts the command. l must listen on a loopback
// TCP address. It takes ownership of fd and l and closes both on every return.
func RelayListener(ctx context.Context, fd int, l net.Listener) error {
	if ta, ok := l.Addr().(*net.TCPAddr); !ok || !ta.IP.IsLoopback() {
		l.Close()
		return fmt.Errorf("netproxy relay: listener %v is not a loopback TCP address", l.Addr())
	}
	f := os.NewFile(uintptr(fd), "netproxy-sandbox")
	if f == nil {
		l.Close()
		return fmt.Errorf("netproxy relay: bad descriptor %d", fd)
	}
	c, err := net.FileConn(f)
	f.Close()
	if err != nil {
		l.Close()
		return fmt.Errorf("netproxy relay: descriptor %d is not a socket: %w", fd, err)
	}
	uc, ok := c.(*net.UnixConn)
	if !ok {
		c.Close()
		l.Close()
		return fmt.Errorf("netproxy relay: descriptor %d is %T, not a unix socket", fd, c)
	}
	return relay(ctx, l, uc)
}

// relay is Relay with the listener and socket already open; it closes both.
func relay(ctx context.Context, l net.Listener, uc *net.UnixConn) error {
	var peerGone atomic.Bool
	closeAll := func() { l.Close(); uc.Close() }
	defer closeAll()
	defer context.AfterFunc(ctx, closeAll)()
	// The host never writes; a read that returns means it closed the pair (or
	// we did, on return, which ends this goroutine).
	done := make(chan struct{})
	defer func() { uc.Close(); <-done }()
	go func() {
		defer close(done)
		b := make([]byte, 1)
		for {
			if _, _, _, _, err := uc.ReadMsgUnix(b, nil); err != nil {
				peerGone.Store(true)
				l.Close()
				return
			}
		}
	}()
	for {
		conn, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil || peerGone.Load() {
				return nil
			}
			return fmt.Errorf("netproxy relay: accept: %w", err)
		}
		err = sendFd(uc, conn.(*net.TCPConn))
		conn.Close()
		if err != nil {
			if ctx.Err() != nil || peerGone.Load() {
				return nil
			}
			return fmt.Errorf("netproxy relay: send descriptor: %w", err)
		}
	}
}

// sendFd sends conn's descriptor (not a dup) in one message with a one-byte payload.
func sendFd(uc *net.UnixConn, conn *net.TCPConn) error {
	rc, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var werr error
	if err := rc.Control(func(fd uintptr) {
		_, _, werr = uc.WriteMsgUnix([]byte{0}, syscall.UnixRights(int(fd)), nil)
	}); err != nil {
		return err
	}
	return werr
}

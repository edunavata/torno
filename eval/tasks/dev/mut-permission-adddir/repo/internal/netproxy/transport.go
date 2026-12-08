package netproxy

// Transport: how an accepted sandbox connection reaches the host (D-061).
//
// The sandbox has its own network namespace with only a loopback interface and
// a seccomp filter that denies creating unix sockets (D-058). torno creates one
// anonymous socketpair per command and keeps one end; the other is inherited by
// the relay, a hidden re-exec of torno inside the sandbox. The relay listens on
// 127.0.0.1:3128, and for every accepted TCP connection it sends the connection's
// file descriptor to the host with SCM_RIGHTS and closes its own copy. The host
// (Receive) validates each descriptor and hands the connection to Server.Serve,
// which reads the CONNECT line, applies the policy, dials and pipes bytes.
//
// The relay never reads or writes a byte of the connection and never sees a
// destination: all policy lives on the host, where the command cannot reach it.
// The relay is therefore an untrusted conduit with the same uid, mounts and
// filter as the command. If the command kills, replaces or impersonates the
// relay, or writes to the inherited descriptor itself, it gains nothing: the
// host only accepts descriptors over that one socketpair, treats each as
// hostile (a stream socket of the INET or INET6 family that is not listening,
// otherwise closed), and a descriptor can only be a socket living in the
// sandbox's own network namespace, which has no route out. Without a relay the
// command simply has no network.

import (
	"context"
	"errors"
	"net"
)

const (
	// RelayAddr is where the relay listens inside the sandbox, and what the
	// proxy variables of the command point at.
	RelayAddr = "127.0.0.1:3128"

	// maxFdsPerMsg is how many descriptors one message may carry before the
	// kernel truncates it (MSG_CTRUNC). A legitimate relay sends exactly one.
	maxFdsPerMsg = 4
	// maxInFlight is how many received connections may be in the hands of the
	// callback at once. It is above maxTunnels so that Server answers the
	// excess with 503; beyond this the descriptor is closed without a reply.
	maxInFlight = 2 * maxTunnels
)

// ServeFunc handles one connection received from the sandbox; it owns the
// connection and returns when it is done. Server.Serve fits.
type ServeFunc func(ctx context.Context, conn net.Conn)

var _ ServeFunc = (*Server)(nil).Serve

// errUnsupported is returned on platforms without the transport.
var errUnsupported = errors.New("netproxy: the fd transport needs Linux")

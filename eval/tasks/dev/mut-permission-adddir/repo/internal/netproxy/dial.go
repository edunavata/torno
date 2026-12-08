package netproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"syscall"
	"time"
)

// Decision codes, stable strings for logs (session log field "reason").
const (
	CodeNotAllowed = "not_allowed" // host:port is not in the allowlist
	CodeBadAddress = "bad_address" // resolves or dials to a denied address class
	CodeBadPort    = "bad_port"    // port missing from range 1-65535
	CodeBadRequest = "bad_request" // the CONNECT target is malformed
)

// dialTimeout bounds one connection attempt to one address.
const dialTimeout = 15 * time.Second

// Decision is the outcome of a policy check for one CONNECT target.
type Decision struct {
	Allowed bool
	Host    string // normalised; empty when the target did not parse
	Port    int
	Code    string // one of the Code constants when !Allowed, else ""
	// Reason is one line safe for a log record and for the model-facing denial
	// note: it names at most host:port and an address class, never a URL, a
	// credential or a resolved address.
	Reason string
	// Addr is the offending resolved address for CodeBadAddress. For the log
	// only: keep it out of anything the model sees.
	Addr netip.Addr
}

// Resolver is the part of *net.Resolver the Dialer uses.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Dialer is the host side of the proxy: it enforces Allow and the address
// classes, then connects. Use NewDialer; the fields may be set before first use.
type Dialer struct {
	Allow    Allow
	Resolver Resolver // nil means net.DefaultResolver

	ifaceAddrs func() ([]net.Addr, error) // net.InterfaceAddrs; replaced in tests
	rewrite    func(addr string) string   // test hook: change the dial address
}

// NewDialer returns a Dialer for allow using the system resolver.
func NewDialer(allow Allow) *Dialer {
	return &Dialer{Allow: allow, ifaceAddrs: net.InterfaceAddrs}
}

// class returns why a may not be dialed, or "". Interface addresses are read
// on every call so VPN and bridge changes are seen; if they cannot be read the
// answer is "deny" (fail closed).
func (d *Dialer) class(a netip.Addr) string {
	if c := deniedClass(a); c != "" {
		return c
	}
	f := d.ifaceAddrs
	if f == nil {
		f = net.InterfaceAddrs
	}
	own, err := ownAddrs(f)
	if err != nil {
		return "host interface (list unavailable)"
	}
	if slices.Contains(own, a.Unmap().WithZone("")) {
		return "host interface"
	}
	return ""
}

// deniedDial is returned by the net.Dialer Control hook.
type deniedDial struct {
	class string
	addr  netip.Addr
}

func (e *deniedDial) Error() string { return "egress to " + e.class + " address refused" }

// Dial checks authority ("host:port" from a CONNECT line) against the
// allowlist and the address classes, then connects.
//
// It returns a non-nil conn only when Decision.Allowed. A denial is a
// Decision with a nil error; the error is for operational failures (lookup
// failed, nothing answered), where Decision.Allowed is still true.
//
// The host name is resolved once. If any answer is in a denied class the whole
// host is denied (a mixed answer is how DNS rebinding starts). An IP literal
// that is itself in the allowlist skips the class check: it is the only way to
// reach a loopback, private or own address. A name that merely resolves to an
// allowed literal gets no such pass. The address finally dialed is checked
// again in the net.Dialer Control hook, so a swap between check and connect
// cannot reach a denied address.
func (d *Dialer) Dial(ctx context.Context, authority string) (net.Conn, Decision, error) {
	t, err := parseHostPort(authority, 0, false)
	if err != nil {
		if errors.Is(err, errBadPort) {
			return nil, deny(hostPort{}, CodeBadPort, "invalid port in CONNECT target"), nil
		}
		return nil, deny(hostPort{}, CodeBadRequest, "malformed CONNECT target"), nil
	}
	name := t.String()
	if !d.Allow.matches(t) {
		return nil, deny(t, CodeNotAllowed, name+" is not in network_allow"), nil
	}
	ok := Decision{Allowed: true, Host: t.hostName(), Port: t.port}

	var addrs []netip.Addr
	literal := t.ip // zero unless the target is an allowed IP literal
	if literal.IsValid() {
		addrs = []netip.Addr{literal}
	} else {
		var r Resolver = net.DefaultResolver
		if d.Resolver != nil {
			r = d.Resolver
		}
		addrs, err = r.LookupNetIP(ctx, "ip", t.host)
		if err != nil {
			return nil, ok, fmt.Errorf("resolve %s: %w", t.host, err)
		}
		if len(addrs) == 0 {
			return nil, ok, fmt.Errorf("resolve %s: no addresses", t.host)
		}
		for i, a := range addrs {
			addrs[i] = a.Unmap().WithZone("")
			if c := d.class(addrs[i]); c != "" {
				dec := deny(t, CodeBadAddress, name+" resolves to a "+c+" address, which is not allowed")
				dec.Addr = addrs[i]
				return nil, dec, nil
			}
		}
	}

	nd := net.Dialer{Timeout: dialTimeout, ControlContext: func(_ context.Context, _, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return &deniedDial{class: "unparsable"}
		}
		a := ap.Addr().Unmap().WithZone("")
		if a == literal { // allowed literal; zero literal never equals a real address
			return nil
		}
		if c := d.class(a); c != "" {
			return &deniedDial{class: c, addr: a}
		}
		return nil
	}}

	var lastErr error
	for _, a := range addrs {
		addr := net.JoinHostPort(a.String(), strconv.Itoa(t.port))
		if d.rewrite != nil {
			addr = d.rewrite(addr)
		}
		conn, err := nd.DialContext(ctx, "tcp", addr)
		if err == nil {
			return conn, ok, nil
		}
		var dd *deniedDial
		if errors.As(err, &dd) {
			dec := deny(t, CodeBadAddress, name+" connects to a "+dd.class+" address, which is not allowed")
			dec.Addr = dd.addr
			return nil, dec, nil
		}
		if ctx.Err() != nil {
			return nil, ok, fmt.Errorf("dial %s: %w", name, ctx.Err())
		}
		lastErr = err
	}
	return nil, ok, fmt.Errorf("dial %s: %w", name, lastErr)
}

func (h hostPort) hostName() string {
	if h.ip.IsValid() {
		return h.ip.String()
	}
	return h.host
}

func deny(t hostPort, code, reason string) Decision {
	return Decision{Host: t.hostName(), Port: t.port, Code: code, Reason: reason}
}

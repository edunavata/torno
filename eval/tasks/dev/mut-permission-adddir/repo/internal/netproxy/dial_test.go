package netproxy

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"
)

type fakeResolver map[string][]string

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	v, ok := f[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	var out []netip.Addr
	for _, s := range v {
		out = append(out, netip.MustParseAddr(s))
	}
	return out, nil
}

func fakeIfaces(cidrs ...string) func() ([]net.Addr, error) {
	return func() ([]net.Addr, error) {
		var out []net.Addr
		for _, c := range cidrs {
			ip, n, err := net.ParseCIDR(c)
			if err != nil {
				return nil, err
			}
			n.IP = ip
			out = append(out, n)
		}
		return out, nil
	}
}

func newTestDialer(t *testing.T, entries []string, res fakeResolver) *Dialer {
	t.Helper()
	allow, err := ParseAllow(entries)
	if err != nil {
		t.Fatal(err)
	}
	return &Dialer{Allow: allow, Resolver: res, ifaceAddrs: fakeIfaces("203.0.113.50/24", "2001:db8:ffff::50/64")}
}

// listen returns a loopback listener that accepts and closes connections.
func listen(t *testing.T) (port int) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback: %v", err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

func TestDeniedClass(t *testing.T) {
	tests := []struct {
		addr string
		want string
	}{
		{"127.0.0.1", "loopback"},
		{"127.8.9.10", "loopback"},
		{"::1", "loopback"},
		{"::ffff:127.0.0.1", "loopback"},
		{"169.254.169.254", "link-local"},
		{"169.254.0.1", "link-local"},
		{"fe80::1", "link-local"},
		{"febf::1", "link-local"},
		{"::ffff:169.254.169.254", "link-local"},
		{"224.0.0.1", "link-local"}, // 224.0.0.0/24
		{"224.1.0.1", "multicast"},
		{"239.255.255.250", "multicast"},
		{"ff02::1", "link-local"}, // link-local multicast
		{"ff0e::1", "multicast"},
		{"::ffff:224.1.0.1", "multicast"},
		{"0.0.0.0", "unspecified"},
		{"0.1.2.3", "unspecified"},
		{"::", "unspecified"},
		{"::ffff:0.0.0.0", "unspecified"},
		{"10.0.0.1", "private"},
		{"172.16.0.1", "private"},
		{"172.31.255.255", "private"},
		{"192.168.1.1", "private"},
		{"::ffff:10.0.0.1", "private"},
		{"::ffff:192.168.1.1", "private"},
		{"fc00::1", "private"},
		{"fd12:3456::1", "private"},
		{"100.64.0.1", "carrier-grade NAT"},
		{"100.127.255.255", "carrier-grade NAT"},
		{"::ffff:100.64.0.1", "carrier-grade NAT"},
		{"255.255.255.255", "reserved"},
		{"240.0.0.1", "reserved"},
		{"64:ff9b::a00:1", "translated"}, // NAT64 of 10.0.0.1
		{"64:ff9b::5db8:d822", "translated"},
		{"64:ff9b:1::1", "translated"},
		{"2002:c0a8:101::1", "translated"}, // 6to4 of 192.168.1.1
		{"2001:0:4136:e378::1", "translated"},
		{"::a00:1", "translated"}, // IPv4-compatible ::10.0.0.1
		{"::7f00:1", "translated"},
		// Public: not denied.
		{"2001:db8::1", ""},
		{"2003::1", ""},
		{"93.184.216.34", ""},
		{"172.32.0.1", ""},
		{"100.63.255.255", ""},
		{"100.128.0.1", ""},
		{"2606:2800:220:1::1", ""},
		{"::ffff:93.184.216.34", ""},
	}
	for _, tc := range tests {
		if got := deniedClass(netip.MustParseAddr(tc.addr)); got != tc.want {
			t.Errorf("deniedClass(%s) = %q, want %q", tc.addr, got, tc.want)
		}
	}
}

func TestDialDeniesBeforeConnecting(t *testing.T) {
	res := fakeResolver{
		"loop.test":    {"127.0.0.1"},
		"meta.test":    {"169.254.169.254"},
		"lan.test":     {"192.168.1.10"},
		"cgnat.test":   {"100.64.1.1"},
		"ula.test":     {"fd00::5"},
		"mapped.test":  {"::ffff:127.0.0.1"},
		"mapped2.test": {"::ffff:10.0.0.9"},
		"multi.test":   {"93.184.216.34", "127.0.0.1"}, // one bad answer denies the host
		"own4.test":    {"203.0.113.50"},
		"own6.test":    {"2001:db8:ffff::50"},
		"ownmap.test":  {"::ffff:203.0.113.50"},
		"zero.test":    {"0.0.0.0"},
	}
	d := newTestDialer(t, []string{"loop.test", "meta.test", "lan.test", "cgnat.test", "ula.test", "mapped.test", "mapped2.test", "multi.test", "own4.test", "own6.test", "ownmap.test", "zero.test"}, res)
	for host := range res {
		conn, dec, err := d.Dial(context.Background(), host+":443")
		if conn != nil {
			conn.Close()
			t.Errorf("%s: dial succeeded", host)
			continue
		}
		if err != nil || dec.Allowed || dec.Code != CodeBadAddress || !dec.Addr.IsValid() {
			t.Errorf("%s: got %+v, %v; want bad_address denial with Addr", host, dec, err)
		}
		if !strings.Contains(dec.Reason, host+":443") || strings.Contains(dec.Reason, dec.Addr.String()) {
			t.Errorf("%s: reason %q must name host:port and not the address", host, dec.Reason)
		}
	}
}

func TestDialDecisions(t *testing.T) {
	d := newTestDialer(t, []string{"ok.test"}, fakeResolver{"ok.test": {"93.184.216.34"}})
	tests := []struct {
		target string
		code   string
		reason string
	}{
		{"other.test:443", CodeNotAllowed, "other.test:443 is not in network_allow"},
		{"ok.test:80", CodeNotAllowed, "ok.test:80 is not in network_allow"},
		{"ok.test", CodeBadRequest, "malformed"},
		{"https://ok.test:443", CodeBadRequest, "malformed"},
		{"user:pw@ok.test:443", CodeBadRequest, "malformed"},
		{"ok.test:99999", CodeBadPort, "invalid port"},
		{"ok.test:0", CodeBadPort, "invalid port"},
		{"127.0.0.1:80", CodeNotAllowed, "127.0.0.1:80 is not in network_allow"},
		{"[::1]:80", CodeNotAllowed, "[::1]:80 is not in network_allow"},
	}
	for _, tc := range tests {
		conn, dec, err := d.Dial(context.Background(), tc.target)
		if conn != nil {
			conn.Close()
		}
		if conn != nil || err != nil || dec.Allowed || dec.Code != tc.code || !strings.Contains(dec.Reason, tc.reason) {
			t.Errorf("Dial(%q) = %+v, %v; want code %s reason %q", tc.target, dec, err, tc.code, tc.reason)
		}
	}
}

func TestDialResolveError(t *testing.T) {
	d := newTestDialer(t, []string{"gone.test", "empty.test"}, fakeResolver{"empty.test": {}})
	for _, host := range []string{"gone.test", "empty.test"} {
		conn, dec, err := d.Dial(context.Background(), host+":443")
		if conn != nil || err == nil || !dec.Allowed {
			t.Errorf("%s: got conn=%v dec=%+v err=%v; want allowed decision and an error", host, conn, dec, err)
		}
	}
}

func TestDialAllowedLiteralOverridesClasses(t *testing.T) {
	port := listen(t)
	p := strconv.Itoa(port)
	// The exact loopback literal is allowed: the only way past the class check.
	d := newTestDialer(t, []string{"127.0.0.1:" + p, "alias.test:" + p}, fakeResolver{"alias.test": {"127.0.0.1"}})

	conn, dec, err := d.Dial(context.Background(), "127.0.0.1:"+p)
	if err != nil || !dec.Allowed || conn == nil {
		t.Fatalf("allowed literal: got %+v, %v", dec, err)
	}
	conn.Close()

	// A name that resolves to the allowed literal gets no pass.
	conn, dec, err = d.Dial(context.Background(), "alias.test:"+p)
	if conn != nil || err != nil || dec.Allowed || dec.Code != CodeBadAddress {
		t.Errorf("name resolving to allowed literal: got %+v, %v; want bad_address", dec, err)
	}

	// A different loopback address, or a different port, is not covered.
	for _, target := range []string{"127.0.0.2:" + p, "127.0.0.1:" + strconv.Itoa(port+1)} {
		conn, dec, _ = d.Dial(context.Background(), target)
		if conn != nil || dec.Allowed || dec.Code != CodeNotAllowed {
			t.Errorf("Dial(%s) = %+v; want not_allowed", target, dec)
		}
	}
}

func TestDialMappedLiteralOverride(t *testing.T) {
	port := listen(t)
	p := strconv.Itoa(port)
	// [::ffff:127.0.0.1] in the list and in the target is the IPv4 address.
	d := newTestDialer(t, []string{"[::ffff:127.0.0.1]:" + p}, nil)
	conn, dec, err := d.Dial(context.Background(), "127.0.0.1:"+p)
	if err != nil || !dec.Allowed || conn == nil {
		t.Fatalf("got %+v, %v", dec, err)
	}
	conn.Close()
}

// A public answer at check time, then the connection lands on a denied
// address (rebinding, a redirecting stack): the Control hook refuses it.
func TestDialRebindingRefusedAtConnect(t *testing.T) {
	port := listen(t)
	p := strconv.Itoa(port)
	d := newTestDialer(t, []string{"rebind.test:" + p}, fakeResolver{"rebind.test": {"93.184.216.34"}})
	d.rewrite = func(string) string { return "127.0.0.1:" + p }

	conn, dec, err := d.Dial(context.Background(), "rebind.test:"+p)
	if conn != nil {
		conn.Close()
		t.Fatal("connected to a loopback address")
	}
	if err != nil || dec.Allowed || dec.Code != CodeBadAddress || dec.Addr != netip.MustParseAddr("127.0.0.1") {
		t.Errorf("got %+v, %v; want bad_address with Addr 127.0.0.1", dec, err)
	}
	if !strings.Contains(dec.Reason, "rebind.test:"+p) || !strings.Contains(dec.Reason, "loopback") {
		t.Errorf("reason %q", dec.Reason)
	}
}

// The interface list is read on every check, so an interface that appears
// between two decisions (VPN, docker bridge) is seen by the next one.
func TestClassRefreshesInterfaces(t *testing.T) {
	list := fakeIfaces("203.0.113.50/24")
	d := &Dialer{ifaceAddrs: func() ([]net.Addr, error) { return list() }}
	a := netip.MustParseAddr("198.51.100.9")
	if c := d.class(a); c != "" {
		t.Fatalf("before: class = %q", c)
	}
	list = fakeIfaces("198.51.100.9/24")
	if c := d.class(a); c != "host interface" {
		t.Errorf("after: class = %q, want host interface", c)
	}
}

func TestClassHostInterfaces(t *testing.T) {
	d := &Dialer{ifaceAddrs: fakeIfaces("198.51.100.9/24", "2001:db8:1::9/64", "fe80::9/64")}
	tests := []struct {
		addr string
		want string
	}{
		{"198.51.100.9", "host interface"},
		{"::ffff:198.51.100.9", "host interface"},
		{"2001:db8:1::9", "host interface"},
		{"198.51.100.10", ""}, // same subnet, not the host
		{"2001:db8:1::a", ""},
	}
	for _, tc := range tests {
		if got := d.class(netip.MustParseAddr(tc.addr)); got != tc.want {
			t.Errorf("class(%s) = %q, want %q", tc.addr, got, tc.want)
		}
	}

	// Unreadable interface list fails closed.
	d.ifaceAddrs = func() ([]net.Addr, error) { return nil, errors.New("netlink: boom") }
	if got := d.class(netip.MustParseAddr("93.184.216.34")); got == "" {
		t.Error("class with unreadable interfaces = allowed; want denied")
	}

	// The real list parses and contains the loopback address (deny by class).
	if addrs, err := ownAddrs(net.InterfaceAddrs); err != nil {
		t.Logf("InterfaceAddrs unavailable: %v", err)
	} else {
		for _, a := range addrs {
			if !a.IsValid() || a.Is4In6() {
				t.Errorf("ownAddrs returned %v; want valid unmapped addresses", a)
			}
		}
	}
}

func TestDialContextCancel(t *testing.T) {
	d := newTestDialer(t, []string{"slow.test"}, fakeResolver{"slow.test": {"93.184.216.34"}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	conn, dec, err := d.Dial(ctx, "slow.test:443")
	if conn != nil {
		conn.Close()
	}
	if err == nil || !dec.Allowed || time.Since(start) > 5*time.Second {
		t.Errorf("got %+v, %v after %v; want a prompt error", dec, err, time.Since(start))
	}
}

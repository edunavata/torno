package netproxy

import (
	"net"
	"net/netip"
	"slices"
)

var (
	cgnat    = netip.MustParsePrefix("100.64.0.0/10")
	thisNet  = netip.MustParsePrefix("0.0.0.0/8")
	reserved = netip.MustParsePrefix("240.0.0.0/4") // includes 255.255.255.255

	// IPv6 forms that carry or translate to an IPv4 address. They are denied as
	// a class, never unwrapped: a host with NAT64 or a 6to4 relay could reach a
	// private IPv4 through them.
	translated = []netip.Prefix{
		netip.MustParsePrefix("64:ff9b::/96"),   // NAT64
		netip.MustParsePrefix("64:ff9b:1::/48"), // local-use NAT64
		netip.MustParsePrefix("2002::/16"),      // 6to4
		netip.MustParsePrefix("2001::/32"),      // Teredo
		netip.MustParsePrefix("::/96"),          // IPv4-compatible (:: and ::1 are caught earlier)
	}
)

// deniedClass names the address class a is refused for, or "" when a is an
// ordinary public address. IPv4-mapped IPv6 forms are judged as their IPv4
// address. It does not know the host's own interface addresses (see ownAddrs).
func deniedClass(a netip.Addr) string {
	a = a.Unmap()
	switch {
	case a.IsLoopback():
		return "loopback"
	case a.IsLinkLocalUnicast(), a.IsLinkLocalMulticast(), a.IsInterfaceLocalMulticast():
		return "link-local"
	case a.IsMulticast():
		return "multicast"
	case a.IsUnspecified(), thisNet.Contains(a):
		return "unspecified"
	case slices.ContainsFunc(translated, func(p netip.Prefix) bool { return p.Contains(a) }):
		return "translated"
	case a.IsPrivate(): // RFC 1918 and fc00::/7
		return "private"
	case cgnat.Contains(a):
		return "carrier-grade NAT"
	case reserved.Contains(a):
		return "reserved"
	}
	return ""
}

// ownAddrs returns the addresses of the host's interfaces, unmapped. The
// Dialer reads them on every decision and every dial (not once at start):
// VPNs, docker bridges and DHCP renewals change them while torno runs.
func ownAddrs(f func() ([]net.Addr, error)) ([]netip.Addr, error) {
	addrs, err := f()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if x, ok := netip.AddrFromSlice(ip); ok {
			out = append(out, x.Unmap().WithZone(""))
		}
	}
	return out, nil
}

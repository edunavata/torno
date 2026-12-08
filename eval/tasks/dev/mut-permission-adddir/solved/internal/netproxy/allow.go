// Package netproxy is the policy layer of torno's egress proxy: which
// destinations a sandboxed command may reach, and a dialer that enforces it.
// It has no server and no transport; those live elsewhere.
package netproxy

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// DefaultPort is the port an allowlist entry gets when it names none.
const DefaultPort = 443

// errBadPort marks a port that is not a number in 1..65535.
var errBadPort = errors.New("invalid port")

// hostPort is a parsed host:port. Exactly one of ip and host is set. For an
// allowlist entry with wildcard set, host is the suffix without the "*.".
type hostPort struct {
	host     string
	ip       netip.Addr // unmapped, no zone
	port     int
	wildcard bool
}

func (h hostPort) String() string {
	name := h.host
	if h.ip.IsValid() {
		name = h.ip.String()
		if h.ip.Is6() {
			name = "[" + name + "]"
		}
	}
	if h.wildcard {
		name = "*." + name
	}
	return name + ":" + strconv.Itoa(h.port)
}

// Allow is the set of destinations a command may reach. The zero value allows
// nothing. Build it with ParseAllow.
type Allow struct {
	rules []hostPort
	and   []Allow // every one of these must also allow (see And)
}

// And returns an Allow that allows a target only if both a and b allow it. It
// is a composition, not a merged list, so an allowed IP literal is honoured
// (and skips the address-class check) only when both sides list it. The zero
// Allow on either side makes the result allow nothing.
func (a Allow) And(b Allow) Allow {
	return Allow{rules: a.rules, and: append(slices.Clone(a.and), b)}
}

// ParseAllow parses allowlist entries. Accepted forms:
//
//	host              example.com            (port 443)
//	*.suffix          *.example.com          (port 443)
//	host:port         example.com:8443
//	IPv4 literal      203.0.113.7[:port]
//	IPv6 literal      [2001:db8::1][:port]   (brackets required)
//
// Hosts are lowercased and a trailing dot is dropped. A wildcard matches
// subdomains only: "*.example.com" matches "api.example.com" and
// "a.b.example.com" but not "example.com" itself (list both to allow both).
// A wildcard must cover a domain, so "*.com" is rejected. Internationalized
// names must be written in punycode ("xn--..."): the standard library cannot
// convert them. A bare "*", a scheme, a path, userinfo, an empty entry or a bad
// port is an error that names the entry.
func ParseAllow(entries []string) (Allow, error) {
	var a Allow
	for _, e := range entries {
		r, err := parseHostPort(strings.TrimSpace(e), DefaultPort, true)
		if err != nil {
			return Allow{}, fmt.Errorf("invalid network_allow entry %q: %w", e, err)
		}
		a.rules = append(a.rules, r)
	}
	return a, nil
}

// Allows reports whether the CONNECT authority "host:port" (port required,
// IPv6 in brackets) is in the allowlist. A malformed authority is not allowed.
// It does not resolve anything and says nothing about address classes: that
// is the Dialer's job.
func (a Allow) Allows(authority string) bool {
	t, err := parseHostPort(authority, 0, false)
	return err == nil && a.matches(t)
}

func (a Allow) matches(t hostPort) bool {
	for _, o := range a.and {
		if !o.matches(t) {
			return false
		}
	}
	for _, r := range a.rules {
		if r.port != t.port {
			continue
		}
		switch {
		case r.ip.IsValid():
			if r.ip == t.ip {
				return true
			}
		case t.ip.IsValid():
			// A name rule never matches an IP literal target.
		case r.wildcard:
			if strings.HasSuffix(t.host, "."+r.host) {
				return true
			}
		case r.host == t.host:
			return true
		}
	}
	return false
}

// parseHostPort parses "host[:port]". defPort 0 means the port is required.
// Wildcards are accepted only when allowWildcard is set (allowlist entries).
func parseHostPort(s string, defPort int, allowWildcard bool) (hostPort, error) {
	var r hostPort
	switch {
	case s == "":
		return r, errors.New("empty entry")
	case s == "*":
		return r, errors.New(`a bare "*" is not allowed; name the domains (e.g. "*.example.com")`)
	case strings.Contains(s, "://"):
		return r, errors.New("a scheme is not allowed; write only the host (e.g. example.com)")
	case strings.ContainsAny(s, "/?#"):
		return r, errors.New("a path is not allowed; write only the host (e.g. example.com)")
	case strings.Contains(s, "@"):
		return r, errors.New("userinfo is not allowed")
	case strings.ContainsAny(s, " \t\r\n%"):
		return r, errors.New("spaces and % are not allowed")
	}

	host, portStr, hasPort := s, "", false
	if strings.HasPrefix(s, "[") {
		end := strings.IndexByte(s, ']')
		if end < 0 {
			return r, errors.New(`missing "]" in IPv6 literal`)
		}
		host = s[1:end]
		rest := s[end+1:]
		switch {
		case rest == "":
		case strings.HasPrefix(rest, ":"):
			portStr, hasPort = rest[1:], true
		default:
			return r, errors.New(`unexpected text after "]"`)
		}
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Is6() || ip.Zone() != "" {
			return r, errors.New("not a valid IPv6 literal (zones are not allowed)")
		}
		r.ip = ip.Unmap()
	} else {
		switch strings.Count(s, ":") {
		case 0:
		case 1:
			host, portStr, _ = strings.Cut(s, ":")
			hasPort = true
		default:
			return r, errors.New("IPv6 literals must be in brackets (e.g. [2001:db8::1]:443)")
		}
		if ip, err := netip.ParseAddr(host); err == nil {
			r.ip = ip
		} else if err := r.setName(host, allowWildcard); err != nil {
			return r, err
		}
	}

	switch {
	case hasPort:
		p, err := strconv.Atoi(portStr)
		if err != nil || p < 1 || p > 65535 || portStr[0] == '+' || portStr[0] == '-' {
			return r, fmt.Errorf("%w %q (want 1-65535)", errBadPort, portStr)
		}
		r.port = p
	case defPort == 0:
		return r, errors.New("missing port")
	default:
		r.port = defPort
	}
	return r, nil
}

// setName normalises and validates a DNS name (or "*.suffix" wildcard).
func (r *hostPort) setName(host string, allowWildcard bool) error {
	for i := 0; i < len(host); i++ {
		if host[i] >= 0x80 {
			return errors.New("non-ASCII host; write internationalized names in punycode (xn--...)")
		}
	}
	host = strings.ToLower(host)
	if strings.HasPrefix(host, "*.") {
		if !allowWildcard {
			return errors.New("wildcards are not valid here")
		}
		r.wildcard = true
		host = host[2:]
	}
	host = strings.TrimSuffix(host, ".")
	if host == "" {
		return errors.New("empty host")
	}
	if len(host) > 253 {
		return errors.New("host is too long")
	}
	labels := strings.Split(host, ".")
	for _, l := range labels {
		if l == "" || len(l) > 63 {
			return errors.New("empty or too long label in host")
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return fmt.Errorf("invalid character %q in host", c)
			}
		}
	}
	// getaddrinfo reads "127.1", "2130706433" or "0x7f" as an IPv4 address,
	// so a name whose last label looks numeric is refused, not resolved.
	last := labels[len(labels)-1]
	if strings.HasPrefix(last, "0x") || strings.Trim(last, "0123456789") == "" {
		return errors.New("host looks like a malformed IP address; write a full IPv4 literal (a.b.c.d) or a domain name")
	}
	if r.wildcard && len(labels) < 2 {
		return errors.New(`a wildcard must cover a domain, not a top-level name (e.g. "*.example.com")`)
	}
	r.host = host
	return nil
}

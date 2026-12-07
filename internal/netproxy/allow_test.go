package netproxy

import (
	"strings"
	"testing"
)

func TestParseAllowValid(t *testing.T) {
	tests := []struct {
		entry string
		want  string // canonical host:port of the single rule
	}{
		{"example.com", "example.com:443"},
		{"Example.COM.", "example.com:443"},
		{"  example.com  ", "example.com:443"},
		{"example.com:8443", "example.com:8443"},
		{"*.example.com", "*.example.com:443"},
		{"*.Example.com.:8080", "*.example.com:8080"},
		{"localhost", "localhost:443"},
		{"my_host.example.com", "my_host.example.com:443"},
		{"xn--bcher-kva.example", "xn--bcher-kva.example:443"},
		{"203.0.113.7", "203.0.113.7:443"},
		{"203.0.113.7:8443", "203.0.113.7:8443"},
		{"[2001:db8::1]", "[2001:db8::1]:443"},
		{"[2001:DB8::1]:8443", "[2001:db8::1]:8443"},
		{"[::ffff:203.0.113.7]:443", "203.0.113.7:443"}, // mapped form is the IPv4 address
		{"[::1]", "[::1]:443"},
		{"127.0.0.1:3000", "127.0.0.1:3000"},
	}
	for _, tc := range tests {
		a, err := ParseAllow([]string{tc.entry})
		if err != nil {
			t.Errorf("ParseAllow(%q): %v", tc.entry, err)
			continue
		}
		if len(a.rules) != 1 || a.rules[0].String() != tc.want {
			t.Errorf("ParseAllow(%q) = %v, want %s", tc.entry, a.rules, tc.want)
		}
	}
	if a, err := ParseAllow(nil); err != nil || len(a.rules) != 0 {
		t.Errorf("ParseAllow(nil) = %v, %v; want empty, nil", a, err)
	}
}

func TestParseAllowInvalid(t *testing.T) {
	tests := []struct {
		entry string
		msg   string // substring of the error
	}{
		{"", "empty entry"},
		{"   ", "empty entry"},
		{"*", `bare "*"`},
		{"https://example.com", "scheme"},
		{"ftp://example.com:21", "scheme"},
		{"example.com/path", "path"},
		{"example.com?x=1", "path"},
		{"user@example.com", "userinfo"},
		{"exa mple.com", "spaces"},
		{"example.com%00", "spaces"},
		{"example.com:0", "invalid port"},
		{"example.com:65536", "invalid port"},
		{"example.com:-1", "invalid port"},
		{"example.com:+443", "invalid port"},
		{"example.com:http", "invalid port"},
		{"example.com:", "invalid port"},
		{"[2001:db8::1]:99999", "invalid port"},
		{"2001:db8::1", "brackets"},
		{"[2001:db8::1", `missing "]"`},
		{"[2001:db8::1]x", `after "]"`},
		{"[203.0.113.7]", "IPv6"},
		{"[fe80::1%eth0]", "spaces and %"},
		{"[]", "IPv6"},
		{"bücher.example", "punycode"},
		{"*.bücher.example", "punycode"},
		{"*.com", "top-level"},
		{"*.", "empty host"},
		{"*.*.example.com", "invalid character"},
		{"foo*.example.com", "invalid character"},
		{"a..example.com", "empty or too long label"},
		{".example.com", "empty or too long label"},
		{strings.Repeat("a", 64) + ".example.com", "empty or too long label"},
		{strings.Repeat("a.", 130) + "com", "too long"},
		{"127.1", "malformed IP"},
		{"2130706433", "malformed IP"},
		{"0x7f.0.0.1", "malformed IP"},
		{"0x7f", "malformed IP"},
		{"example.com:80:80", "brackets"},
	}
	for _, tc := range tests {
		_, err := ParseAllow([]string{"good.example.com", tc.entry})
		if err == nil {
			t.Errorf("ParseAllow(%q): want error", tc.entry)
			continue
		}
		if !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("ParseAllow(%q) = %q, want it to contain %q", tc.entry, err, tc.msg)
		}
		if !strings.Contains(err.Error(), "invalid network_allow entry") || !strings.Contains(err.Error(), `"`) {
			t.Errorf("ParseAllow(%q) error does not name the entry: %q", tc.entry, err)
		}
	}
}

func TestAllows(t *testing.T) {
	allow, err := ParseAllow([]string{
		"github.com",
		"*.githubusercontent.com",
		"registry.example:8443",
		"203.0.113.7",
		"[2001:db8::1]:8443",
		"10.1.2.3:3000",
	})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		target string
		want   bool
	}{
		{"github.com:443", true},
		{"GitHub.com:443", true},
		{"github.com.:443", true},
		{"github.com:80", false},
		{"api.github.com:443", false}, // exact entry does not cover subdomains
		{"raw.githubusercontent.com:443", true},
		{"a.b.githubusercontent.com:443", true},
		{"githubusercontent.com:443", false}, // wildcard never matches the bare suffix
		{"evilgithubusercontent.com:443", false},
		{"raw.githubusercontent.com.evil.test:443", false},
		{"raw.githubusercontent.com:80", false},
		{"registry.example:8443", true},
		{"registry.example:443", false},
		{"203.0.113.7:443", true},
		{"203.0.113.7:80", false},
		{"[::ffff:203.0.113.7]:443", true}, // mapped form is the same address
		{"[2001:db8::1]:8443", true},
		{"[2001:db8::1]:443", false},
		{"10.1.2.3:3000", true},
		{"10.1.2.4:3000", false},
		// Malformed targets never match.
		{"github.com", false}, // CONNECT needs a port
		{"*.githubusercontent.com:443", false},
		{"https://github.com:443", false},
		{"user@github.com:443", false},
		{"github.com:443/x", false},
		{"github.com:0", false},
		{"", false},
	}
	for _, tc := range tests {
		if got := allow.Allows(tc.target); got != tc.want {
			t.Errorf("Allows(%q) = %v, want %v", tc.target, got, tc.want)
		}
	}
	if (Allow{}).Allows("github.com:443") {
		t.Error("zero Allow must allow nothing")
	}
}

func TestAllowAnd(t *testing.T) {
	parse := func(e ...string) Allow {
		a, err := ParseAllow(e)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	user := parse("github.com", "*.example.com", "127.0.0.1:3000", "10.0.0.5")
	tests := []struct {
		name    string
		project Allow
		target  string
		want    bool
	}{
		{"both list host", parse("github.com"), "github.com:443", true},
		{"only user lists host", parse("other.test"), "github.com:443", false},
		{"only project lists host", parse("evil.test"), "evil.test:443", false},
		{"project narrows wildcard", parse("api.example.com"), "api.example.com:443", true},
		{"project narrows wildcard, other sub", parse("api.example.com"), "www.example.com:443", false},
		{"project wider than user", parse("github.com", "com.test"), "com.test:443", false},
		{"project port differs", parse("github.com:8443"), "github.com:443", false},
		{"literal in both", parse("127.0.0.1:3000"), "127.0.0.1:3000", true},
		{"literal only in user", parse("github.com"), "127.0.0.1:3000", false},
		{"literal only in project", parse("127.0.0.1:3000", "10.0.0.6"), "10.0.0.6:443", false},
		{"empty project allows nothing", Allow{}, "github.com:443", false},
	}
	for _, tc := range tests {
		both := user.And(tc.project)
		if got := both.Allows(tc.target); got != tc.want {
			t.Errorf("%s: user.And(project).Allows(%q) = %v, want %v", tc.name, tc.target, got, tc.want)
		}
		if got := tc.project.And(user).Allows(tc.target); got != tc.want {
			t.Errorf("%s: project.And(user).Allows(%q) = %v, want %v (not symmetric)", tc.name, tc.target, got, tc.want)
		}
	}
	if (Allow{}).And(user).Allows("github.com:443") || user.And(Allow{}).Allows("github.com:443") {
		t.Error("zero Allow on either side must allow nothing")
	}
	// And must not mutate its operands.
	base := parse("github.com")
	_ = base.And(parse("a.test"))
	_ = base.And(parse("b.test"))
	if !base.Allows("github.com:443") || len(base.and) != 0 {
		t.Error("And mutated its receiver")
	}
	chained := user.And(parse("github.com", "*.example.com")).And(parse("api.example.com"))
	if !chained.Allows("api.example.com:443") || chained.Allows("github.com:443") {
		t.Error("chained And must require all three")
	}
}

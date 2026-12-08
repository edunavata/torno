package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/config"
	"github.com/edunavata/torno/internal/netproxy"
	"github.com/edunavata/torno/internal/permission"
	"github.com/edunavata/torno/internal/shell"
	"github.com/edunavata/torno/internal/tool/builtin"
)

// TestMain lets the test binary stand in for torno inside the bash sandbox: the
// proxy mode re-executes the running binary as the hidden __relay subcommand.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "__relay" {
		os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// connectCmd opens CONNECT $T through the relay of the sandbox: it prints the
// status line and, on a 200, the body of a GET sent through the tunnel.
const connectCmd = `exec 5<>/dev/tcp/127.0.0.1/3128 || exit 7
printf 'CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n' "$T" "$T" >&5
read -r status <&5; echo "$status" | tr -d '\r'
case "$status" in *" 200 "*) ;; *) exit 0;; esac
while read -r l <&5; do l=${l%$'\r'}; [ -z "$l" ] && break; done
printf 'GET / HTTP/1.0\r\n\r\n' >&5
cat <&5 | tail -n1; echo`

// TestNetworkAllowEndToEnd runs the bash tool of a run through the real wiring:
// config file, pickShell, wireSandbox and the bwrap sandbox. A destination in
// network_allow is reachable in edit, anything else gets 403, and plan has no
// network at all.
func TestNetworkAllowEndToEnd(t *testing.T) {
	needBwrap(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok-from-host")) }))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())

	home := t.TempDir()
	setHome(t, home)
	writeTestFile(t, filepath.Join(home, ".config", "torno", "config.toml"),
		"network_allow = [\"127.0.0.1:"+port+"\"]\n")
	cwd := t.TempDir()
	cfg, err := config.Load(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.NetworkEnabled {
		t.Fatal("network_allow did not enable the network")
	}

	run := func(mode permission.Mode, target string) string {
		t.Helper()
		sh, err := pickShell(context.Background(), cfg, cwd, nil, shell.BwrapUsable)
		if err != nil {
			t.Fatal(err)
		}
		var egress *netproxy.Allow
		if cfg.NetworkEnabled {
			egress = &cfg.Network
		}
		sh, _, _ = wireSandbox(sh, mode, cwd, cfg.SandboxNetwork, egress)
		in, _ := json.Marshal(map[string]string{"command": "T=" + target + "\n" + connectCmd})
		res, err := builtin.NewBash(cwd, sh).Run(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		return res.Content
	}

	if out := run(permission.ModeEdit, "127.0.0.1:"+port); !strings.Contains(out, "HTTP/1.1 200") || !strings.Contains(out, "ok-from-host") {
		t.Errorf("edit, allowed destination: %q", out)
	}
	if out := run(permission.ModeEdit, "example.com:443"); !strings.Contains(out, "HTTP/1.1 403") {
		t.Errorf("edit, destination not in the list: %q", out)
	}
	if out := run(permission.ModePlan, "127.0.0.1:"+port); strings.Contains(out, "HTTP/1.1") {
		t.Errorf("plan reached the proxy: %q", out)
	}
}

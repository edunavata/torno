//go:build linux

package shell

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/netproxy"
)

var (
	tornoOnce sync.Once
	tornoBin  string
	tornoErr  error
)

// needProxyMode skips unless bwrap runs, and points selfExecutable at a real
// torno binary built once: the test binary does not know the __relay subcommand.
func needProxyMode(t *testing.T) {
	t.Helper()
	needBwrap(t)
	tornoOnce.Do(func() {
		dir, err := os.MkdirTemp("", "torno-proxy-test")
		if err != nil {
			tornoErr = err
			return
		}
		tornoBin = filepath.Join(dir, "torno")
		if out, err := exec.Command("go", "build", "-o", tornoBin, "../../cmd/torno").CombinedOutput(); err != nil {
			tornoErr = &buildError{err, out}
		}
	})
	if tornoErr != nil {
		t.Fatalf("build torno: %v", tornoErr)
	}
	old := selfExecutable
	selfExecutable = func() (string, error) { return tornoBin, nil }
	t.Cleanup(func() { selfExecutable = old })
}

type buildError struct {
	err error
	out []byte
}

func (e *buildError) Error() string { return e.err.Error() + ": " + string(e.out) }

// hostServer serves "ok-from-host" on the host's loopback and returns its port.
func hostServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok-from-host")) }))
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	return port
}

func proxyRun(t *testing.T, allow []string, command string) Result {
	t.Helper()
	a, err := netproxy.ParseAllow(allow)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	res, err := Bwrap{Root: root, Egress: &a}.Run(context.Background(), Cmd{Command: command, Dir: root, Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if res.TimedOut {
		t.Fatalf("timed out: %s", res.Output)
	}
	return res
}

// connectScript opens CONNECT $T through the relay: prints the status line and,
// on a 200, the last line of a GET sent through the tunnel.
const connectScript = `exec 5<>/dev/tcp/127.0.0.1/3128
printf 'CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n' "$T" "$T" >&5
read -r status <&5; echo "$status" | tr -d '\r'
case "$status" in *" 200 "*) ;; *) exit 0;; esac
while read -r l <&5; do l=${l%$'\r'}; [ -z "$l" ] && break; done
printf 'GET / HTTP/1.0\r\n\r\n' >&5
cat <&5 | tail -n1; echo`

func connect(target string) string { return "T=" + target + "\n" + connectScript }

// connectMany opens one CONNECT per target through the relay, reusing the same
// descriptor, and ignores the answers: the test only looks at the Result.
func connectMany(targets ...string) string {
	return "for T in " + strings.Join(targets, " ") + `; do
  exec 5<>/dev/tcp/127.0.0.1/3128
  printf 'CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n' "$T" "$T" >&5
  read -r status <&5
  exec 5<&-
done`
}

// proxyDenials keeps distinct refusals, ignores allowed events, caps the list
// and counts the rest; it is safe under concurrent events.
func TestProxyDenials(t *testing.T) {
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil))) // the events log by design
	refusal := func(host string, port int) netproxy.Event {
		return netproxy.Event{Host: host, Port: port, Reason: host + ":443 is not in network_allow"}
	}
	d := &proxyDenials{}
	d.event(netproxy.Event{Host: "example.com", Port: 443, Allowed: true, Status: 200})
	if got := d.entries(); got != nil {
		t.Fatalf("allowed event recorded: %q", got)
	}
	d.event(refusal("example.com", 443))
	d.event(refusal("example.com", 443))
	if got, want := d.entries(), []string{"example.com:443: example.com:443 is not in network_allow"}; !slices.Equal(got, want) {
		t.Fatalf("entries %q, want %q", got, want)
	}
	// Nine distinct refusals in all: five kept, four counted.
	for i := 0; i < 8; i++ {
		d.event(refusal(fmt.Sprintf("host%d.example", i), 443))
	}
	got := d.entries()
	if len(got) != proxyDeniedKept+1 || got[len(got)-1] != "+4 more" {
		t.Fatalf("entries %q, want %d entries ending in +4 more", got, proxyDeniedKept+1)
	}
	if !sort.StringsAreSorted(got[:proxyDeniedKept]) {
		t.Fatalf("entries not sorted: %q", got)
	}

	var wg sync.WaitGroup
	conc := &proxyDenials{}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				conc.event(refusal("example.com", 443))
			}
		}()
	}
	wg.Wait()
	if got := conc.entries(); len(got) != 1 {
		t.Fatalf("concurrent entries %q, want one", got)
	}
}

// A refusal logs net.deny at INFO: cmd/torno sends WARN and above to stderr, so
// at WARN a -p run would print the refusal even though the model already gets it
// in the bash result. A tunnel stays at DEBUG.
func TestLogProxyEventLevels(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	logProxyEvent(netproxy.Event{Host: "other.test", Port: 443, Status: http.StatusForbidden, Code: "not_allowed", Reason: "other.test:443 is not in network_allow"})
	logProxyEvent(netproxy.Event{Host: "example.com", Port: 443, Allowed: true, Status: http.StatusOK, Up: 1, Down: 2})

	got := buf.String()
	for _, want := range []string{"level=INFO msg=net.deny", "host=other.test", "port=443", "status=403", "code=not_allowed", "level=DEBUG msg=net.allow"} {
		if !strings.Contains(got, want) {
			t.Errorf("log %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "level=WARN") {
		t.Errorf("log %q has a WARN record", got)
	}
}

// A refused CONNECT reaches the caller in Result.ProxyDenied, so the model
// learns what its 403 meant: one entry per distinct destination, at most five
// with the rest counted, and nothing for an allowed target.
func TestBwrapProxyDeniedInResult(t *testing.T) {
	needProxyMode(t)
	port := hostServer(t)
	res := proxyRun(t, []string{"127.0.0.1:" + port}, connect("127.0.0.1:"+port))
	if len(res.ProxyDenied) != 0 {
		t.Fatalf("allowed target recorded %q", res.ProxyDenied)
	}

	// The same refusal twice is one entry; the entries come sorted.
	res = proxyRun(t, nil, connectMany("example.com:443", "example.com:443", "127.0.0.1:1"))
	want := []string{
		"127.0.0.1:1: 127.0.0.1:1 is not in network_allow",
		"example.com:443: example.com:443 is not in network_allow",
	}
	if !slices.Equal(res.ProxyDenied, want) {
		t.Fatalf("ProxyDenied %q, want %q", res.ProxyDenied, want)
	}

	// Over the cap: five entries and a count of the rest.
	var targets []string
	for i := 1; i <= proxyDeniedKept+2; i++ {
		targets = append(targets, fmt.Sprintf("127.0.0.1:%d", i))
	}
	res = proxyRun(t, nil, connectMany(targets...))
	if len(res.ProxyDenied) != proxyDeniedKept+1 {
		t.Fatalf("ProxyDenied %q, want %d entries", res.ProxyDenied, proxyDeniedKept+1)
	}
	if last := res.ProxyDenied[len(res.ProxyDenied)-1]; last != "+2 more" {
		t.Fatalf("last entry %q, want %q", last, "+2 more")
	}
	for _, e := range res.ProxyDenied[:proxyDeniedKept] {
		if !strings.Contains(e, "is not in network_allow") {
			t.Fatalf("entry %q", e)
		}
	}
}

func TestBwrapProxyReachesAllowedAndDeniesRest(t *testing.T) {
	needProxyMode(t)
	port := hostServer(t)
	allow := []string{"127.0.0.1:" + port}
	tests := []struct {
		name, target, want string
	}{
		{"allowed IP literal", "127.0.0.1:" + port, "HTTP/1.1 200"},
		{"allowed host, body through the tunnel", "127.0.0.1:" + port, "ok-from-host"},
		{"loopback, other port", "127.0.0.1:1", "HTTP/1.1 403"},
		{"metadata address", "169.254.169.254:80", "HTTP/1.1 403"},
		{"name not in the list", "example.com:443", "HTTP/1.1 403"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := proxyRun(t, allow, connect(tt.target))
			if !strings.Contains(res.Output, tt.want) {
				t.Fatalf("output %q, want it to contain %q", res.Output, tt.want)
			}
		})
	}
}

// The metadata address stays refused even when the list has no entry for it and
// even when a wildcard entry exists: it is not reachable by name or by literal.
func TestBwrapProxyMetadataRefusedWithOtherEntries(t *testing.T) {
	needProxyMode(t)
	res := proxyRun(t, []string{"*.example.com", "example.org"}, connect("169.254.169.254:80"))
	if !strings.Contains(res.Output, "HTTP/1.1 403") {
		t.Fatalf("output %q, want 403", res.Output)
	}
}

func TestBwrapProxyCurl(t *testing.T) {
	needProxyMode(t)
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl not installed")
	}
	port := hostServer(t)
	// -p: tunnel with CONNECT even for http://, the proxy is taken from the environment.
	res := proxyRun(t, []string{"127.0.0.1:" + port}, "curl -sS -p http://127.0.0.1:"+port+"/")
	if res.ExitCode != 0 || res.Output != "ok-from-host" {
		t.Fatalf("allowed: exit %d: %q", res.ExitCode, res.Output)
	}
	res = proxyRun(t, []string{"127.0.0.1:" + port}, "curl -sS -p http://127.0.0.1:1/")
	if res.ExitCode == 0 || !strings.Contains(res.Output, "403") {
		t.Fatalf("denied: exit %d: %q", res.ExitCode, res.Output)
	}
}

// A service on the host's loopback is not reachable without the proxy: the
// sandbox has its own network namespace.
func TestBwrapProxyHostLoopbackNotReachableDirectly(t *testing.T) {
	needProxyMode(t)
	port := hostServer(t)
	res := proxyRun(t, []string{"127.0.0.1:" + port}, "exec 3<>/dev/tcp/127.0.0.1/"+port)
	if res.ExitCode == 0 {
		t.Fatalf("connected to the host's loopback directly: %s", res.Output)
	}
	// And no interface but lo, so nothing else leads out.
	res = proxyRun(t, nil, "tail -n +3 /proc/net/dev | cut -d: -f1 | tr -d ' '")
	if strings.TrimSpace(res.Output) != "lo" {
		t.Fatalf("interfaces %q, want only lo", res.Output)
	}
}

// The filter still denies unix sockets in proxy mode, and the relay (which
// receives its socket inherited) works under it.
func TestBwrapProxyUnderSeccomp(t *testing.T) {
	probeNeeds(t, "python3")
	needProxyMode(t)
	port := hostServer(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "probe.py"), pyProbe)
	a, _ := netproxy.ParseAllow([]string{"127.0.0.1:" + port})
	script := "python3 -I probe.py unix; python3 -I probe.py pair\n" + connect("127.0.0.1:"+port)
	res, err := Bwrap{Root: root, Egress: &a}.Run(context.Background(), Cmd{Command: script, Dir: root, Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"EPERM\nEPERM\n", "HTTP/1.1 200", "ok-from-host"} {
		if !strings.Contains(res.Output, want) {
			t.Fatalf("output %q, want it to contain %q", res.Output, want)
		}
	}
}

func TestBwrapProxyExitStatus(t *testing.T) {
	needProxyMode(t)
	a, _ := netproxy.ParseAllow(nil)
	tests := []struct {
		name, command string
		want          int
	}{
		{"0", "true", 0},
		{"3", "exit 3", 3},
		{"127", "nosuchcommand-torno 2>/dev/null", 127},
		{"SIGKILL", "kill -9 $$", 137},
		{"SIGTERM", "kill -TERM $$", 143},
		{"SIGSEGV", "kill -SEGV $$", 139},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			plain, err := Bwrap{Root: root}.Run(context.Background(), Cmd{Command: tt.command, Dir: root})
			if err != nil {
				t.Fatal(err)
			}
			proxy, err := Bwrap{Root: root, Egress: &a}.Run(context.Background(), Cmd{Command: tt.command, Dir: root})
			if err != nil {
				t.Fatal(err)
			}
			if proxy.ExitCode != tt.want || proxy.ExitCode != plain.ExitCode {
				t.Fatalf("exit %d (without proxy %d), want %d", proxy.ExitCode, plain.ExitCode, tt.want)
			}
		})
	}
}

func TestBwrapProxyStreams(t *testing.T) {
	needProxyMode(t)
	a, _ := netproxy.ParseAllow(nil)
	root := t.TempDir()
	var out bytes.Buffer
	res, err := Bwrap{Root: root, Egress: &a}.Run(context.Background(), Cmd{Command: "echo out; echo err >&2; cat; echo eof", Dir: root, Stream: &out})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit %d: %s", res.ExitCode, out.String())
	}
	got := out.String()
	for _, want := range []string{"out\n", "err\n", "eof\n"} { // stdin is /dev/null: cat ends at once
		if !strings.Contains(got, want) {
			t.Fatalf("output %q, want it to contain %q", got, want)
		}
	}
}

// Killing the relay from the user's command ends the command (and everything
// else in the sandbox) at once: no network is left and nothing keeps running.
func TestBwrapProxyKillRelayEndsCommand(t *testing.T) {
	needProxyMode(t)
	port := hostServer(t)
	cmd, marker := sleepCmd()
	start := time.Now()
	res := proxyRun(t, []string{"127.0.0.1:" + port}, strings.TrimSuffix(cmd, " wait")+"\n(sleep 20; echo late) &\nkill -9 $PPID; sleep 20; echo alive")
	if res.ExitCode != 137 || strings.Contains(res.Output, "alive") || strings.Contains(res.Output, "late") {
		t.Fatalf("exit %d, output %q", res.ExitCode, res.Output)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
	waitMarkerGone(t, marker)
}

func TestBwrapProxyTimeoutEndsEverything(t *testing.T) {
	needProxyMode(t)
	port := hostServer(t)
	a, _ := netproxy.ParseAllow([]string{"127.0.0.1:" + port})
	root := t.TempDir()
	cmd, marker := sleepCmd()
	// A tunnel stays open while the command is killed.
	cmd = "exec 5<>/dev/tcp/127.0.0.1/3128; printf 'CONNECT 127.0.0.1:" + port + " HTTP/1.1\\r\\n\\r\\n' >&5; " + cmd
	res, err := Bwrap{Root: root, Egress: &a}.Run(context.Background(), Cmd{Command: cmd, Dir: root, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if !res.TimedOut {
		t.Fatalf("not timed out: %+v", res)
	}
	waitMarkerGone(t, marker)
}

func TestBwrapProxyEnvAndMounts(t *testing.T) {
	needProxyMode(t)
	t.Setenv("NO_PROXY", "example.com,*.corp")
	t.Setenv("https_proxy", "http://host-proxy:8080")
	res := proxyRun(t, nil, "env | grep -i '_proxy=' | LC_ALL=C sort")
	want := []string{
		"ALL_PROXY=http://127.0.0.1:3128", "HTTPS_PROXY=http://127.0.0.1:3128", "HTTP_PROXY=http://127.0.0.1:3128", "NO_PROXY=",
		"all_proxy=http://127.0.0.1:3128", "http_proxy=http://127.0.0.1:3128", "https_proxy=http://127.0.0.1:3128", "no_proxy=",
	}
	if got := strings.Fields(res.Output); !slices.Equal(got, want) {
		t.Fatalf("proxy env:\n%v\nwant\n%v", got, want)
	}

	// /run holds only the torno binary, read-only; the other mounts stay.
	res = proxyRun(t, nil, `ls /run; echo x >> /run/torno; echo "write:$?"; echo x > /tmp/f && echo tmp-ok; echo x > .git-nope && echo root-ok`)
	for _, w := range []string{"torno\n", "tmp-ok", "root-ok"} {
		if !strings.Contains(res.Output, w) {
			t.Fatalf("output %q, want it to contain %q", res.Output, w)
		}
	}
	if strings.Contains(res.Output, "write:0") {
		t.Fatalf("the torno binary is writable: %q", res.Output)
	}
}

func TestBwrapProxyConcurrentCommands(t *testing.T) {
	needProxyMode(t)
	port := hostServer(t)
	var wg sync.WaitGroup
	outs := make([]string, 4)
	for i := range outs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outs[i] = proxyRun(t, []string{"127.0.0.1:" + port}, connect("127.0.0.1:"+port)).Output
		}()
	}
	wg.Wait()
	for i, o := range outs {
		if !strings.Contains(o, "ok-from-host") {
			t.Fatalf("command %d: %q", i, o)
		}
	}
}

func TestBwrapProxyExclusiveWithNetwork(t *testing.T) {
	a, _ := netproxy.ParseAllow([]string{"example.com"})
	root := t.TempDir()
	if _, err := (Bwrap{Root: root, Network: true, Egress: &a}).Run(context.Background(), Cmd{Command: "true", Dir: root}); err == nil {
		t.Fatal("Network and Egress together ran")
	}
}

func TestRelayArgs(t *testing.T) {
	bind, argv := relayArgs("/opt/torno", 4, []string{"bash", "-c", "echo hi"})
	if want := []string{"--ro-bind", "/opt/torno", "/run/torno"}; !slices.Equal(bind, want) {
		t.Fatalf("bind %v, want %v", bind, want)
	}
	if want := []string{"/run/torno", "__relay", "4", "bash", "-c", "echo hi"}; !slices.Equal(argv, want) {
		t.Fatalf("argv %v, want %v", argv, want)
	}
}

// The command does not inherit the socketpair end: only the relay holds it.
func TestBwrapProxyCommandDoesNotInheritSocket(t *testing.T) {
	needProxyMode(t)
	res := proxyRun(t, nil, `for f in /proc/$$/fd/*; do readlink "$f"; done | grep -c socket`)
	if strings.TrimSpace(res.Output) != "0" {
		t.Fatalf("the command holds a socket: %q", res.Output)
	}
}

// Outside the sandbox the hidden subcommand refuses to run.
func TestRunRelayOutsideSandbox(t *testing.T) {
	var stderr bytes.Buffer
	if code := RunRelay([]string{"3", "true"}, &stderr); code != 2 || !strings.Contains(stderr.String(), "only runs inside") {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
}

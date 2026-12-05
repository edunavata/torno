//go:build linux

package shell

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// needBwrap skips when the sandbox cannot run, except in CI, where it must.
func needBwrap(t *testing.T) {
	t.Helper()
	if err := BwrapUsable(context.Background()); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("bwrap unusable in CI: %v", err)
		}
		t.Skipf("bwrap unusable: %v", err)
	}
}

func bwrapRun(t *testing.T, root, command string, network bool) Result {
	t.Helper()
	res, err := Bwrap{Root: root, Network: network}.Run(context.Background(), Cmd{Command: command, Dir: root})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestBwrapWrites(t *testing.T) {
	needBwrap(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	tmpFile := filepath.Join(os.TempDir(), fmt.Sprintf("torno-bwrap-%d", os.Getpid()))
	homeFile := filepath.Join(home, fmt.Sprintf(".torno-bwrap-%d", os.Getpid()))
	defer os.Remove(tmpFile)
	defer os.Remove(homeFile)

	tests := []struct {
		name    string
		command string
		want    int
	}{
		{"root", "echo x > " + filepath.Join(root, "f"), 0},
		{"tmp", "echo x > " + tmpFile, 0},
		{"home", "echo x > " + homeFile, 1},
		{"git file", "echo x > " + filepath.Join(root, ".git", "f"), 1},
		{"git dir", "mkdir " + filepath.Join(root, ".git", "d"), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := bwrapRun(t, root, tt.command, false); got.ExitCode != tt.want {
				t.Fatalf("exit %d, want %d: %s", got.ExitCode, tt.want, got.Output)
			}
		})
	}
	for _, p := range []string{homeFile, filepath.Join(root, ".git", "f")} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s was written", p)
		}
	}
	for _, p := range []string{tmpFile, filepath.Join(root, "f")} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("write not visible: %v", err)
		}
	}
}

func TestBwrapNetwork(t *testing.T) {
	needBwrap(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	cmd := "exec 3<>/dev/tcp/127.0.0.1/" + port
	root := t.TempDir()
	if got := bwrapRun(t, root, cmd, false); got.ExitCode == 0 {
		t.Fatalf("connected with network off: %s", got.Output)
	}
	if got := bwrapRun(t, root, cmd, true); got.ExitCode != 0 {
		t.Fatalf("no connection with network on: %s", got.Output)
	}
}

// hostPIDs returns the host pids whose command line contains marker. Pids seen
// inside the sandbox are in another namespace, so a unique marker finds them.
func hostPIDs(marker string) []int {
	var pids []int
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		var pid int
		if _, err := fmt.Sscanf(e.Name(), "%d", &pid); err != nil {
			continue
		}
		if b, err := os.ReadFile("/proc/" + e.Name() + "/cmdline"); err == nil && strings.Contains(string(b), "\x00"+marker) {
			pids = append(pids, pid)
		}
	}
	return pids
}

func waitMarkerGone(t *testing.T, marker string) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if len(hostPIDs(marker)) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, p := range hostPIDs(marker) {
		syscall.Kill(p, syscall.SIGKILL)
	}
	t.Fatalf("processes with %q still alive", marker)
}

// sleepCmd backgrounds a sleep whose argument is unique to this call.
func sleepCmd() (cmd, marker string) {
	marker = fmt.Sprintf("60.%d", time.Now().UnixNano()%1000000)
	return "sleep " + marker + " & wait", marker
}

func TestBwrapTimeoutKillsGrandchildren(t *testing.T) {
	needBwrap(t)
	cmd, marker := sleepCmd()
	res, err := Bwrap{Root: t.TempDir()}.Run(context.Background(), Cmd{Command: cmd, Timeout: time.Second})
	if err != nil || !res.TimedOut {
		t.Fatalf("got %+v, %v; want TimedOut", res, err)
	}
	waitMarkerGone(t, marker)
}

func TestBwrapCancelKillsGrandchildren(t *testing.T) {
	needBwrap(t)
	cmd, marker := sleepCmd()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if len(hostPIDs(marker)) > 0 {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	_, err := Bwrap{Root: t.TempDir()}.Run(ctx, Cmd{Command: cmd})
	if err == nil || ctx.Err() == nil {
		t.Fatalf("want ctx error, got %v", err)
	}
	waitMarkerGone(t, marker)
}

func TestBwrapEnv(t *testing.T) {
	needBwrap(t)
	for k, v := range map[string]string{"FOO_KEY": "s1", "gh_token": "s2", "PGPASSWORD": "s3", "KEEP_ME": "ok", "GOCACHE": "/host/cache"} {
		t.Setenv(k, v)
	}
	res := bwrapRun(t, t.TempDir(), `echo "[$FOO_KEY|$gh_token|$PGPASSWORD|$KEEP_ME|$GOCACHE]"`, false)
	if got, want := strings.TrimSpace(res.Output), "[|||ok|/tmp/torno-go-build]"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestBwrapQuoting(t *testing.T) {
	needBwrap(t)
	got := bwrapRun(t, t.TempDir(), `echo "it's \"q\" $((1+1))"; exit 4`, false)
	if got.Output != "it's \"q\" 2\n" || got.ExitCode != 4 {
		t.Fatalf("got %+v", got)
	}
}

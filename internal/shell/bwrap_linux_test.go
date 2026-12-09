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
	"slices"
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

func bwrapRunDirs(t *testing.T, root string, dirs []string, command string) Result {
	t.Helper()
	res, err := Bwrap{Root: root, ReadDirs: dirs}.Run(context.Background(), Cmd{Command: command, Dir: root})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func bwrapRunReadOnly(t *testing.T, root, command string) Result {
	t.Helper()
	res, err := Bwrap{Root: root, ReadOnlyRoot: true}.Run(context.Background(), Cmd{Command: command, Dir: root})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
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
		{"private tmp", "echo x > " + tmpFile, 0},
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
	for _, p := range []string{homeFile, tmpFile, filepath.Join(root, ".git", "f")} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s was written", p)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "f")); err != nil {
		t.Fatalf("write not visible: %v", err)
	}
}

func TestBwrapReadOnlyRoot(t *testing.T) {
	needBwrap(t)
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	readFile := filepath.Join(root, "read.txt")
	writeFile(t, readFile, "hello\n")

	if got := bwrapRunReadOnly(t, root, "cat "+readFile); got.ExitCode != 0 || strings.TrimSpace(got.Output) != "hello" {
		t.Fatalf("read root: %+v", got)
	}
	if got := bwrapRunReadOnly(t, root, "touch "+filepath.Join(root, "x")); got.ExitCode == 0 {
		t.Fatalf("wrote in read-only root: %+v", got)
	}
	if got := bwrapRunReadOnly(t, root, "touch "+filepath.Join(sub, "y")); got.ExitCode == 0 {
		t.Fatalf("wrote in subdirectory of read-only root: %+v", got)
	}
	if got := bwrapRunReadOnly(t, root, "echo x > /tmp/f && cat /tmp/f"); got.ExitCode != 0 || got.Output != "x\n" {
		t.Fatalf("write /tmp: %+v", got)
	}
	for _, p := range []string{filepath.Join(root, "x"), filepath.Join(sub, "y")} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s was written on the host", p)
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
	for k, v := range map[string]string{"FOO_KEY": "s1", "gh_token": "s2", "PGPASSWORD": "s3", "KEEP_ME": "ok", "LC_ALL": "C", "GOCACHE": "/host/cache"} {
		t.Setenv(k, v)
	}
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	res := bwrapRun(t, t.TempDir(), `echo "[$FOO_KEY|$gh_token|$PGPASSWORD|$KEEP_ME|$LC_ALL|$GOCACHE]"`, false)
	// KEEP_ME is not on the allowlist: dropped; LC_* passes.
	if got, want := strings.TrimSpace(res.Output), "[||||C|"+cache+"/torno/go-build]"; got != want {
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

func TestBwrapHidesHome(t *testing.T) {
	needBwrap(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", t.TempDir()) // else the cache mount point shows up in home
	root := t.TempDir()
	secret := filepath.Join(home, "secret.txt")
	writeFile(t, secret, "topsecret\n")
	key := filepath.Join(home, ".ssh", "id")
	writeFile(t, key, "privatekey\n")

	cat := bwrapRun(t, root, "cat "+secret, false)
	if cat.ExitCode == 0 || strings.Contains(cat.Output, "topsecret") {
		t.Fatalf("secret readable: %+v", cat)
	}
	cat = bwrapRun(t, root, "cat "+key, false)
	if cat.ExitCode == 0 || strings.Contains(cat.Output, "privatekey") {
		t.Fatalf("key readable: %+v", cat)
	}
	if ls := bwrapRun(t, root, "ls -A "+home, false); strings.TrimSpace(ls.Output) != "" {
		t.Fatalf("ls home: %q", ls.Output)
	}
}

func TestBwrapHomeRootWritable(t *testing.T) {
	needBwrap(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, "proj")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(home, "secret.txt")
	writeFile(t, secret, "topsecret\n")

	if got := bwrapRun(t, root, "echo hi > "+filepath.Join(root, "f"), false); got.ExitCode != 0 {
		t.Fatalf("write in root: %+v", got)
	}
	if got := bwrapRun(t, root, "cat "+secret, false); got.ExitCode == 0 || strings.Contains(got.Output, "topsecret") {
		t.Fatalf("secret readable: %+v", got)
	}
	if got := bwrapRun(t, root, "echo x > "+filepath.Join(home, "new"), false); got.ExitCode == 0 {
		t.Fatalf("wrote under home: %+v", got)
	}
}

func TestBwrapReadDirs(t *testing.T) {
	needBwrap(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	docs := filepath.Join(home, "docs")
	writeFile(t, filepath.Join(docs, "a.txt"), "hello\n")
	secret := filepath.Join(home, "secret.txt")
	writeFile(t, secret, "topsecret\n")

	if got := bwrapRunDirs(t, root, []string{docs}, "cat "+filepath.Join(docs, "a.txt")); got.ExitCode != 0 || strings.TrimSpace(got.Output) != "hello" {
		t.Fatalf("read docs: %+v", got)
	}
	if got := bwrapRunDirs(t, root, []string{docs}, "echo x > "+filepath.Join(docs, "b.txt")); got.ExitCode == 0 {
		t.Fatalf("wrote in docs: %+v", got)
	}
	if got := bwrapRunDirs(t, root, []string{docs}, "cat "+secret); got.ExitCode == 0 || strings.Contains(got.Output, "topsecret") {
		t.Fatalf("secret readable: %+v", got)
	}
}

func TestBwrapGitWorktree(t *testing.T) {
	needBwrap(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	w := filepath.Join(home, "main", ".git", "worktrees", "w")
	writeFile(t, filepath.Join(w, "commondir"), "../..\n")
	wt := filepath.Join(home, "wt")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(wt, ".git"), "gitdir: "+w+"\n")
	secret := filepath.Join(home, "secret.txt")
	writeFile(t, secret, "topsecret\n")

	if got := bwrapRun(t, wt, "cat "+filepath.Join(w, "commondir"), false); got.ExitCode != 0 || strings.TrimSpace(got.Output) != "../.." {
		t.Fatalf("read commondir: %+v", got)
	}
	if got := bwrapRun(t, wt, "echo x > "+filepath.Join(w, "commondir"), false); got.ExitCode == 0 {
		t.Fatalf("wrote commondir: %+v", got)
	}
	if got := bwrapRun(t, wt, "cat "+secret, false); got.ExitCode == 0 || strings.Contains(got.Output, "topsecret") {
		t.Fatalf("secret readable: %+v", got)
	}
}

func TestBwrapPathUnderHome(t *testing.T) {
	needBwrap(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "mytool"), []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	if got := bwrapRun(t, root, "mytool", false); got.ExitCode != 0 || strings.TrimSpace(got.Output) != "ok" {
		t.Fatalf("mytool: %+v", got)
	}
}

// writeFakeGo writes an executable fake go into bin and returns bin.
func writeFakeGo(t *testing.T, bin string) string {
	t.Helper()
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte("#!/bin/sh\necho fake-go\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// TestBwrapGoToolchainPath checks that the sandbox puts <GoRoot>/bin first in
// PATH and runs that go binary: under GOTOOLCHAIN=local the host go may be a
// stub refusing a go.mod that asks for a newer toolchain.
func TestBwrapGoToolchainPath(t *testing.T) {
	needBwrap(t)

	root := t.TempDir()
	goRoot := t.TempDir()
	bin := writeFakeGo(t, filepath.Join(goRoot, "bin"))

	// The downloaded toolchain lives under $HOME, which the sandbox masks: the
	// Go root must be a read dir to stay visible.
	home := t.TempDir()
	modGoRoot := filepath.Join(home, "go", "pkg", "mod", "golang.org", "toolchain@v0.0.1-go1.27.4.linux-amd64")
	modBin := writeFakeGo(t, filepath.Join(modGoRoot, "bin"))

	hostPath := os.Getenv("PATH")
	hostFirst := filepath.SplitList(hostPath)[0]

	tests := []struct {
		name     string
		path     string // PATH for the run, "" keeps the inherited one
		goRoot   string
		readDirs []string
		home     string // HOME for the run, "" keeps the inherited one
		command  string
		want     string
	}{
		{
			name:    "go root prepended",
			goRoot:  goRoot,
			command: `printf '%s\n' "${PATH%%:*}"; go`,
			want:    bin + "\nfake-go\n",
		},
		{
			name:    "no go root",
			command: `printf '%s\n' "${PATH%%:*}"`,
			want:    hostFirst + "\n",
		},
		{
			name:    "go root without bin",
			goRoot:  filepath.Join(goRoot, "missing"),
			command: `printf '%s\n' "${PATH%%:*}"`,
			want:    hostFirst + "\n",
		},
		{
			name:    "go bin already first",
			path:    bin + string(os.PathListSeparator) + hostPath,
			goRoot:  goRoot,
			command: `printf '%s\n' "$PATH"`,
			want:    bin + string(os.PathListSeparator) + hostPath + "\n",
		},
		{
			name:     "go root under a hidden home",
			home:     home,
			readDirs: []string{modGoRoot},
			goRoot:   modGoRoot,
			command:  `printf '%s\n' "${PATH%%:*}"; go`,
			want:     modBin + "\nfake-go\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.path != "" {
				t.Setenv("PATH", tt.path)
			}
			if tt.home != "" {
				t.Setenv("HOME", tt.home)
			}
			res, err := Bwrap{Root: root, GoRoot: tt.goRoot, ReadDirs: tt.readDirs}.Run(context.Background(), Cmd{Command: tt.command, Dir: root})
			if err != nil {
				t.Fatal(err)
			}
			if res.Output != tt.want {
				t.Fatalf("got %q want %q", res.Output, tt.want)
			}
		})
	}
}

func TestBwrapMountArgs(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	root := filepath.Join(home, "proj")
	docs := filepath.Join(home, "docs")
	outside := filepath.Join(base, "outside")
	sub := filepath.Join(root, "sub")
	for _, d := range []string{root, docs, outside, sub} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	missing := filepath.Join(base, "missing")

	indexOf := func(args []string, want ...string) int {
		for i := 0; i+len(want) <= len(args); i++ {
			match := true
			for j := range want {
				if args[i+j] != want[j] {
					match = false
					break
				}
			}
			if match {
				return i
			}
		}
		return -1
	}
	countOf := func(args []string, a, b string) int {
		n := 0
		for i := 0; i+1 < len(args); i++ {
			if args[i] == a && args[i+1] == b {
				n++
			}
		}
		return n
	}

	tests := []struct {
		name     string
		home     string
		readDirs []string
		path     string
		check    func(t *testing.T, args []string)
	}{
		{"no mask when home is missing", missing, nil, "", func(t *testing.T, args []string) {
			if indexOf(args, "--tmpfs", missing) >= 0 || indexOf(args, "--remount-ro", missing) >= 0 {
				t.Fatalf("masked a missing home: %v", args)
			}
			if indexOf(args, "--bind", root, root) < 0 {
				t.Fatalf("root not bound: %v", args)
			}
		}},
		{"root under home", home, nil, "", func(t *testing.T, args []string) {
			if indexOf(args, "--tmpfs", home) < 0 || indexOf(args, "--remount-ro", home) < 0 {
				t.Fatalf("home not masked: %v", args)
			}
			if indexOf(args, "--bind", root, root) < 0 {
				t.Fatalf("root not bound: %v", args)
			}
		}},
		{"read dir under home", home, []string{docs}, "", func(t *testing.T, args []string) {
			if indexOf(args, "--ro-bind", docs, docs) < 0 {
				t.Fatalf("docs not readable: %v", args)
			}
		}},
		{"read dir under tmp outside home", home, []string{outside}, "", func(t *testing.T, args []string) {
			// base is under /tmp, which is a private tmpfs: it must be bound back.
			tmp := indexOf(args, "--tmpfs", "/tmp")
			bind := indexOf(args, "--ro-bind", outside, outside)
			if tmp < 0 || bind < tmp {
				t.Fatalf("outside not re-bound after the /tmp tmpfs: %v", args)
			}
		}},
		{"read dir outside home and tmp", home, []string{"/usr"}, "", func(t *testing.T, args []string) {
			if indexOf(args, "--ro-bind", "/usr", "/usr") >= 0 {
				t.Fatalf("/usr bound: %v", args)
			}
		}},
		{"run is a tmpfs", home, nil, "", func(t *testing.T, args []string) {
			if indexOf(args, "--tmpfs", "/run") < 0 || indexOf(args, "--ro-bind", "/", "/") != 0 {
				t.Fatalf("run not masked: %v", args)
			}
		}},
		{"read dir inside root skipped", home, []string{sub}, "", func(t *testing.T, args []string) {
			if indexOf(args, "--ro-bind", sub, sub) >= 0 {
				t.Fatalf("sub bound: %v", args)
			}
		}},
		{"duplicates", home, []string{docs, docs}, docs, func(t *testing.T, args []string) {
			if n := countOf(args, "--ro-bind", docs); n != 1 {
				t.Fatalf("docs bound %d times: %v", n, args)
			}
		}},
		{"order", home, []string{docs}, "", func(t *testing.T, args []string) {
			tmpfs := indexOf(args, "--tmpfs", home)
			extra := indexOf(args, "--ro-bind", docs, docs)
			bind := indexOf(args, "--bind", root, root)
			remount := indexOf(args, "--remount-ro", home)
			if tmpfs < 0 || extra < 0 || bind < 0 || remount < 0 || !(tmpfs < extra && extra < bind && bind < remount) {
				t.Fatalf("order tmpfs=%d extra=%d bind=%d remount=%d in %v", tmpfs, extra, bind, remount, args)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args, err := bwrapArgs(tt.home, root, tt.path, tt.readDirs, false, "", "", "", false)
			if err != nil {
				t.Fatal(err)
			}
			tt.check(t, args)
		})
	}

	if _, err := bwrapArgs(home, root, "", []string{"relative"}, false, "", "", "", false); err == nil {
		t.Fatal("relative read dir: want error")
	}
}

// TestBwrapArgsReadOnlyRoot checks that the root bind follows ReadOnlyRoot and
// that the writable bind is gone then.
func TestBwrapArgsReadOnlyRoot(t *testing.T) {
	root := t.TempDir()
	tests := []struct {
		name     string
		readOnly bool
	}{
		{"writable root", false},
		{"read-only root", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args, err := bwrapArgs("", root, "", nil, false, "", "", "", tt.readOnly)
			if err != nil {
				t.Fatal(err)
			}
			has := func(flag string) bool {
				for i := 0; i+2 < len(args); i++ {
					if args[i] == flag && args[i+1] == root && args[i+2] == root {
						return true
					}
				}
				return false
			}
			if got := has("--ro-bind"); got != tt.readOnly {
				t.Fatalf("--ro-bind root root present=%v, want %v: %v", got, tt.readOnly, args)
			}
			if got := has("--bind"); got == tt.readOnly {
				t.Fatalf("--bind root root present=%v, want %v: %v", got, !tt.readOnly, args)
			}
		})
	}
}

func TestBwrapHidesRun(t *testing.T) {
	needBwrap(t)
	uid := os.Getuid()
	cmd := fmt.Sprintf(`echo "user=[$(ls -A /run/user/%d 2>/dev/null)]"; for p in /run/docker.sock /run/dbus; do [ -e $p ] && echo "present $p"; done; echo done`, uid)
	res := bwrapRun(t, t.TempDir(), cmd, false)
	if got, want := res.Output, "user=[]\ndone\n"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestBwrapStripsSocketEnv(t *testing.T) {
	needBwrap(t)
	var cmd string
	for _, k := range socketEnv {
		t.Setenv(k, "/host/socket")
		cmd += fmt.Sprintf("printf '[%%s]' \"${%s-unset}\"; ", k)
	}
	res := bwrapRun(t, t.TempDir(), cmd, false)
	if want := strings.Repeat("[unset]", len(socketEnv)); res.Output != want {
		t.Fatalf("got %q want %q", res.Output, want)
	}
	// Local, with the sandbox off, keeps them.
	local, err := Local{}.Run(context.Background(), Cmd{Command: `printf '%s' "$SSH_AUTH_SOCK"`})
	if err != nil || local.Output != "/host/socket" {
		t.Fatalf("local: %+v, %v", local, err)
	}
}

// TestBwrapStripsGitEnv checks that every repository-location variable git
// names, and the indexed GIT_CONFIG_* ones, are gone inside the sandbox: a git
// hook leaves them in the environment and they would aim git at the host
// repository. Other GIT_* variables are not on the env allowlist either; the
// non-interactive GIT_TERMINAL_PROMPT=0 is set by Local.
func TestBwrapStripsGitEnv(t *testing.T) {
	needBwrap(t)
	type envTest struct {
		name  string
		key   string
		value string
		want  string
	}
	tests := []envTest{
		{"author not on the allowlist", "GIT_AUTHOR_NAME", "someone", "unset"},
		{"terminal prompt kept", "GIT_TERMINAL_PROMPT", "0", "0"},
		{"indexed config key", "GIT_CONFIG_KEY_0", "user.email", "unset"},
		{"indexed config value", "GIT_CONFIG_VALUE_0", "t@t", "unset"},
	}
	for _, k := range gitEnv {
		tests = append(tests, envTest{k, k, "/host/repo", "unset"})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(tt.key, tt.value)
			res := bwrapRun(t, t.TempDir(), fmt.Sprintf(`printf '%%s' "${%s-unset}"`, tt.key), false)
			if res.Output != tt.want {
				t.Fatalf("%s = %q, want %q", tt.key, res.Output, tt.want)
			}
		})
	}
	// Local, with the sandbox off, keeps them.
	t.Setenv("GIT_DIR", "/host/repo")
	local, err := Local{}.Run(context.Background(), Cmd{Command: `printf '%s' "$GIT_DIR"`})
	if err != nil || local.Output != "/host/repo" {
		t.Fatalf("local: %+v, %v", local, err)
	}
}

// TestBwrapGitConfigEnv checks the indexed GIT_CONFIG_KEY_*/GIT_CONFIG_VALUE_*
// names are found in the environment and no other name is: the sandbox strips
// them by exact name, so the prefix match must not be broader than that.
func TestBwrapGitConfigEnv(t *testing.T) {
	tests := []struct {
		key  string
		want bool
	}{
		{"GIT_CONFIG_KEY_0", true},
		{"GIT_CONFIG_VALUE_0", true},
		{"GIT_AUTHOR_NAME", false},
		{"GIT_CONFIG", false},
		{"GIT_CONFIGURATION", false},
	}
	for _, tt := range tests {
		t.Setenv(tt.key, "x")
	}
	got := gitConfigEnv()
	for _, tt := range tests {
		if want := slices.Contains(got, tt.key); want != tt.want {
			t.Fatalf("%s in %v: got %v, want %v", tt.key, got, want, tt.want)
		}
	}
}

func TestBwrapPrivateTmp(t *testing.T) {
	needBwrap(t)
	hostFile := filepath.Join(os.TempDir(), fmt.Sprintf("torno-private-%d", os.Getpid()))
	writeFile(t, hostFile, "host\n")
	defer os.Remove(hostFile)
	root := t.TempDir()
	docs := t.TempDir()
	writeFile(t, filepath.Join(docs, "a.txt"), "hello\n")

	tests := []struct {
		name    string
		command string
		want    int
		out     string
	}{
		{"host tmp file hidden", "cat " + hostFile, 1, ""},
		{"tmp writable", "echo x > /tmp/f && cat /tmp/f", 0, "x\n"},
		{"root under tmp writable", "echo x > " + filepath.Join(root, "f"), 0, ""},
		{"add-dir under tmp readable", "cat " + filepath.Join(docs, "a.txt"), 0, "hello\n"},
		{"add-dir under tmp read-only", "echo x > " + filepath.Join(docs, "b.txt"), 1, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := bwrapRunDirs(t, root, []string{docs}, tt.command)
			if got.ExitCode != tt.want || (tt.out != "" && got.Output != tt.out) {
				t.Fatalf("got %+v, want exit %d out %q", got, tt.want, tt.out)
			}
		})
	}
	if _, err := os.Stat("/tmp/f"); err == nil {
		t.Fatal("sandbox wrote the host /tmp")
	}
}

func TestBwrapGoCachePersists(t *testing.T) {
	needBwrap(t)
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	root := t.TempDir()
	want := filepath.Join(cache, "torno", "go-build")

	if got := bwrapRun(t, root, `echo "$GOCACHE"`, false); strings.TrimSpace(got.Output) != want {
		t.Fatalf("GOCACHE %q, want %q", got.Output, want)
	}
	if got := bwrapRun(t, root, `echo cached > "$GOCACHE/probe"`, false); got.ExitCode != 0 {
		t.Fatalf("write cache: %+v", got)
	}
	if got := bwrapRun(t, root, `cat "$GOCACHE/probe"`, false); got.Output != "cached\n" {
		t.Fatalf("second run: %+v", got)
	}
}

func TestBwrapArgsResolv(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "resolv.conf")
	writeFile(t, target, "nameserver 127.0.0.1\n")
	link := filepath.Join(t.TempDir(), "resolv.conf")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "resolv.conf")
	writeFile(t, other, "nameserver 127.0.0.1\n")
	oldResolv, oldRun := resolvConf, runDir
	defer func() { resolvConf, runDir = oldResolv, oldRun }()
	runDir = dir

	idx := func(args []string, want ...string) int {
		for i := 0; i+len(want) <= len(args); i++ {
			if slices.Equal(args[i:i+len(want)], want) {
				return i
			}
		}
		return -1
	}
	tests := []struct {
		name    string
		resolv  string
		network bool
		want    bool
	}{
		{"network, target under run", link, true, true},
		{"no network", link, false, false},
		{"network, target outside run", other, true, false},
		{"network, missing file", filepath.Join(t.TempDir(), "none"), true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolvConf = tt.resolv
			args, err := bwrapArgs("", t.TempDir(), "", nil, tt.network, "", "", "", false)
			if err != nil {
				t.Fatal(err)
			}
			bind := idx(args, "--ro-bind", target, target)
			if (bind >= 0) != tt.want {
				t.Fatalf("ro-bind present=%v, want %v: %v", bind >= 0, tt.want, args)
			}
			if tt.want && bind < idx(args, "--tmpfs", "/run") {
				t.Fatalf("resolv bind before the /run tmpfs: %v", args)
			}
		})
	}
}

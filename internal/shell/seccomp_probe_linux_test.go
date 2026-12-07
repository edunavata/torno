//go:build linux

package shell

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// probeNeeds skips unless the seccomp filter exists for this arch and the tool is installed.
func probeNeeds(t *testing.T, tools ...string) {
	t.Helper()
	needBwrap(t)
	if _, ok := seccompProgram(runtime.GOARCH); !ok {
		t.Skipf("no seccomp filter for %s", runtime.GOARCH)
	}
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
}

// pyProbe prints the errno of a syscall made from inside the sandbox ("ok" when it succeeded).
const pyProbe = `import ctypes,errno,socket,sys
libc=ctypes.CDLL(None,use_errno=True)
def sc(n,*a):
    r=libc.syscall(n,*a)
    print("ok" if r>=0 else errno.errorcode[ctypes.get_errno()])
k=sys.argv[1]
if k in("unix","pair","inet","inet6","netlink"):
    try:
        if k=="unix": socket.socket(socket.AF_UNIX,socket.SOCK_STREAM)
        elif k=="pair": socket.socketpair()
        elif k=="inet": socket.socket(socket.AF_INET,socket.SOCK_STREAM)
        elif k=="inet6": socket.socket(socket.AF_INET6,socket.SOCK_STREAM)
        else: socket.socket(socket.AF_NETLINK,socket.SOCK_RAW,0)
        print("ok")
    except OSError as e: print(errno.errorcode[e.errno])
elif k=="uring": sc(425,1,0)
elif k=="clone3": sc(435,0,0)
elif k=="clone_newnet": sc(56,0x40000000,0,0,0,0)
`

// Inside the real sandbox: unix sockets, io_uring, namespaces and mounts fail
// with EPERM (clone3 with ENOSYS), with and without network; other sockets and ordinary work do not.
func TestBwrapSeccompProbes(t *testing.T) {
	probeNeeds(t, "python3", "unshare")
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "probe.py"), pyProbe)
	py := func(kind string) string { return "python3 -I probe.py " + kind }
	tests := []struct {
		name, command, want string
	}{
		{"unix socket", py("unix"), "EPERM\n"},
		{"socketpair", py("pair"), "EPERM\n"},
		{"io_uring_setup", py("uring"), "EPERM\n"},
		{"clone3", py("clone3"), "ENOSYS\n"},
		{"clone NEWNET", py("clone_newnet"), "EPERM\n"},
		{"inet socket", py("inet"), "ok\n"},
		{"netlink socket", py("netlink"), "ok\n"},
		{"unshare -U", "unshare -U true 2>&1; echo $?", "Operation not permitted\n1\n"},
		{"unshare -n", "unshare -n true 2>&1; echo $?", "Operation not permitted\n1\n"},
		{"unshare -r", "unshare -r true 2>&1; echo $?", "Operation not permitted\n1\n"},
	}
	for _, network := range []bool{false, true} {
		for _, tt := range tests {
			name := tt.name
			if network {
				name += " net"
			}
			t.Run(name, func(t *testing.T) {
				res, err := Bwrap{Root: root, Network: network}.Run(context.Background(), Cmd{Command: tt.command, Dir: root})
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(res.Output, tt.want) {
					t.Fatalf("output %q, want it to contain %q", res.Output, tt.want)
				}
			})
		}
	}
}

// What a task needs still works under the filter: go test, gofmt and read-only git.
func TestBwrapSeccompKeepsToolsWorking(t *testing.T) {
	probeNeeds(t, "go", "gofmt", "git")
	// A git hook exports GIT_DIR and friends: left alone they would aim the
	// test's git at the real repository, on the host and inside the sandbox.
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "GIT_") {
			t.Setenv(name, "") // registers the restore
			os.Unsetenv(name)
		}
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module probe\n\ngo 1.21\n")
	writeFile(t, filepath.Join(root, "a_test.go"), "package probe\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n")
	for _, c := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@t", "add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}} {
		cmd := exec.Command("git", c...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", c, err, out)
		}
	}
	dirs := GoDirs(context.Background())
	if len(dirs) == 0 {
		t.Skip("go env failed")
	}
	b := Bwrap{Root: root, ReadDirs: dirs, GoRoot: dirs[0]}
	for _, command := range []string{"go test -race ./...", "go build ./... && go vet ./...", "test -z \"$(gofmt -l .)\"", "git status --short && git diff --stat && git log --oneline"} {
		res, err := b.Run(context.Background(), Cmd{Command: command, Dir: root})
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode != 0 {
			t.Errorf("%s: exit %d: %s", command, res.ExitCode, res.Output)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
}

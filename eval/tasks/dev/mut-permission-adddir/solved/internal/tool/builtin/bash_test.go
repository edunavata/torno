package builtin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/shell"
)

func TestBash(t *testing.T) {
	root := t.TempDir()
	b := NewBash(root, shell.Local{})
	tests := []struct {
		name, in, want string
		isErr          bool
	}{
		{"ok runs in root", `{"command":"pwd"}`, root, false},
		{"exit code", `{"command":"echo boom; exit 2"}`, "[exit code 2]", true},
		{"timeout", `{"command":"sleep 30","timeout":1}`, "timed out", true},
		{"empty", `{"command":""}`, "command is required", true},
		{"bad json", `{`, "invalid input", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := b.Run(context.Background(), json.RawMessage(tt.in))
			if err != nil || res.IsError != tt.isErr || !strings.Contains(res.Content, tt.want) {
				t.Fatalf("got %+v, %v; want error=%v containing %q", res, err, tt.isErr, tt.want)
			}
		})
	}
	if got := b.PermissionKey(json.RawMessage(`{"command":"git status"}`)); got != "git status" {
		t.Fatalf("key %q", got)
	}
}

type recShell struct{ timeout time.Duration }

func (r *recShell) Run(_ context.Context, c shell.Cmd) (shell.Result, error) {
	r.timeout = c.Timeout
	return shell.Result{}, nil
}

// TestBashEgressNote drives the note and the refused-destinations line of a
// proxy mode sandbox (D-061): the proxy replaces "network: off", a resolution
// failure is explained, and the refused destinations are appended to the result
// whether the command failed or not. The note says what is reachable, since a
// refusal of a local or private address is not fixed by editing network_allow.
func TestBashEgressNote(t *testing.T) {
	const (
		egressLimit    = "sandbox: this command hit the edit sandbox limit (writable: /tmp; network: through the allowlist proxy)"
		egressNote     = egressLimit + ". Do not retry the same intent through another command."
		egressDNSNote  = egressLimit + "; there is no DNS inside the sandbox, clients must use HTTPS_PROXY. Do not retry the same intent through another command."
		offNote        = "sandbox: this command hit the edit sandbox limit (writable: /tmp; network: off). Do not retry the same intent through another command."
		refusedSuffix  = "; only hosts in network_allow (user config) are reachable, and local or private addresses are always refused"
		refused        = "egress proxy refused: example.com:443: example.com:443 is not in network_allow" + refusedSuffix
		refusedPrivate = "egress proxy refused: internal.test:443: internal.test:443 resolves to a private address, which is not allowed" + refusedSuffix
	)
	proxy := &SandboxInfo{Profile: "edit", Writable: []string{"/tmp"}, Proxy: true}
	off := &SandboxInfo{Profile: "edit", Writable: []string{"/tmp"}}
	online := &SandboxInfo{Profile: "edit", Writable: []string{"/tmp"}, Network: true}
	denied := []string{"example.com:443: example.com:443 is not in network_allow"}
	privateDenied := []string{"internal.test:443: internal.test:443 resolves to a private address, which is not allowed"}

	tests := []struct {
		name    string
		sb      *SandboxInfo
		res     shell.Result
		want    string
		wantErr bool
	}{
		{name: "proxy resolution failure", sb: proxy,
			res:  shell.Result{Output: "curl: (6) Could not resolve host: example.com", ExitCode: 6},
			want: "curl: (6) Could not resolve host: example.com\n[exit code 6]\n" + egressDNSNote, wantErr: true},
		{name: "proxy denial on failure", sb: proxy,
			res:  shell.Result{Output: "curl: (56) CONNECT tunnel failed, received HTTP code 403", ExitCode: 56, ProxyDenied: denied},
			want: "curl: (56) CONNECT tunnel failed, received HTTP code 403\n[exit code 56]\n" + refused, wantErr: true},
		{name: "proxy denial on success", sb: proxy,
			res:  shell.Result{Output: "done\n", ProxyDenied: denied},
			want: "done\n\n" + refused},
		{name: "proxy denial of a private address", sb: proxy,
			res:  shell.Result{Output: "curl: (56) CONNECT tunnel failed, received HTTP code 403", ExitCode: 56, ProxyDenied: privateDenied},
			want: "curl: (56) CONNECT tunnel failed, received HTTP code 403\n[exit code 56]\n" + refusedPrivate, wantErr: true},
		{name: "proxy without denials", sb: proxy,
			res:  shell.Result{Output: "done\n"},
			want: "done\n"},
		{name: "proxy limit", sb: proxy,
			res:  shell.Result{Output: "touch /x: Read-only file system", ExitCode: 1},
			want: "touch /x: Read-only file system\n[exit code 1]\n" + egressNote, wantErr: true},
		{name: "proxy resolution failure and denial", sb: proxy,
			res:  shell.Result{Output: "curl: (6) Could not resolve host: blocked.example", ExitCode: 6, ProxyDenied: denied},
			want: "curl: (6) Could not resolve host: blocked.example\n[exit code 6]\n" + egressDNSNote + "\n" + refused, wantErr: true},
		{name: "no network, denial", sb: off,
			res:  shell.Result{Output: "curl: (7) Network is unreachable", ExitCode: 7, ProxyDenied: denied},
			want: "curl: (7) Network is unreachable\n[exit code 7]\n" + offNote + "\n" + refused, wantErr: true},
		{name: "host network, denial on success", sb: online,
			res:  shell.Result{Output: "ok", ProxyDenied: denied},
			want: "ok\n" + refused},
		{name: "no sandbox, denial", sb: nil,
			res:  shell.Result{Output: "done", ProxyDenied: denied},
			want: "done\n" + refused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := NewBash(t.TempDir(), sandboxShell{res: tt.res})
			b.Sandbox = tt.sb
			res, err := b.Run(context.Background(), json.RawMessage(`{"command":"x"}`))
			if err != nil {
				t.Fatal(err)
			}
			if res.IsError != tt.wantErr || res.Content != tt.want {
				t.Fatalf("content %q (isError %v), want %q (%v)", res.Content, res.IsError, tt.want, tt.wantErr)
			}
		})
	}
}

func TestBashTimeoutClamp(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want time.Duration
	}{
		{"default", `{"command":"x"}`, defaultBashTimeout},
		{"negative", `{"command":"x","timeout":-5}`, defaultBashTimeout},
		{"within", `{"command":"x","timeout":30}`, 30 * time.Second},
		{"over max", `{"command":"x","timeout":601}`, maxBashTimeout},
		{"overflow", `{"command":"x","timeout":9223372037}`, maxBashTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rs := &recShell{}
			if _, err := NewBash(t.TempDir(), rs).Run(context.Background(), json.RawMessage(tt.in)); err != nil {
				t.Fatal(err)
			}
			if rs.timeout != tt.want {
				t.Fatalf("timeout %v, want %v", rs.timeout, tt.want)
			}
		})
	}
}

func TestBashCancelledMessage(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := NewBash(t.TempDir(), shell.Local{}).Run(ctx, json.RawMessage(`{"command":"echo started"}`))
	if err != nil || !got.IsError || got.Content != "cancelled; the command may have partially run" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestBashSeccompNote(t *testing.T) {
	const limit = "sandbox: this command hit the edit sandbox limit (writable: /tmp; network: off)"
	const plain = limit + ". Do not retry the same intent through another command."
	const seccomp = limit + "; unix sockets, io_uring, new namespaces and mount are blocked by the sandbox. Do not retry the same intent through another command."

	tests := []struct {
		name, output, want string
	}{
		{name: "socket AF_UNIX EPERM", output: "socket(AF_UNIX): Operation not permitted", want: seccomp},
		{name: "unshare EPERM", output: "unshare: unshare failed: Operation not permitted", want: seccomp},
		{name: "io_uring EPERM", output: "io_uring_setup: Operation not permitted", want: seccomp},
		{name: "clone3 ENOSYS", output: "clone3: Function not implemented", want: seccomp},
		{name: "setns EPERM", output: "setns: Operation not permitted", want: seccomp},
		{name: "mount EPERM", output: "mount: /mnt: Operation not permitted", want: seccomp},
		{name: "pivot_root EPERM", output: "pivot_root: Operation not permitted", want: seccomp},
		{name: "namespace EPERM", output: "new namespace: Operation not permitted", want: seccomp},
		{name: "unix socket uppercase", output: "OCaml: SOCKET: OPERATION NOT PERMITTED", want: seccomp},
		{name: "seccomp line among others", output: "hello\nunshare: unshare failed: Operation not permitted\nbye", want: seccomp},
		{name: "chmod EPERM", output: "chmod: changing permissions of '/etc/x': Operation not permitted", want: ""},
		{name: "bare EPERM", output: "Operation not permitted", want: ""},
		{name: "word on another line", output: "socket: closed\nOperation not permitted", want: ""},
		{name: "read-only still plain", output: "touch /x: Read-only file system", want: plain},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := NewBash(t.TempDir(), sandboxShell{res: shell.Result{Output: tt.output, ExitCode: 1}})
			b.Sandbox = &SandboxInfo{Profile: "edit", Writable: []string{"/tmp"}, Network: false}
			res, err := b.Run(context.Background(), json.RawMessage(`{"command":"x"}`))
			if err != nil {
				t.Fatal(err)
			}
			want := tt.output + "\n[exit code 1]"
			if tt.want != "" {
				want += "\n" + tt.want
			}
			if !res.IsError || res.Content != want {
				t.Fatalf("content %q, want %q", res.Content, want)
			}
		})
	}
}

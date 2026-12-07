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

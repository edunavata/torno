package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/shell"
)

const sandboxNote = "sandbox: this command hit the edit sandbox limit (writable: /tmp/work, /tmp; network: off). Do not retry the same intent through another command."

// sandboxShell returns a fixed result, so tests can drive the note logic without running anything.
type sandboxShell struct{ res shell.Result }

func (s sandboxShell) Run(context.Context, shell.Cmd) (shell.Result, error) { return s.res, nil }

func TestBashSandboxNote(t *testing.T) {
	edit := &SandboxInfo{Profile: "edit", Writable: []string{"/tmp/work", "/tmp"}, Network: false}
	online := &SandboxInfo{Profile: "edit", Writable: []string{"/tmp/work", "/tmp"}, Network: true}
	onlineNote := strings.Replace(sandboxNote, "network: off", "network: on", 1)
	plainTestOutput := "--- FAIL: TestX (0.00s)\n    x_test.go:10: boom\nFAIL\tfoo\t0.1s"

	tests := []struct {
		name   string
		output string
		exit   int
		sb     *SandboxInfo
		want   string // "" means no note
	}{
		{name: "read-only file system", output: "bash: /etc/x: Read-only file system", exit: 1, sb: edit, want: sandboxNote},
		{name: "permission denied outside quoted", output: "mv: cannot create regular file '/etc/x': Permission denied", exit: 1, sb: edit, want: sandboxNote},
		{name: "permission denied outside unquoted", output: "bash: /etc/hosts: Permission denied", exit: 1, sb: edit, want: sandboxNote},
		{name: "permission denied inside writable path", output: "bash: /tmp/work/x: Permission denied", exit: 1, sb: edit, want: ""},
		{name: "permission denied inside parent writable path", output: "bash: /tmp/x/y: Permission denied", exit: 1, sb: edit, want: ""},
		{name: "permission denied without path", output: "Permission denied", exit: 1, sb: edit, want: ""},
		{name: "network unreachable", output: "curl: (7) Network is unreachable", exit: 6, sb: edit, want: sandboxNote},
		{name: "name resolution", output: "Temporary failure in name resolution", exit: 1, sb: edit, want: sandboxNote},
		{name: "could not resolve host", output: "curl: (6) Could not resolve host: example.com", exit: 6, sb: edit, want: sandboxNote},
		{name: "dial tcp", output: "dial tcp 93.184.216.34:443: connect: network is unreachable", exit: 1, sb: edit, want: sandboxNote},
		{name: "no such host", output: "getaddrinfo: no such host", exit: 1, sb: edit, want: sandboxNote},
		{name: "network failure with network on", output: "curl: (7) Network is unreachable", exit: 6, sb: online, want: ""},
		{name: "read-only file system with network on", output: "touch /x: Read-only file system", exit: 1, sb: online, want: onlineNote},
		{name: "multiple patterns", output: "touch /x: Read-only file system\ncurl: Network is unreachable", exit: 1, sb: edit, want: sandboxNote},
		{name: "plain test failure", output: plainTestOutput, exit: 1, sb: edit, want: ""},
		{name: "exit zero with matching output", output: "Read-only file system", exit: 0, sb: edit, want: ""},
		{name: "nil sandbox", output: "touch /x: Read-only file system", exit: 1, sb: nil, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := NewBash(t.TempDir(), sandboxShell{res: shell.Result{Output: tt.output, ExitCode: tt.exit}})
			b.Sandbox = tt.sb
			res, err := b.Run(context.Background(), json.RawMessage(`{"command":"x"}`))
			if err != nil {
				t.Fatal(err)
			}
			if tt.exit != 0 {
				if !res.IsError {
					t.Fatalf("got %+v; want IsError", res)
				}
				want := fmt.Sprintf("%s\n[exit code %d]", tt.output, tt.exit)
				if tt.want == "" {
					if res.Content != want {
						t.Fatalf("content %q, want %q", res.Content, want)
					}
				} else if res.Content != want+"\n"+tt.want {
					t.Fatalf("content %q, want %q", res.Content, want+"\n"+tt.want)
				}
				return
			}
			if res.IsError || res.Content != tt.output {
				t.Fatalf("got %+v; want plain output", res)
			}
		})
	}
}

func TestBashSandboxNoteAtMostOnce(t *testing.T) {
	b := NewBash(t.TempDir(), sandboxShell{res: shell.Result{
		Output:   "Read-only file system\nbash: /etc/x: Permission denied\nNetwork is unreachable",
		ExitCode: 1,
	}})
	b.Sandbox = &SandboxInfo{Profile: "plan", Writable: nil, Network: false}
	res, err := b.Run(context.Background(), json.RawMessage(`{"command":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(res.Content, "sandbox: "); n != 1 {
		t.Fatalf("got %d notes in %q, want 1", n, res.Content)
	}
	if !strings.Contains(res.Content, "hit the plan sandbox limit (writable: ; network: off)") {
		t.Fatalf("content %q", res.Content)
	}
}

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

package builtin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/shell"
)

// removedShell stands for a sandbox that removed protected paths the command
// created: it returns what the command did, with the removal in Result.Removed.
type removedShell struct {
	res shell.Result
	err error
}

func (r removedShell) Run(context.Context, shell.Cmd) (shell.Result, error) { return r.res, r.err }

// TestBashRemovedProtected checks that a command whose created protected paths
// were removed is an error result that says so, whether it succeeded, failed,
// timed out or was cancelled.
func TestBashRemovedProtected(t *testing.T) {
	removed := []string{"CLAUDE.md", ".github/workflows"}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name string
		ctx  context.Context
		sh   removedShell
		want string
	}{
		{"exit 0", context.Background(), removedShell{res: shell.Result{Output: "done"}}, "done"},
		{"exit 1", context.Background(), removedShell{res: shell.Result{Output: "bad", ExitCode: 1}}, "[exit code 1]"},
		{"timeout", context.Background(), removedShell{res: shell.Result{TimedOut: true}}, "timed out"},
		{"cancelled", cancelled, removedShell{err: context.Canceled}, "cancelled; the command may have partially run"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.sh.res.Removed = removed
			got, err := NewBash(t.TempDir(), tt.sh).Run(tt.ctx, json.RawMessage(`{"command":"x"}`))
			if err != nil || !got.IsError {
				t.Fatalf("got %+v, %v; want an error result", got, err)
			}
			for _, want := range []string{tt.want, "protected or denied path created by this command and removed: CLAUDE.md, .github/workflows", "do not retry"} {
				if !strings.Contains(got.Content, want) {
					t.Errorf("content %q does not contain %q", got.Content, want)
				}
			}
		})
	}
	// Nothing removed: the result is what it was.
	got, _ := NewBash(t.TempDir(), removedShell{res: shell.Result{Output: "ok"}}).Run(context.Background(), json.RawMessage(`{"command":"x"}`))
	if got.IsError || got.Content != "ok" {
		t.Errorf("got %+v, want a plain ok", got)
	}
}

package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/shell"
	"github.com/edunavata/torno/internal/tool"
)

const (
	defaultBashTimeout = 2 * time.Minute
	maxBashTimeout     = 10 * time.Minute
)

const bashSchema = `{"type":"object","properties":{"command":{"type":"string","description":"Command to run with bash -c"},"timeout":{"type":"integer","description":"Timeout in seconds (default 120, max 600)"}},"required":["command"]}`

// Bash runs a shell command through a shell.Shell.
type Bash struct {
	root string
	sh   shell.Shell
}

// NewBash returns a bash tool that runs every command in root.
func NewBash(root string, sh shell.Shell) *Bash { return &Bash{root: root, sh: sh} }

type bashInput struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

func (*Bash) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: "bash", Description: "Run a bash command; stdout and stderr are returned together. Every call starts fresh in the working directory: cd and exported variables do not persist between calls, so chain with && or use absolute paths. Stdin is closed (no interactive input). Output over ~30000 bytes keeps only head and tail. Default timeout 120s, max 600s; on timeout the whole process tree is killed.", Schema: json.RawMessage(bashSchema)}
}

func (*Bash) ReadOnly() bool { return false }

// PermissionKey is the raw command; the permission checker splits it.
func (*Bash) PermissionKey(input json.RawMessage) string {
	var in bashInput
	_ = json.Unmarshal(input, &in)
	return in.Command
}

func (b *Bash) Run(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var in bashInput
	if err := parse(input, &in); err != nil {
		return errResult("%v", err)
	}
	if in.Command == "" {
		return errResult("command is required")
	}
	timeout := defaultBashTimeout
	if in.Timeout > 0 {
		timeout = time.Duration(min(in.Timeout, int(maxBashTimeout/time.Second))) * time.Second // clamp first: the multiply overflows
	}
	res, err := b.sh.Run(ctx, shell.Cmd{Command: in.Command, Dir: b.root, Timeout: timeout})
	if err != nil {
		if ctx.Err() != nil {
			return tool.Result{Content: "cancelled; the command may have partially run", IsError: true}, nil
		}
		return errResult("%v", err)
	}
	switch {
	case res.TimedOut:
		return tool.Result{Content: fmt.Sprintf("%s\n[timed out after %s; process tree killed]", res.Output, timeout), IsError: true}, nil
	case res.ExitCode != 0:
		return tool.Result{Content: fmt.Sprintf("%s\n[exit code %d]", res.Output, res.ExitCode), IsError: true}, nil
	}
	return tool.Result{Content: res.Output}, nil
}

package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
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

// SandboxInfo describes the sandbox a bash command runs in. It is only used
// to explain a non-zero exit that the sandbox caused; a nil value never adds a note.
type SandboxInfo struct {
	Profile  string
	Writable []string // absolute paths the sandbox allows writing to, as the sandbox sees them (/tmp is the session scratch directory)
	Network  bool
	// Proxy is the egress proxy mode (D-061): no direct network, only the
	// destinations of network_allow through the proxy.
	Proxy bool
}

// Bash runs a shell command through a shell.Shell.
type Bash struct {
	root string
	sh   shell.Shell

	// Sandbox is optional: when set, failures caused by the sandbox are explained to the model.
	Sandbox *SandboxInfo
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
	// The sandbox removed protected paths the command created, even if it was
	// cancelled or failed: the model is told either way, and the call is an error.
	removed := shell.RemovedNote(res.Removed)
	if err != nil {
		msg := err.Error()
		if ctx.Err() != nil {
			msg = "cancelled; the command may have partially run"
		}
		if removed != "" {
			msg += "\n" + removed
		}
		return tool.Result{Content: msg, IsError: true}, nil
	}
	content := res.Output
	isError := false
	switch {
	case res.TimedOut:
		content = fmt.Sprintf("%s\n[timed out after %s; process tree killed]", res.Output, timeout)
		isError = true
	case res.ExitCode != 0:
		content = fmt.Sprintf("%s\n[exit code %d]", res.Output, res.ExitCode)
		if note := b.sandboxNote(res.Output); note != "" {
			content += "\n" + note
		}
		isError = true
	}
	if note := proxyDeniedNote(res.ProxyDenied); note != "" {
		content += "\n" + note
	}
	if removed != "" {
		content += "\n" + removed
		isError = true
	}
	return tool.Result{Content: content, IsError: isError}, nil
}

// proxyDeniedNote is the line a bash result carries, success or failure, when
// the egress proxy refused a destination (D-061): the command only saw a 403 or
// a failed connection, the allowlist lives in the user config, and local or
// private addresses are refused whatever that list says.
func proxyDeniedNote(denied []string) string {
	if len(denied) == 0 {
		return ""
	}
	const suffix = "; only hosts in network_allow (user config) are reachable, and local or private addresses are always refused"
	return "egress proxy refused: " + strings.Join(denied, "; ") + suffix
}

// sandboxNote returns one line explaining that the sandbox, not the command, caused
// the failure, or "" when Sandbox is unset or the output matches none of the limits.
func (b *Bash) sandboxNote(output string) string {
	s := b.Sandbox
	if s == nil || !s.hitLimit(output) {
		return ""
	}
	network := "off"
	switch {
	case s.Proxy:
		network = "through the allowlist proxy"
	case s.Network:
		network = "on"
	}
	note := fmt.Sprintf("sandbox: this command hit the %s sandbox limit (writable: %s; network: %s)",
		s.Profile, strings.Join(s.Writable, ", "), network)
	if s.seccomp(output) {
		note += "; unix sockets, io_uring, new namespaces and mount are blocked by the sandbox"
	}
	if s.Proxy && strings.Contains(output, noDNS) {
		note += "; there is no DNS inside the sandbox, clients must use HTTPS_PROXY"
	}
	return note + ". Do not retry the same intent through another command."
}

// seccompBlocked are the facilities the seccomp filter (internal/shell) refuses; a line
// naming one of them next to an EPERM or ENOSYS message is a sandbox limit.
var seccompBlocked = []string{"socket", "unix", "io_uring", "unshare", "setns", "mount", "pivot_root", "namespace", "clone"}

// seccompDenied reports whether line is a syscall the sandbox seccomp filter refused:
// EPERM ("Operation not permitted") or, for clone3, ENOSYS ("Function not implemented")
// together with the name of a blocked facility on the same line. A bare EPERM from
// anything else (chmod, for example) is not a sandbox limit.
func seccompDenied(line string) bool {
	l := strings.ToLower(line)
	if !strings.Contains(l, "operation not permitted") && !strings.Contains(l, "function not implemented") {
		return false
	}
	for _, w := range seccompBlocked {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

// seccomp reports whether any line of output is a seccomp denial.
func (s *SandboxInfo) seccomp(output string) bool {
	for line := range strings.SplitSeq(output, "\n") {
		if seccompDenied(line) {
			return true
		}
	}
	return false
}

// noDNS is the message curl prints when it cannot resolve a host: in proxy mode
// the sandbox has no resolver at all, so the client must use the proxy.
const noDNS = "Could not resolve host"

// networkFailures are the messages a sandbox without network produces; they are only
// explained when the sandbox really has no network.
var networkFailures = []string{
	"Network is unreachable",
	"Temporary failure in name resolution",
	noDNS,
	"dial tcp",
	"no such host",
}

func (s *SandboxInfo) hitLimit(output string) bool {
	if strings.Contains(output, "Read-only file system") {
		return true
	}
	for line := range strings.SplitSeq(output, "\n") {
		if p, ok := deniedPath(line); ok && !s.writable(p) {
			return true
		}
		if seccompDenied(line) {
			return true
		}
	}
	if !s.Network {
		for _, p := range networkFailures {
			if strings.Contains(output, p) {
				return true
			}
		}
	}
	return false
}

// deniedPath returns the path named by a "Permission denied" line, if one can be parsed.
func deniedPath(line string) (string, bool) {
	const marker = "Permission denied"
	i := strings.LastIndex(line, marker)
	if i < 0 {
		return "", false
	}
	rest := strings.TrimRight(line[:i], " \t")
	rest = strings.TrimSuffix(rest, ":")
	rest = strings.TrimRight(rest, " \t")
	if j := strings.LastIndexByte(rest, '\''); j >= 0 {
		// '<path>': Permission denied
		if k := strings.LastIndexByte(rest[:j], '\''); k >= 0 && j > k+1 {
			return rest[k+1 : j], true
		}
	}
	// <path>: Permission denied
	if j := strings.LastIndexAny(rest, " \t"); j >= 0 {
		rest = rest[j+1:]
	}
	if rest == "" {
		return "", false
	}
	return rest, true
}

// writable reports whether path is inside one of the sandbox writable paths.
func (s *SandboxInfo) writable(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	p := filepath.Clean(path)
	for _, w := range s.Writable {
		if !filepath.IsAbs(w) {
			continue
		}
		dir := filepath.Clean(w)
		if p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/") {
			return true
		}
	}
	return false
}

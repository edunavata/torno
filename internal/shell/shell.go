// Package shell runs commands. It is the extension point that an OS sandbox
// or another platform wraps.
package shell

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/edunavata/torno/internal/protect"
)

// MaxOutput is the most output bytes kept (head and tail) per command.
const MaxOutput = 30000

// Cmd is one command to run.
type Cmd struct {
	Command string
	Dir     string
	Timeout time.Duration // 0 means no timeout
	Env     []string      // extra KEY=VALUE entries on top of the inherited environment
	// Stream, when non-nil, receives stdout and stderr as they arrive, however
	// much there is; Result.Output stays empty. Nil keeps the capped copy.
	Stream io.Writer
	// ExtraFiles are inherited by the process as fds 3, 4, ... (as exec.Cmd).
	ExtraFiles []*os.File
}

// Result is the outcome of a command that ran.
type Result struct {
	Output   string // stdout and stderr interleaved, head and tail if huge
	ExitCode int    // -1 if killed by a signal
	TimedOut bool
	// ProxyDenied names the destinations the egress proxy refused for this
	// command (D-061), each "host:port: reason": at most five, with a final
	// "+N more" entry when the rest was omitted. Empty unless the command ran
	// in proxy mode and a CONNECT was refused.
	ProxyDenied []string
	// Removed names the protected paths, at any depth of the working directory,
	// and the paths an Edit or Write deny rule matches, that this command
	// created and the sandbox removed afterwards. A command must not create
	// them: the host would later run or load them, or the config forbids them.
	// An entry may carry a note in parentheses (could not be removed, moved).
	// Set even when the command was cancelled and Run returns an error.
	Removed []string
}

// RemovedNote is the text a caller shows when Result.Removed is not empty, or
// "" when it is.
func RemovedNote(removed []string) string {
	if len(removed) == 0 {
		return ""
	}
	return "protected or denied path created by this command and removed: " + strings.Join(removed, ", ") +
		" (an entry that says otherwise is still there). Protected paths (" + strings.Join(protect.Paths, ", ") +
		", at any depth) and paths a deny rule of the config matches are only ever created by the user: do not retry, and tell the user in your final answer if you needed one."
}

// PathDenies is what the sandbox asks of the path deny rules of the effective
// config (T285), implemented by permission.PathDenies: the shell does not import
// the permission layer. The paths are absolute. Read and Write say whether a Read
// or an Edit/Write rule matches the path; ReadWhole and WriteWhole whether one
// matches everything below the directory; ReadBelow whether a Read rule may
// match something below it. Every method may be called on a nil value of the
// implementation.
type PathDenies interface {
	HasRead() bool
	Read(path string) bool
	Write(path string) bool
	ReadWhole(dir string) bool
	WriteWhole(dir string) bool
	ReadBelow(dir string) bool
}

// noDenies is the PathDenies of a sandbox with no rules.
type noDenies struct{}

func (noDenies) HasRead() bool          { return false }
func (noDenies) Read(string) bool       { return false }
func (noDenies) Write(string) bool      { return false }
func (noDenies) ReadWhole(string) bool  { return false }
func (noDenies) WriteWhole(string) bool { return false }
func (noDenies) ReadBelow(string) bool  { return false }

// Shell executes commands.
type Shell interface {
	Run(ctx context.Context, c Cmd) (Result, error)
}

// alwaysStrip are exact names removed from the inherited environment: PGPASSWORD
// and MYSQL_PWD are secrets, CDPATH would change where the permission checker
// thinks a `cd` goes.
var alwaysStrip = []string{"PGPASSWORD", "MYSQL_PWD", "CDPATH"}

var secretSuffixes = []string{"_KEY", "_TOKEN", "_SECRET", "_PASSWORD", "_PASS", "_APIKEY", "_CREDENTIALS"}

// Local runs commands with bash on this machine. Secrets are removed from the
// inherited environment: the variables named in Strip, PGPASSWORD, MYSQL_PWD,
// CDPATH, any *_KEY, *_TOKEN, *_SECRET, *_PASSWORD, *_PASS, *_APIKEY,
// *_CREDENTIALS, and *_URL values containing credentials. With Allowlist that
// suffix heuristic is replaced by a stricter rule: only allowEnv and LC_* pass.
// Cmd.Env is added afterwards and is never filtered.
type Local struct {
	Strip     []string
	Allowlist bool
}

// allowEnv are the only inherited variables an Allowlist run passes on, besides
// LC_*: the process basics and the Go build settings that carry no secret
// (GOPROXY, GOAUTH, GOPRIVATE and the like are left out on purpose).
var allowEnv = []string{
	"PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "LANGUAGE", "TERM", "TZ", "TMPDIR", "CI", "NO_COLOR",
	"GOROOT", "GOPATH", "GOFLAGS", "GOOS", "GOARCH", "GOAMD64", "GOARM", "GOARM64", "GOEXPERIMENT",
	"GOTOOLCHAIN", "GOMAXPROCS", "GOGC", "GOMEMLIMIT", "GODEBUG", "CGO_ENABLED",
}

// environ returns base without secret variables.
func (l Local) environ(base []string) []string {
	out := make([]string, 0, len(base))
	for _, kv := range base {
		name, value, _ := strings.Cut(kv, "=")
		u := strings.ToUpper(name)
		if l.Allowlist {
			if (slices.Contains(allowEnv, name) || strings.HasPrefix(name, "LC_")) && !slices.Contains(l.Strip, name) {
				out = append(out, kv)
			}
			continue
		}
		if slices.Contains(l.Strip, name) || slices.Contains(alwaysStrip, u) || slices.ContainsFunc(secretSuffixes, func(s string) bool { return strings.HasSuffix(u, s) }) || (strings.HasSuffix(u, "_URL") && strings.Contains(value, "@")) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// capped keeps the first and last limit/2 bytes written, however much is written.
type capped struct {
	limit   int
	head    []byte
	tail    []byte // ring of the last limit/2 bytes once full
	pos     int    // next write index in tail when full
	dropped int
}

func (w *capped) Write(p []byte) (int, error) {
	n, half := len(p), w.limit/2
	if room := half - len(w.head); room > 0 {
		k := min(room, len(p))
		w.head = append(w.head, p[:k]...)
		p = p[k:]
	}
	for len(p) > 0 {
		if len(w.tail) < half {
			k := min(half-len(w.tail), len(p))
			w.tail = append(w.tail, p[:k]...)
			p = p[k:]
			continue
		}
		k := min(half-w.pos, len(p))
		copy(w.tail[w.pos:], p[:k])
		w.dropped += k
		w.pos = (w.pos + k) % half
		p = p[k:]
	}
	return n, nil
}

func (w *capped) String() string {
	var b bytes.Buffer
	b.Write(w.head)
	if w.dropped > 0 {
		fmt.Fprintf(&b, "\n[truncated: %d bytes omitted from the middle]\n", w.dropped)
	}
	b.Write(w.tail[w.pos:])
	b.Write(w.tail[:w.pos])
	return b.String()
}

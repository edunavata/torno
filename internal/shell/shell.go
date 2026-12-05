// Package shell runs commands. It is the extension point that an OS sandbox
// or another platform wraps.
package shell

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// MaxOutput is the most output bytes kept (head and tail) per command.
const MaxOutput = 30000

// Cmd is one command to run.
type Cmd struct {
	Command string
	Dir     string
	Timeout time.Duration // 0 means no timeout
	Env     []string      // extra KEY=VALUE entries on top of the inherited environment
}

// Result is the outcome of a command that ran.
type Result struct {
	Output   string // stdout and stderr interleaved, head and tail if huge
	ExitCode int    // -1 if killed by a signal
	TimedOut bool
}

// Shell executes commands.
type Shell interface {
	Run(ctx context.Context, c Cmd) (Result, error)
}

// Local runs commands with bash on this machine. Secrets are removed from the
// inherited environment: the variables named in Strip plus any *_KEY, *_TOKEN,
// *_SECRET, *_PASSWORD, *_PASS, and *_URL values containing credentials. Cmd.Env
// is added afterwards and is never filtered.
type Local struct {
	Strip []string
}

// environ returns base without secret variables.
func (l Local) environ(base []string) []string {
	out := make([]string, 0, len(base))
	for _, kv := range base {
		name, value, _ := strings.Cut(kv, "=")
		u := strings.ToUpper(name)
		if slices.Contains(l.Strip, name) || strings.HasSuffix(u, "_KEY") || strings.HasSuffix(u, "_TOKEN") || strings.HasSuffix(u, "_SECRET") || strings.HasSuffix(u, "_PASSWORD") || strings.HasSuffix(u, "_PASS") || (strings.HasSuffix(u, "_URL") && strings.Contains(value, "@")) {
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

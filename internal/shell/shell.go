// Package shell runs commands. It is the extension point that an OS sandbox
// or another platform wraps.
package shell

import (
	"bytes"
	"context"
	"fmt"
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

// Local runs commands with bash on this machine.
type Local struct{}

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

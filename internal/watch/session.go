package watch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/session"
)

// thinkingLines is how many reasoning lines short mode shows.
func thinkingLines(m ThinkingMode) int {
	if m == ThinkingFull {
		return 0
	}
	return 4
}

// sessionRender turns session lines into human blocks and keeps the numbers
// the status line needs.
type sessionRender struct {
	w        io.Writer
	p        painter
	thinking ThinkingMode
	tty      bool
	home     string

	start     time.Time
	started   bool
	turn      int
	cost      float64
	lastTool  string
	statusOut bool
}

func newSessionRender(w io.Writer, opt Options) *sessionRender {
	return &sessionRender{
		w:        w,
		p:        painter{color: opt.Color},
		thinking: opt.thinking(),
		tty:      opt.TTY,
		home:     opt.home(),
	}
}

// render writes the block for one line. Unknown line types are ignored.
func (r *sessionRender) render(l session.Line) {
	if !r.started {
		// Elapsed is measured since the session's first line was written; a
		// line without a timestamp falls back to now.
		r.start = l.Time
		if r.start.IsZero() {
			r.start = time.Now()
		}
		r.started = true
	}
	switch l.Type {
	case session.TypeMeta:
		var m session.Meta
		if json.Unmarshal(l.Data, &m) == nil {
			r.header(m)
		}
	case session.TypeMessage:
		var m llm.Message
		if json.Unmarshal(l.Data, &m) == nil {
			r.message(m)
		}
	case session.TypeCompaction:
		var c session.Compaction
		if json.Unmarshal(l.Data, &c) == nil {
			r.compaction(c)
		}
	case session.TypeUsage:
		var u session.Usage
		if json.Unmarshal(l.Data, &u) == nil {
			r.usage(u)
		}
	case session.TypeEnd:
		var e session.End
		if json.Unmarshal(l.Data, &e) == nil {
			r.end(e)
		}
	}
}

func (r *sessionRender) header(m session.Meta) {
	r.block()
	fmt.Fprintf(r.w, "model: %s\n", m.Model)
	fmt.Fprintf(r.w, "cwd: %s\n", shortenPath(m.CWD, r.home))
	fmt.Fprintf(r.w, "torno: %s\n", m.Torno)
}

func (r *sessionRender) message(m llm.Message) {
	switch m.Role {
	case llm.RoleUser:
		r.user(m)
	case llm.RoleAssistant:
		r.assistant(m)
	case llm.RoleTool:
		r.tool(m)
	default:
		return
	}
	r.statusIfTTY()
}

func (r *sessionRender) user(m llm.Message) {
	r.block()
	ls, extra := head(m.Content, 3)
	blockLines(r.w, "user: ", ls)
	if extra > 0 {
		fmt.Fprintf(r.w, "(+%d lines)\n", extra)
	}
}

func (r *sessionRender) assistant(m llm.Message) {
	r.block()
	if m.Reasoning != "" && r.thinking != ThinkingOff {
		r.reasoning(m.Reasoning)
	}
	if m.Content != "" {
		blockLines(r.w, "assistant: ", splitLines(m.Content))
	}
	for _, c := range m.ToolCalls {
		fmt.Fprintf(r.w, "%s %s(%s)\n", r.p.dim("→"), c.Name, toolSummary(c))
		r.lastTool = c.Name
	}
}

func (r *sessionRender) reasoning(s string) {
	var (
		ls    []string
		extra int
	)
	if r.thinking == ThinkingFull {
		ls = splitLines(s)
	} else {
		ls, extra = head(s, thinkingLines(r.thinking))
	}
	for i, l := range ls {
		if i == 0 {
			fmt.Fprint(r.w, r.p.dim("thinking: "), r.p.dim(l), "\n")
			continue
		}
		fmt.Fprint(r.w, strings.Repeat(" ", len("thinking: ")), r.p.dim(l), "\n")
	}
	if extra > 0 {
		fmt.Fprintf(r.w, "(+%d lines)\n", extra)
	}
}

func (r *sessionRender) tool(m llm.Message) {
	r.block()
	mark := r.p.green("✓")
	if m.IsError {
		mark = r.p.red("✗")
	}
	tag := ""
	if m.Denied {
		tag = " denied"
	}
	ls, extra := head(m.Content, 3)
	if len(ls) == 0 {
		fmt.Fprintf(r.w, "%s%s\n", mark, tag)
		return
	}
	fmt.Fprintf(r.w, "%s%s %s\n", mark, tag, ls[0])
	for _, l := range ls[1:] {
		fmt.Fprintf(r.w, "   %s\n", l)
	}
	if extra > 0 {
		fmt.Fprintf(r.w, "(+%d lines)\n", extra)
	}
}

func (r *sessionRender) compaction(c session.Compaction) {
	r.block()
	fmt.Fprintf(r.w, "compaction: %d chars\n", len(c.Summary))
}

func (r *sessionRender) usage(u session.Usage) {
	r.turn = u.Turn
	r.cost += u.CostUSD
	r.statusIfTTY()
}

func (r *sessionRender) end(e session.End) {
	r.block()
	fmt.Fprintf(r.w, "end: reason=%s turns=%d cost=$%.4f tokens in=%d out=%d cached=%d denials=%d tool_errors=%d\n",
		e.Reason, e.Turns, e.CostUSD, e.InputTokens, e.OutputTokens, e.CachedTokens, e.Denials, e.ToolErrors)
}

// statusLine is the running status: turn, cost so far, elapsed and last tool.
func (r *sessionRender) statusLine() string {
	parts := []string{
		fmt.Sprintf("turn %d", r.turn),
		fmt.Sprintf("$%.4f", r.cost),
	}
	if !r.start.IsZero() {
		parts = append(parts, age(time.Since(r.start)))
	}
	if r.lastTool != "" {
		parts = append(parts, "last: "+r.lastTool)
	}
	return "[" + strings.Join(parts, " · ") + "]"
}

// block clears the in-place status before any real line is written.
func (r *sessionRender) block() { r.clearStatus() }

func (r *sessionRender) statusIfTTY() {
	if r.tty {
		r.drawStatus()
	}
}

func (r *sessionRender) drawStatus() {
	fmt.Fprint(r.w, "\r\033[K", r.statusLine())
	r.statusOut = true
}

func (r *sessionRender) clearStatus() {
	if r.statusOut {
		fmt.Fprint(r.w, "\r\033[K")
		r.statusOut = false
	}
}

// finish puts the running status on its own line: in place on a terminal, once
// at the end otherwise.
func (r *sessionRender) finish() {
	if r.tty {
		r.drawStatus()
		fmt.Fprint(r.w, "\n")
		return
	}
	if r.started {
		fmt.Fprintln(r.w, r.statusLine())
	}
}

// Show opens path O_RDONLY, renders the session so far and, when it is active
// and --no-follow is not set, follows it, polling for appended complete lines,
// until an end line appears or ctx is done.
func Show(ctx context.Context, w io.Writer, path string, opt Options) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open session: %w", err)
	}
	defer f.Close()

	r := newSessionRender(w, opt)
	var buf []byte
	following := false
	tmp := make([]byte, 32<<10)
	for {
		for {
			n, err := f.Read(tmp)
			if n > 0 {
				buf = append(buf, tmp[:n]...)
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return fmt.Errorf("read session: %w", err)
			}
			if n == 0 {
				break
			}
		}
		ended, err := renderLines(r, &buf)
		if err != nil {
			return err
		}
		if ended || opt.NoFollow {
			r.finish()
			return nil
		}
		if !following {
			active, _, _ := sessionActive(path)
			if !active {
				r.finish()
				return nil
			}
			following = true
		}
		select {
		case <-ctx.Done():
			r.finish()
			return nil
		case <-time.After(opt.poll()):
		}
	}
}

// renderLines drains every complete line out of buf and returns whether an end
// line was among them.
func renderLines(r *sessionRender, buf *[]byte) (bool, error) {
	ended := false
	for {
		i := bytes.IndexByte(*buf, '\n')
		if i < 0 {
			break
		}
		line := bytes.TrimSpace((*buf)[:i])
		*buf = (*buf)[i+1:]
		if len(line) == 0 {
			continue
		}
		var l session.Line
		if err := json.Unmarshal(line, &l); err != nil {
			continue // a line that does not decode is ignored
		}
		r.render(l)
		if l.Type == session.TypeEnd {
			ended = true
		}
	}
	return ended, nil
}

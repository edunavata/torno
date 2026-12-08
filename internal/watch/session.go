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

	start      time.Time
	started    bool
	headerDone bool
	endShown   bool
	turn       int
	cost       float64
	lastTool   string
	statusOut  bool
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
		// The meta line is the session header, already printed by header.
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

// header writes the block that opens the session: the title of the first user
// message, the model, the cwd, the started time and, for a finished session,
// the end line. It sees every line read so far, so it can wait for the first
// message, and does nothing once written; a session without a meta line has no
// header.
func (r *sessionRender) header(lines []session.Line) {
	if r.headerDone {
		return
	}
	var (
		meta  session.Meta
		have  bool
		title string
		end   *session.End
		start time.Time
		endAt time.Time
	)
	for _, l := range lines {
		if start.IsZero() && !l.Time.IsZero() {
			start = l.Time
		}
		switch l.Type {
		case session.TypeMeta:
			if !have {
				if json.Unmarshal(l.Data, &meta) == nil {
					have = true
				}
			}
		case session.TypeMessage:
			var m llm.Message
			if title == "" && json.Unmarshal(l.Data, &m) == nil && m.Role == llm.RoleUser {
				title = titleOf(m.Content)
			}
		case session.TypeEnd:
			var e session.End
			if json.Unmarshal(l.Data, &e) == nil {
				end, endAt = &e, l.Time
			}
		}
	}
	if !have {
		return
	}
	r.headerDone = true
	fmt.Fprintf(r.w, "title: %s\n", title)
	fmt.Fprintf(r.w, "model: %s\n", meta.Model)
	fmt.Fprintf(r.w, "cwd: %s\n", shortenPath(meta.CWD, r.home))
	if !start.IsZero() {
		fmt.Fprintf(r.w, "started: %s\n", start.Format(time.RFC3339))
	}
	if end != nil {
		fmt.Fprintln(r.w, endLine(*end, start, endAt))
		r.endShown = true
	}
}

// endLine is the header line of a finished session: why it ended, how many
// turns it took, what it cost and how long it ran.
func endLine(e session.End, start, end time.Time) string {
	line := fmt.Sprintf("end: reason=%s turns=%d cost=$%.4f", e.Reason, e.Turns, e.CostUSD)
	if !start.IsZero() && !end.IsZero() && !end.Before(start) {
		line += fmt.Sprintf(" duration=%s", age(end.Sub(start)))
	}
	return line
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
	if r.endShown {
		return // already in the header
	}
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
	if err := readAll(f, &buf); err != nil {
		return fmt.Errorf("read session: %w", err)
	}
	lines, ended := drainLines(&buf)
	r.header(lines)
	for _, l := range lines {
		r.render(l)
	}
	if ended || opt.NoFollow {
		r.finish()
		return nil
	}
	// The first read may not have caught the meta line yet: remember every line
	// so the header can be written as soon as it appears.
	all := lines
	active, _, _ := sessionActive(path)
	if !active {
		r.finish()
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			r.finish()
			return nil
		case <-time.After(opt.poll()):
		}
		if err := readAll(f, &buf); err != nil {
			return fmt.Errorf("read session: %w", err)
		}
		lines, ended := drainLines(&buf)
		if !r.headerDone {
			all = append(all, lines...)
			r.header(all)
		}
		for _, l := range lines {
			r.render(l)
		}
		if ended {
			r.finish()
			return nil
		}
	}
}

// readAll reads f to EOF, appending what it read to buf.
func readAll(f *os.File, buf *[]byte) error {
	tmp := make([]byte, 32<<10)
	for {
		n, err := f.Read(tmp)
		if n > 0 {
			*buf = append(*buf, tmp[:n]...)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if n == 0 {
			return nil
		}
	}
}

// drainLines removes and returns the complete lines of buf, leaving any partial
// line behind, and whether one of them was an end line.
func drainLines(buf *[]byte) ([]session.Line, bool) {
	var (
		lines []session.Line
		ended bool
	)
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
		lines = append(lines, l)
		if l.Type == session.TypeEnd {
			ended = true
		}
	}
	return lines, ended
}

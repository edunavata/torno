package watch

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/edunavata/torno/internal/llm"
)

// toolStat is what the result's tool_calls map holds per tool.
type toolStat struct {
	Calls  int `json:"calls"`
	Errors int `json:"errors"`
}

// streamEvent is one stream-json line. Every field of every type lives here;
// unknown fields and unknown types are ignored, as the contract says.
type streamEvent struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Text    string `json:"text"`

	Call      *llm.ToolCall   `json:"call"`
	Result    json.RawMessage `json:"result"`
	Denied    bool            `json:"denied"`
	Usage     *llm.Usage      `json:"usage"`
	Before    int             `json:"before"`
	After     int             `json:"after"`
	Attempt   int             `json:"attempt"`
	WaitMS    int64           `json:"wait_ms"`
	Discarded bool            `json:"discarded"`
	Error     string          `json:"error"`
	From      string          `json:"from"`
	To        string          `json:"to"`
	Reason    string          `json:"reason"`

	// system
	Model        string `json:"model"`
	Cwd          string `json:"cwd"`
	TornoVersion string `json:"torno_version"`

	// result
	IsError        bool                `json:"is_error"`
	NumTurns       int                 `json:"num_turns"`
	NumDenials     int                 `json:"num_denials"`
	NumCompactions int                 `json:"num_compactions"`
	DurationMS     int64               `json:"duration_ms"`
	ModelMS        int64               `json:"model_ms"`
	ToolMS         int64               `json:"tool_ms"`
	NumToolCalls   int                 `json:"num_tool_calls"`
	NumToolErrors  int                 `json:"num_tool_errors"`
	ToolCalls      map[string]toolStat `json:"tool_calls"`
	NumRetries     int                 `json:"num_retries"`
	ModelFallback  string              `json:"model_fallback"`
	BudgetNote     bool                `json:"budget_note"`
	CostUSD        float64             `json:"total_cost_usd"`
	SessionID      string              `json:"session_id"`
	SessionPath    string              `json:"session_path"`
}

// toolOutput is the result payload of a tool_result event.
type toolOutput struct {
	Content string `json:"content"`
	IsError bool   `json:"is_error"`
}

// streamRender renders stream-json events live.
type streamRender struct {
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

	text      *lineStream
	reasoning *lineStream
}

func newStreamRender(w io.Writer, opt Options) *streamRender {
	return &streamRender{
		w:        w,
		p:        painter{color: opt.Color},
		thinking: opt.thinking(),
		tty:      opt.TTY,
		home:     opt.home(),
	}
}

// render writes the block for one event. Unknown types are ignored.
func (s *streamRender) render(e *streamEvent) {
	s.mark()
	switch e.Type {
	case "system":
		s.system(e)
	case "text_delta":
		s.textDelta(e.Text)
	case "reasoning_delta":
		s.reasoningDelta(e.Text)
	case "tool_call_start":
		if e.Call != nil {
			s.toolCallStart(e.Call)
		}
	case "tool_result":
		s.toolResult(e)
	case "usage_update":
		if e.Usage != nil {
			s.usage(*e.Usage)
		}
	case "compacted":
		s.line(fmt.Sprintf("compacted: %d → %d tokens", e.Before, e.After))
	case "retry":
		s.line(s.withError(fmt.Sprintf("retry: attempt %d, wait %dms", e.Attempt, e.WaitMS), e.Error))
	case "model_fallback":
		s.line(s.withError(fmt.Sprintf("model fallback: %s → %s", e.From, e.To), e.Error))
	case "permission_request":
		s.permission(e)
	case "error":
		s.line("error: " + e.Error)
	case "result":
		s.result(e)
	}
}

func (s *streamRender) mark() {
	if !s.started {
		s.start, s.started = time.Now(), true
	}
}

// system renders the opening header with the session's model, cwd and version.
func (s *streamRender) system(e *streamEvent) {
	s.flushBlocks()
	fmt.Fprintf(s.w, "model: %s\n", e.Model)
	fmt.Fprintf(s.w, "cwd: %s\n", shortenPath(e.Cwd, s.home))
	fmt.Fprintf(s.w, "torno: %s\n", e.TornoVersion)
}

// textDelta streams the answer as it comes.
func (s *streamRender) textDelta(text string) {
	if s.reasoning != nil {
		s.reasoning.flush()
		s.reasoning = nil
	}
	if text == "" {
		return
	}
	if s.text == nil {
		s.text = newLineStream(s.w, identity, 0)
	}
	s.text.write(text)
}

// reasoningDelta streams the model's reasoning, dimmed and, unless --thinking
// full, cut to four lines.
func (s *streamRender) reasoningDelta(text string) {
	if s.thinking == ThinkingOff || text == "" {
		return
	}
	if s.text != nil {
		s.text.flush()
		s.text = nil
	}
	if s.reasoning == nil {
		s.reasoning = newLineStream(s.w, s.p.dim, thinkingLines(s.thinking))
	}
	s.reasoning.write(text)
}

func (s *streamRender) toolCallStart(c *llm.ToolCall) {
	s.flushBlocks()
	s.line(fmt.Sprintf("%s %s(%s)", s.p.dim("→"), c.Name, toolSummary(*c)))
	s.lastTool = c.Name
}

func (s *streamRender) toolResult(e *streamEvent) {
	s.flushBlocks()
	mark := s.p.green("✓")
	var out toolOutput
	if len(e.Result) > 0 && json.Unmarshal(e.Result, &out) == nil && out.IsError {
		mark = s.p.red("✗")
	}
	tag := ""
	if e.Denied {
		tag = " denied"
	}
	ls, extra := head(out.Content, 3)
	if len(ls) == 0 {
		s.line(mark + tag)
		return
	}
	fmt.Fprintf(s.w, "%s%s %s\n", mark, tag, ls[0])
	for _, l := range ls[1:] {
		fmt.Fprintf(s.w, "   %s\n", l)
	}
	if extra > 0 {
		fmt.Fprintf(s.w, "(+%d lines)\n", extra)
	}
}

func (s *streamRender) usage(u llm.Usage) {
	s.turn++
	s.cost += u.CostUSD
	s.statusIfTTY()
}

func (s *streamRender) permission(e *streamEvent) {
	s.flushBlocks()
	call := ""
	if e.Call != nil {
		call = fmt.Sprintf("%s(%s)", e.Call.Name, toolSummary(*e.Call))
	}
	msg := "permission: " + call
	if e.Reason != "" {
		msg += " reason=" + e.Reason
	}
	s.line(msg)
}

// result renders the final object with the run metrics (T196) and the tokens.
func (s *streamRender) result(e *streamEvent) {
	s.flushBlocks()
	var usage llm.Usage
	if e.Usage != nil {
		usage = *e.Usage
	}
	fmt.Fprintf(s.w, "result: subtype=%s is_error=%t turns=%d cost=$%.4f tokens in=%d out=%d cached=%d denials=%d tool_errors=%d\n",
		e.Subtype, e.IsError, e.NumTurns, e.CostUSD, usage.InputTokens, usage.OutputTokens,
		usage.CachedTokens, e.NumDenials, e.NumToolErrors)
	if e.IsError && e.Error != "" {
		fmt.Fprintf(s.w, "error: %s\n", e.Error)
	}
	fmt.Fprintf(s.w, "metrics: model_ms=%d tool_ms=%d tool_calls=%d retries=%d fallback=%q\n",
		e.ModelMS, e.ToolMS, e.NumToolCalls, e.NumRetries, e.ModelFallback)
	if len(e.ToolCalls) > 0 {
		names := make([]string, 0, len(e.ToolCalls))
		for name := range e.ToolCalls {
			names = append(names, name)
		}
		sort.Strings(names)
		parts := make([]string, 0, len(names))
		for _, name := range names {
			st := e.ToolCalls[name]
			parts = append(parts, fmt.Sprintf("%s %d/%d", name, st.Calls, st.Errors))
		}
		fmt.Fprintf(s.w, "tools: %s\n", strings.Join(parts, ", "))
	}
	s.cost = e.CostUSD
	s.turn = e.NumTurns
}

// line writes a plain block line, clearing any in-place status first.
func (s *streamRender) line(msg string) {
	s.flushBlocks()
	s.clearStatus()
	fmt.Fprintln(s.w, msg)
}

// withError appends the event's error to a message.
func (s *streamRender) withError(msg, err string) string {
	if err == "" {
		return msg
	}
	return msg + ": " + err
}

// identity is the text style of a stream that is not styled.
func identity(s string) string { return s }

// flushBlocks ends any text or reasoning block in progress.
func (s *streamRender) flushBlocks() {
	if s.reasoning != nil {
		s.reasoning.flush()
		s.reasoning = nil
	}
	if s.text != nil {
		s.text.flush()
		s.text = nil
	}
}

func (s *streamRender) statusLine() string {
	parts := []string{
		fmt.Sprintf("turn %d", s.turn),
		fmt.Sprintf("$%.4f", s.cost),
	}
	if !s.start.IsZero() {
		parts = append(parts, age(time.Since(s.start)))
	}
	if s.lastTool != "" {
		parts = append(parts, "last: "+s.lastTool)
	}
	return "[" + strings.Join(parts, " · ") + "]"
}

func (s *streamRender) statusIfTTY() {
	if s.tty {
		fmt.Fprint(s.w, "\r\033[K", s.statusLine())
		s.statusOut = true
	}
}

func (s *streamRender) clearStatus() {
	if s.statusOut {
		fmt.Fprint(s.w, "\r\033[K")
		s.statusOut = false
	}
}

// finish prints the running status on its own line when the output is not a
// terminal (on one it was already redrawn in place).
func (s *streamRender) finish() {
	s.flushBlocks()
	if s.tty {
		s.clearStatus()
		return
	}
	if s.started {
		fmt.Fprintln(s.w, s.statusLine())
	}
}

// Stream reads stream-json from r and renders it live. It returns 0 when the
// final result is not an error, 1 when it is, and 2 when the stream ends
// without a result.
func Stream(r io.Reader, w io.Writer, opt Options) (int, error) {
	sr := newStreamRender(w, opt)
	br := bufio.NewReader(r)
	var resultSeen, isError bool
	for {
		line, err := br.ReadBytes('\n')
		if b := bytes.TrimSpace(line); len(b) > 0 {
			var e streamEvent
			if json.Unmarshal(b, &e) == nil {
				if e.Type == "result" {
					resultSeen, isError = true, e.IsError
				}
				sr.render(&e)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return 0, fmt.Errorf("read stream: %w", err)
		}
	}
	sr.finish()
	switch {
	case !resultSeen:
		return 2, nil
	case isError:
		return 1, nil
	default:
		return 0, nil
	}
}

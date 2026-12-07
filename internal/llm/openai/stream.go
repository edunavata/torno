package openai

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/edunavata/torno/internal/llm"
)

// idleBody closes the body when no data arrives within d, so a blocked Read
// returns and reports errIdle. A read that returns data re-arms the timer.
type idleBody struct {
	io.ReadCloser
	d    time.Duration
	idle atomic.Bool

	mu     sync.Mutex
	timer  *time.Timer
	closed bool
}

var errIdle = errors.New("stream idle: no data received")

func newIdleBody(body io.ReadCloser, d time.Duration) *idleBody {
	b := &idleBody{ReadCloser: body, d: d}
	b.timer = time.AfterFunc(d, func() {
		b.idle.Store(true) // before Close, so the failed Read sees it
		body.Close()
	})
	return b
}

func (b *idleBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && b.idle.Load() {
		return n, fmt.Errorf("%w for %s", errIdle, b.d)
	}
	if n > 0 {
		b.mu.Lock()
		if !b.closed {
			b.timer.Reset(b.d)
		}
		b.mu.Unlock()
	}
	return n, err
}

func (b *idleBody) Close() error {
	b.mu.Lock()
	b.closed = true
	b.timer.Stop()
	b.mu.Unlock()
	return b.ReadCloser.Close()
}

type partialCall struct {
	id, name string
	args     strings.Builder
}

// stream decodes an SSE body into llm.Chunks. Not safe for concurrent use.
type stream struct {
	ctx  context.Context
	body io.ReadCloser
	r    *bufio.Reader
	// contentType is the Content-Type of the 200 response, named in the error of
	// a body that turns out not to be an event stream.
	contentType string

	queue     []llm.Chunk
	calls     map[int]*partialCall
	hadCalls  bool
	finish    string
	sawFinish bool
	sawLine   bool // a non-empty line was read, so the first one was checked
	usage     *llm.Usage
	done      bool
	err       error
}

func newStream(ctx context.Context, body io.ReadCloser, contentType string) *stream {
	return &stream{ctx: ctx, body: body, r: bufio.NewReader(body), contentType: contentType, calls: map[int]*partialCall{}}
}

func (s *stream) Close() error { return s.body.Close() }

func (s *stream) Next() (llm.Chunk, error) {
	for {
		if len(s.queue) > 0 {
			c := s.queue[0]
			s.queue = s.queue[1:]
			return c, nil
		}
		if s.err != nil {
			return llm.Chunk{}, s.err
		}
		if s.done {
			return llm.Chunk{}, io.EOF
		}
		s.advance()
	}
}

// advance reads one line and updates state.
func (s *stream) advance() {
	line, err := s.r.ReadString('\n')
	if line != "" {
		s.handleLine(strings.TrimRight(line, "\r\n"))
	}
	if err == nil || s.err != nil || s.done {
		return
	}
	switch {
	case s.ctx.Err() != nil:
		s.err = fmt.Errorf("read stream: %w", s.ctx.Err())
	case errors.Is(err, io.EOF):
		s.end()
	default:
		s.err = &llm.StreamError{Retryable: true, Err: fmt.Errorf("read: %w", err)}
	}
}

func (s *stream) handleLine(line string) {
	if line == "" { // blank lines separate events
		return
	}
	if !s.sawLine { // the first line tells an event stream from a plain body
		s.sawLine = true
		// Only a response that does not declare an event stream is judged by its
		// first line: a declared one is parsed as an event stream, whatever it
		// starts with.
		if s.contentType != "" && !isSSEContentType(s.contentType) && !isSSELine(line) {
			s.err = s.notSSE()
			return
		}
	}
	data, ok := strings.CutPrefix(line, "data:")
	if !ok { // ":" keep-alives, event:/id: fields
		return
	}
	data = strings.TrimSpace(data)
	if data == "[DONE]" {
		s.end()
		return
	}
	var sc streamChunk
	if err := json.Unmarshal([]byte(data), &sc); err != nil {
		s.err = &llm.StreamError{Retryable: true, Err: fmt.Errorf("invalid JSON chunk: %w", err)}
		return
	}
	if sc.Error != nil {
		var code int
		_ = json.Unmarshal(sc.Error.Code, &code)
		pe := classifyBody(code, sc.Error)
		s.err = &llm.StreamError{Retryable: pe.Kind != llm.KindFatal, Err: pe}
		return
	}
	if sc.Usage != nil {
		u := sc.Usage
		s.usage = &llm.Usage{
			InputTokens:      u.PromptTokens,
			OutputTokens:     u.CompletionTokens,
			CachedTokens:     u.PromptTokensDetails.CachedTokens,
			CacheWriteTokens: u.PromptTokensDetails.CacheWriteTokens,
			ReasoningTokens:  u.CompletionTokensDetails.ReasoningTokens,
			CostUSD:          u.Cost,
		}
	}
	if len(sc.Choices) == 0 {
		return
	}
	ch := sc.Choices[0]
	d := ch.Delta
	c := llm.Chunk{Text: d.Content, Reasoning: d.Reasoning}
	if len(d.ReasoningDetails) > 0 && string(d.ReasoningDetails) != "null" {
		c.ProviderData = d.ReasoningDetails
	}
	if c.Text != "" || c.Reasoning != "" || c.ProviderData != nil {
		s.queue = append(s.queue, c)
	}
	for _, tc := range d.ToolCalls {
		p := s.calls[tc.Index]
		if p == nil {
			p = &partialCall{}
			s.calls[tc.Index] = p
		}
		if tc.ID != "" {
			p.id = tc.ID
		}
		if tc.Function.Name != "" {
			p.name = tc.Function.Name
		}
		p.args.WriteString(tc.Function.Arguments)
	}
	if ch.FinishReason != nil && *ch.FinishReason != "" {
		s.flushCalls()
		s.finish = s.normalize(*ch.FinishReason)
		s.sawFinish = true
		if s.finish == llm.FinishError {
			s.err = &llm.StreamError{Retryable: true, Err: errors.New("provider finished with error")}
		}
		if *ch.FinishReason == "content_filter" { // the same prompt would be blocked again
			s.err = &llm.StreamError{Err: errors.New("response blocked by the provider's content filter")}
		}
	}
}

// flushCalls emits the accumulated tool calls, one Chunk each, ordered by index.
func (s *stream) flushCalls() {
	idx := make([]int, 0, len(s.calls))
	for i := range s.calls {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	for _, i := range idx {
		p := s.calls[i]
		id := p.id
		if id == "" {
			id = newCallID()
		}
		in, bad := toInput(p.args.String())
		s.queue = append(s.queue, llm.Chunk{ToolCall: &llm.ToolCall{ID: id, Name: p.name, Input: in, Malformed: bad}})
		s.hadCalls = true
	}
	clear(s.calls)
}

// end finishes the stream. A stream that never reported a finish reason was cut short.
func (s *stream) end() {
	if !s.sawFinish {
		s.err = s.truncated()
		return
	}
	s.flushCalls() // calls that arrived after finish_reason
	if s.hadCalls && s.finish == llm.FinishStop {
		s.finish = llm.FinishToolCalls
	}
	s.queue = append(s.queue, llm.Chunk{FinishReason: s.finish, Usage: s.usage})
	s.done = true
}

// truncated is the error of a stream that ended without a finish reason. A 200
// body that carried no line at all and is not declared as an event stream is not
// a cut-short stream but another kind of answer: the provider ignored
// stream = true, or a proxy replaced the response.
func (s *stream) truncated() error {
	if !s.sawLine && s.contentType != "" && !isSSEContentType(s.contentType) {
		return s.notSSE()
	}
	return &llm.StreamError{Retryable: true, Err: io.ErrUnexpectedEOF}
}

// notSSE is the failure of a 200 response whose body is not an event stream.
// Retryable, like the truncated stream it used to look like.
func (s *stream) notSSE() error {
	msg := "expected an SSE stream"
	if s.contentType != "" {
		msg = fmt.Sprintf("%s, got Content-Type %q", msg, s.contentType)
	}
	return &llm.StreamError{Retryable: true, Err: fmt.Errorf("%s: %w", msg, io.ErrUnexpectedEOF)}
}

// isSSELine reports whether a line can start an event stream: a data, event, id
// or retry field (with or without a colon, which the spec allows) or a comment,
// the ":" keep-alive.
func isSSELine(line string) bool {
	if strings.HasPrefix(line, ":") {
		return true
	}
	name, _, _ := strings.Cut(line, ":")
	switch strings.TrimSpace(name) {
	case "data", "event", "id", "retry":
		return true
	}
	return false
}

// isSSEContentType reports whether ct declares an event stream. A charset or
// other parameter is ignored.
func isSSEContentType(ct string) bool {
	ct, _, _ = strings.Cut(ct, ";")
	return strings.EqualFold(strings.TrimSpace(ct), "text/event-stream")
}

func (s *stream) normalize(r string) string {
	switch r {
	case "stop":
		if s.hadCalls {
			return llm.FinishToolCalls
		}
		return llm.FinishStop
	case "tool_calls", "function_call":
		return llm.FinishToolCalls
	case "length":
		return llm.FinishLength
	default: // "error", "content_filter", unknown
		return llm.FinishError
	}
}

// toInput returns args as the tool input. Empty becomes {}; text that is not valid
// JSON is kept as a JSON string so Message stays serializable; the bool reports
// malformed arguments and the agent does not run the call.
func toInput(args string) (json.RawMessage, bool) {
	if strings.TrimSpace(args) == "" {
		return json.RawMessage("{}"), false
	}
	if json.Valid([]byte(args)) {
		return json.RawMessage(args), false
	}
	b, _ := json.Marshal(args)
	return b, true
}

func newCallID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "call_" + hex.EncodeToString(b[:])
}

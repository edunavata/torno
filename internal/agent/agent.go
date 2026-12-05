// Package agent runs the turn loop: call the model, run its tools, repeat, and
// report everything as events.
package agent

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/edunavata/torno/internal/checkpoint"
	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/llm/backoff"
	"github.com/edunavata/torno/internal/llm/catalog"
	"github.com/edunavata/torno/internal/tool"
)

// DefaultMaxTurns is used when Config.MaxTurns is 0.
const DefaultMaxTurns = 50

// cancelGrace is how long a send waits for the consumer after ctx is cancelled.
const cancelGrace = 500 * time.Millisecond

// maxMalformed consecutive malformed tool calls abort the Run.
const maxMalformed = 3

// ErrBusy is returned by Run while another Run is in progress.
var ErrBusy = errors.New("agent: run already in progress")

var errTooManyMalformed = errors.New("agent: too many consecutive malformed tool calls")

// RecordMessage is the record type under which the Agent stores each message.
// It must equal session.TypeMessage.
const RecordMessage = "message"

// Recorder persists complete messages (v is an llm.Message) and returns the ID
// of the stored record. A session satisfies it.
type Recorder interface {
	Append(typ string, v any) (id string, err error)
}

// Checkpointer marks the start of a user turn. A session's file backups satisfy it.
type Checkpointer interface {
	Begin(id string) error
}

// Config wires an Agent. Before and After are optional hooks around every tool
// call (permissions plug in here); nil allows everything.
type Config struct {
	Provider   llm.Provider
	Tools      *tool.Registry
	Model      ModelRef   // primary model
	Fallbacks  []ModelRef // tried in order when the current model fails; free to paid only with AllowPaidFallback
	System     string
	SessionID  string // sent to the provider for prompt caching
	MaxRetries int    // retries per model call on transient errors and rate limits
	MaxTurns   int    // model calls per Run; 0 means DefaultMaxTurns

	// AllowPaidFallback lets a free model fall back to a paid one priced at or
	// below MaxFallbackCompletionPrice.
	AllowPaidFallback bool

	History     []llm.Message // conversation to resume; every tool call must have a result
	Recorder    Recorder      // optional: persists every complete message
	Checkpoints Checkpointer  // optional: Begin is called with the ID of each user message

	Before func(ctx context.Context, call llm.ToolCall) (Decision, error)
	After  func(ctx context.Context, call llm.ToolCall, res tool.Result)
}

// ModelRef is a model of the fallback chain with its catalog data.
type ModelRef struct {
	ID     string
	Info   catalog.Model
	Effort string // reasoning effort sent with requests to this model; "" is the provider default
}

// Agent keeps the conversation in memory across Run calls.
type Agent struct {
	cfg      Config
	exec     executor
	history  []llm.Message
	chain    []ModelRef // Config.Model then Config.Fallbacks
	cur      int        // index in chain; sticky: once switched, the Agent stays
	recErr   error      // first Recorder failure; recording stops and later Runs fail
	busy     atomic.Bool
	backoff  func(attempt int) time.Duration
	poolWait time.Duration
}

// New returns an Agent for cfg.
func New(cfg Config) *Agent {
	if cfg.MaxTurns == 0 {
		cfg.MaxTurns = DefaultMaxTurns
	}
	return &Agent{
		cfg:      cfg,
		history:  append([]llm.Message(nil), cfg.History...),
		exec:     executor{tools: cfg.Tools, before: cfg.Before, after: cfg.After},
		backoff:  backoff.Delay,
		poolWait: poolRetryWait,
		chain:    append([]ModelRef{cfg.Model}, cfg.Fallbacks...),
	}
}

// Run sends input to the model and drives the loop until the model stops.
// TurnEnd is the last event before the channel closes. Read until it closes, or
// cancel ctx to abort: history stays valid (every tool call has a result), but
// events emitted after cancellation may be dropped if nobody is reading.
func (a *Agent) Run(ctx context.Context, input string) (<-chan Event, error) {
	if !a.busy.CompareAndSwap(false, true) {
		return nil, ErrBusy
	}
	ch := make(chan Event)
	go func() {
		defer close(ch)
		defer a.busy.Store(false)
		abandoned := false
		a.loop(ctx, input, func(e Event) {
			if abandoned {
				return
			}
			select {
			case ch <- e:
				return
			case <-ctx.Done():
			}
			// Cancelled: a reading consumer still gets the closing events, a
			// consumer that left must not block us, so give up after a grace period.
			select {
			case ch <- e:
			case <-time.After(cancelGrace):
				abandoned = true
			}
		})
	}()
	return ch, nil
}

func (a *Agent) loop(ctx context.Context, input string, emit func(Event)) {
	var total llm.Usage
	end := func(reason string) {
		// A turn cut short must not leave the user message unanswered: the next
		// user message would follow it directly.
		if (reason == ReasonCancelled || reason == ReasonError) && len(a.history) > 0 && a.history[len(a.history)-1].Role == llm.RoleUser {
			_, _ = a.add(llm.Message{Role: llm.RoleAssistant, Content: llm.InterruptedText})
		}
		emit(TurnEnd{Usage: total, Reason: reason})
	}
	cp, err := a.add(llm.Message{Role: llm.RoleUser, Content: input})
	if err == nil && a.cfg.Checkpoints != nil && cp != "" {
		if err = a.cfg.Checkpoints.Begin(cp); err != nil {
			err = fmt.Errorf("begin checkpoint: %w", err)
		}
	}
	if err != nil {
		emit(TurnStart{})
		emit(Error{err})
		end(ReasonError)
		return
	}
	emit(TurnStart{Checkpoint: cp})
	if cp != "" {
		ctx = checkpoint.WithID(ctx, cp)
	}
	malformed := 0
	for range a.cfg.MaxTurns {
		resp, err := a.call(ctx, emit)
		addUsage(&total, resp.usage)
		if err != nil {
			if ctx.Err() != nil {
				end(ReasonCancelled)
				return
			}
			emit(Error{err})
			end(ReasonError)
			return
		}
		emit(UsageUpdate{resp.usage})
		if _, err := a.add(resp.msg); err != nil {
			emit(Error{err})
			a.fill(resp.msg.ToolCalls, "not run: session write failed", nil)
			end(ReasonError)
			return
		}
		if len(resp.msg.ToolCalls) == 0 {
			if resp.finish == "" {
				resp.finish = llm.FinishStop
			}
			end(resp.finish)
			return
		}
		if reason := a.runTools(ctx, resp.msg.ToolCalls, &malformed, emit); reason != "" {
			end(reason)
			return
		}
	}
	end(ReasonMaxTurns)
}

// runTools gives every call a result, in order. It returns a TurnEnd reason
// when the Run must stop, or "" to continue.
func (a *Agent) runTools(ctx context.Context, calls []llm.ToolCall, malformed *int, emit func(Event)) string {
	for i, c := range calls {
		if ctx.Err() != nil {
			a.fill(calls[i:], "cancelled by user", emit)
			return ReasonCancelled
		}
		emit(ToolCallStart{c})
		res, bad := a.exec.run(ctx, c, emit)
		// An error result already says why it failed, usually the cancellation itself.
		if ctx.Err() != nil && !res.IsError {
			res.Content += "\n(run cancelled afterwards)"
		}
		if err := a.addResult(c, res, emit); err != nil {
			a.fill(calls[i+1:], "not run: session write failed", emit)
			emit(Error{err})
			return ReasonError
		}
		if bad {
			*malformed++
		} else {
			*malformed = 0
		}
		if *malformed >= maxMalformed {
			a.fill(calls[i+1:], "skipped: too many malformed tool calls", emit)
			emit(Error{errTooManyMalformed})
			return ReasonError
		}
	}
	if ctx.Err() != nil {
		return ReasonCancelled
	}
	return ""
}

// fill gives every call an error result. Persistence errors are ignored: the
// caller is already stopping the Run. A nil emit sends no events.
func (a *Agent) fill(calls []llm.ToolCall, msg string, emit func(Event)) {
	for _, c := range calls {
		_ = a.addResult(c, errResult("%s", msg), emit)
	}
}

func (a *Agent) addResult(c llm.ToolCall, res tool.Result, emit func(Event)) error {
	_, err := a.add(llm.Message{Role: llm.RoleTool, ToolCallID: c.ID, Content: res.Content, IsError: res.IsError})
	if emit != nil {
		emit(ToolResult{Call: c, Result: res})
	}
	return err
}

// add appends a complete message to the history and records it. The message
// stays in memory even if recording fails, so the history remains valid; after
// the first failure nothing more is recorded and add keeps returning that error.
func (a *Agent) add(m llm.Message) (id string, err error) {
	a.history = append(a.history, m)
	if a.cfg.Recorder == nil {
		return "", nil
	}
	if a.recErr != nil {
		return "", a.recErr
	}
	if id, err = a.cfg.Recorder.Append(RecordMessage, m); err != nil {
		a.recErr = fmt.Errorf("record message: %w", err)
		return "", a.recErr
	}
	return id, nil
}

func addUsage(t *llm.Usage, u llm.Usage) {
	t.InputTokens += u.InputTokens
	t.OutputTokens += u.OutputTokens
	t.CachedTokens += u.CachedTokens
	t.CacheWriteTokens += u.CacheWriteTokens
	t.ReasoningTokens += u.ReasoningTokens
	t.CostUSD += u.CostUSD
}

func (a *Agent) model() ModelRef { return a.chain[a.cur] }

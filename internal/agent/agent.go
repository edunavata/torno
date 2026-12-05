// Package agent runs the turn loop: call the model, run its tools, repeat, and
// report everything as events.
package agent

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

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

// Config wires an Agent. Before and After are optional hooks around every tool
// call (permissions plug in here); nil allows everything.
type Config struct {
	Provider   llm.Provider
	Tools      *tool.Registry
	Model      ModelRef   // primary model
	Fallbacks  []ModelRef // tried in order when the current model fails; never free to paid
	System     string
	SessionID  string // sent to the provider for prompt caching
	MaxRetries int    // retries per model call on transient errors and rate limits
	MaxTurns   int    // model calls per Run; 0 means DefaultMaxTurns

	Before func(ctx context.Context, call llm.ToolCall) (Decision, error)
	After  func(ctx context.Context, call llm.ToolCall, res tool.Result)
}

// ModelRef is a model of the fallback chain with its catalog data.
type ModelRef struct {
	ID   string
	Info catalog.Model
}

// Agent keeps the conversation in memory across Run calls.
type Agent struct {
	cfg      Config
	exec     executor
	history  []llm.Message
	chain    []ModelRef // Config.Model then Config.Fallbacks
	cur      int        // index in chain; sticky: once switched, the Agent stays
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
	emit(TurnStart{})
	a.history = append(a.history, llm.Message{Role: llm.RoleUser, Content: input})
	var total llm.Usage
	end := func(reason string) { emit(TurnEnd{Usage: total, Reason: reason}) }
	malformed := 0
	for range a.cfg.MaxTurns {
		resp, err := a.call(ctx, emit)
		if err != nil {
			if ctx.Err() != nil {
				end(ReasonCancelled)
				return
			}
			emit(Error{err})
			end(ReasonError)
			return
		}
		if resp.usage.CostUSD == 0 {
			resp.usage.CostUSD = a.model().Info.Cost(resp.usage)
		}
		addUsage(&total, resp.usage)
		emit(UsageUpdate{resp.usage})
		a.history = append(a.history, resp.msg)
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
		res := a.exec.run(ctx, c, emit)
		if ctx.Err() != nil {
			res = errResult("cancelled by user")
		}
		a.addResult(c, res, emit)
		if c.Malformed {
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

func (a *Agent) fill(calls []llm.ToolCall, msg string, emit func(Event)) {
	for _, c := range calls {
		a.addResult(c, errResult("%s", msg), emit)
	}
}

func (a *Agent) addResult(c llm.ToolCall, res tool.Result, emit func(Event)) {
	a.history = append(a.history, llm.Message{Role: llm.RoleTool, ToolCallID: c.ID, Content: res.Content})
	emit(ToolResult{Call: c, Result: res})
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

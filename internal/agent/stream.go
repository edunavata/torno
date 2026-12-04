package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/edunavata/torno/internal/llm"
)

type response struct {
	msg    llm.Message
	usage  llm.Usage
	finish string
}

// call runs one model call. A retryable mid-stream failure discards the partial
// response and repeats the whole call, up to MaxRetries times.
func (a *Agent) call(ctx context.Context, emit func(Event)) (response, error) {
	req := llm.Request{
		Model:     a.cfg.Model,
		System:    a.cfg.System,
		SessionID: a.cfg.SessionID,
		Messages:  append([]llm.Message(nil), a.history...),
		Tools:     a.cfg.Tools.Specs(),
		OnRetry: func(attempt int, wait time.Duration, err error) {
			emit(Retry{Attempt: attempt, Wait: wait, Err: err})
		},
	}
	for try := 1; ; try++ {
		resp, err := a.consume(ctx, req, emit)
		if err == nil || ctx.Err() != nil {
			return resp, err
		}
		var se *llm.StreamError
		if !errors.As(err, &se) || !se.Retryable || try > a.cfg.MaxRetries {
			return resp, err
		}
		wait := a.backoff(try - 1)
		emit(Retry{Attempt: try, Wait: wait, Err: err, Discarded: true})
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return resp, ctx.Err()
		}
	}
}

// consume reads one stream to the end, emitting deltas as they arrive.
func (a *Agent) consume(ctx context.Context, req llm.Request, emit func(Event)) (response, error) {
	var r response
	r.msg.Role = llm.RoleAssistant
	s, err := a.cfg.Provider.Stream(ctx, req)
	if err != nil {
		return r, err
	}
	defer s.Close()
	var details []json.RawMessage
	for {
		c, err := s.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return r, err
		}
		if c.Text != "" {
			r.msg.Content += c.Text
			emit(TextDelta{c.Text})
		}
		if c.Reasoning != "" {
			r.msg.Reasoning += c.Reasoning
			emit(ReasoningDelta{c.Reasoning})
		}
		if c.ToolCall != nil {
			r.msg.ToolCalls = append(r.msg.ToolCalls, *c.ToolCall)
		}
		if c.Usage != nil {
			r.usage = *c.Usage
		}
		if c.FinishReason != "" {
			r.finish = c.FinishReason
		}
		if len(c.ProviderData) > 0 {
			var arr []json.RawMessage
			if json.Unmarshal(c.ProviderData, &arr) != nil {
				arr = []json.RawMessage{c.ProviderData}
			}
			details = append(details, arr...)
		}
	}
	if len(details) > 0 {
		// Marshaling raw messages that came from valid JSON cannot fail.
		r.msg.ProviderData, _ = json.Marshal(details)
	}
	return r, nil
}

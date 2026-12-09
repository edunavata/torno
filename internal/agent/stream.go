package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/edunavata/torno/internal/compact"
	"github.com/edunavata/torno/internal/llm"
)

type response struct {
	msg    llm.Message
	usage  llm.Usage // billing: every attempt of the call adds up here
	last   llm.Usage // the attempt that produced msg: the size of the request it answered
	finish string
}

// warnCostUnknown says once per Run that --max-cost cannot be enforced: the
// answered call cost 0 although the model is not free (the provider reported no
// cost and the catalog has no prices for it).
func (a *Agent) warnCostUnknown(m ModelRef, cost float64) {
	if a.cfg.MaxCostUSD <= 0 || a.cfg.Warn == nil || a.costWarned || cost != 0 || m.Info.Free {
		return
	}
	a.costWarned = true
	a.cfg.Warn(fmt.Sprintf("cost of %s is unknown; --max-cost cannot be enforced", m.ID))
}

// call runs one model call. Failures go through decide: the same call is
// repeated in full (partial output discarded), or repeated on the next model.
// A context-length rejection is not a failure of the model but of the request:
// compact, the loop's own compaction, replaces the history and the same call
// goes out again, at most once per Run. The usage returned, also with an error,
// adds up every attempt: a discarded one was billed too. last is only the
// attempt that produced msg, so it is the prompt size of the request that was
// actually answered. counts, when not nil, records the metrics of the call: the
// time each attempt waited on the model, the retries and the fallback model.
func (a *Agent) call(ctx context.Context, emit func(Event), compact func(context.Context) (bool, error), counts *runCounts) (resp response, err error) {
	var spent llm.Usage
	defer func() { resp.usage = spent }()
	for attempt := 0; ; {
		cur := a.model()
		started := time.Now()
		resp, err = a.consume(ctx, a.request(cur), emit)
		if counts != nil {
			counts.modelWait(time.Since(started))
		}
		if resp.usage.CostUSD == 0 {
			resp.usage.CostUSD = cur.Info.Cost(resp.usage)
		}
		resp.last = resp.usage
		addUsage(&spent, resp.usage)
		if err == nil {
			a.warnCostUnknown(cur, resp.usage.CostUSD)
			resp.msg.Model = cur.ID
			return resp, nil
		}
		if ctx.Err() != nil {
			return resp, err
		}
		var se *llm.StreamError
		discarded := errors.As(err, &se) // the failure came after the response started
		d := a.decide(err, attempt)
		switch d.action {
		case actRetry:
			attempt++
			if counts != nil {
				counts.retries++
			}
			emit(Retry{Attempt: attempt, Wait: d.wait, Err: err, Discarded: discarded})
			select {
			case <-time.After(d.wait):
			case <-ctx.Done():
				return resp, ctx.Err()
			}
		case actFallback:
			a.cur++
			attempt = 0
			to := a.model()
			if counts != nil {
				counts.fallback = to.ID
			}
			emit(ModelFallback{
				From: cur.ID, To: to.ID,
				FromPrice: cur.Info.CompletionPrice * 1e6, ToPrice: to.Info.CompletionPrice * 1e6,
				Reason: err, Discarded: discarded,
			})
		case actCompact:
			// One forced compaction per Run, used up as soon as it is acted on.
			a.overflowed = true
			// The compaction and the summary it pays for belong to the loop;
			// the summary's usage is billed to the Run there, not to this call.
			ok, cerr := compact(ctx)
			if cerr != nil {
				return resp, cerr
			}
			if !ok {
				// Nothing left to compact, or the summarization failed: the
				// request that was just rejected cannot go out again.
				return resp, d.err
			}
			// The history the failed attempt was sent with is gone, so nothing
			// it produced can be kept, whether or not it emitted anything.
			attempt++
			if counts != nil {
				counts.retries++
			}
			emit(Retry{Attempt: attempt, Err: err, Discarded: true})
		default:
			return resp, d.err
		}
	}
}

// request builds the model call for model. Reasoning and ProviderData are only
// valid for the model that produced them, so they are dropped for any other.
func (a *Agent) request(ref ModelRef) llm.Request {
	model := ref.ID
	msgs := append([]llm.Message(nil), a.history...)
	// The workspace note opens the first user message of the session. The
	// working directory is per-session data, so it cannot live in the system
	// prompt the provider caches, and the session file keeps the conversation
	// as the user wrote it. A history whose opening message was compacted into
	// a summary has no first user message left to carry the note.
	if note := a.cfg.WorkspaceNote; note != "" && len(msgs) > 0 && msgs[0].Role == llm.RoleUser &&
		!strings.HasPrefix(msgs[0].Content, compact.SummaryPrefix) {
		msgs[0].Content = note + "\n\n" + msgs[0].Content
	}
	for i, m := range msgs {
		if m.Role == llm.RoleAssistant && m.Model != "" && m.Model != model {
			msgs[i].Reasoning, msgs[i].ProviderData = "", nil
		}
	}
	return llm.Request{
		Model:     model,
		Reasoning: ref.Effort,
		System:    a.cfg.System,
		Messages:  msgs,
		Tools:     a.cfg.Tools.Specs(),
		SessionID: a.cfg.SessionID,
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

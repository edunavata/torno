// Package agent runs the turn loop: call the model, run its tools, repeat, and
// report everything as events.
package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/edunavata/torno/internal/compact"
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

// maxTruncatedTurns is how many consecutive turns cut off at the output token
// limit the loop retries before ending the Run as truncated: the first one is
// recoverable, a model that always overflows must not burn the budget. A turn
// that is not truncated resets the count.
const maxTruncatedTurns = 2

// truncatedNote is the message the model gets after a turn hit the output token
// limit. The cut turn was not executed, so the model must send the work again in
// smaller pieces instead of repeating the same oversized response.
const truncatedNote = "Your last response was cut off at the output token limit, so it was not executed. " +
	"Write large files in smaller pieces: write the first part, then add the rest with edit; keep each response short."

// MaxLoopStreak is how many identical consecutive tool failures end the Run:
// the same tool, with the same arguments, returning the same error.
const MaxLoopStreak = 3

// MaxDeniedStreak is how many consecutive permission denials end the Run. A
// denied call cannot make progress, and a model that is stuck tends to vary the
// command (go test -v, go test ./x) instead of repeating it, so the
// identical-call detector above never fires and the run would spend its
// remaining turns.
const MaxDeniedStreak = 5

// loopTracker spots a model stuck on one tool call: it remembers the signature
// of the last failure and counts how many times it has repeated. It lives for
// one Run. Malformed calls never reach it; they have their own detector.
type loopTracker struct {
	sig    string // name, arguments and output of the last failure; "" after a success
	streak int    // consecutive failures with that signature
}

// observe records one tool result and reports whether it is the MaxLoopStreak
// identical failure in a row. A success clears the streak; a different failure
// starts a new one.
func (l *loopTracker) observe(call llm.ToolCall, res tool.Result) bool {
	if !res.IsError {
		l.sig, l.streak = "", 0
		return false
	}
	sig := call.Name + "\x00" + string(call.Input) + "\x00" + res.Content
	if sig != l.sig {
		l.sig, l.streak = sig, 1
		return false
	}
	l.streak++
	return l.streak >= MaxLoopStreak
}

// deniedTracker counts consecutive tool calls the permission engine refused,
// whatever the tool and the arguments. Any call that ran, whether it succeeded
// or failed on its own, resets the streak, and so does a malformed call, which
// never reaches the permission engine. It lives for one Run.
type deniedTracker struct {
	streak int
}

// observe records whether one tool call was denied and reports whether the
// streak reached MaxDeniedStreak.
func (d *deniedTracker) observe(denied bool) bool {
	if !denied {
		d.streak = 0
		return false
	}
	d.streak++
	return d.streak >= MaxDeniedStreak
}

// minBudgetTurns is the smallest turn limit that earns a budget note: below it
// the model cannot act on the warning anyway.
const minBudgetTurns = 5

// budgetNote is the one line appended to a tool result when a Run comes close
// to its turn or cost limit. It lives for one Run and is sent at most once: the
// line waits for the next tool result after the threshold was crossed, so a Run
// that makes no further tool call sends nothing.
type budgetNote struct {
	line string // the line waiting for the next tool result; "" when none
	sent bool   // the line was already appended to a tool result
}

// arm stores line for the next tool result unless the note is already waiting
// or was already sent.
func (b *budgetNote) arm(line string) {
	if !b.sent && b.line == "" {
		b.line = line
	}
}

// take returns the line to append to the tool result that is being built and
// consumes it. Every later tool result gets "".
func (b *budgetNote) take() string {
	line := b.line
	b.line, b.sent = "", b.sent || line != ""
	return line
}

// budgetClose reports whether a Run reached 80% of a limit: the turns used
// reach ceil(0.8*MaxTurns), only when the turn limit is at least
// minBudgetTurns, or the cost spent reaches 80% of MaxCostUSD.
func (a *Agent) budgetClose(turns int, cost float64) bool {
	if a.cfg.MaxTurns >= minBudgetTurns && turns >= (4*a.cfg.MaxTurns+4)/5 {
		return true
	}
	return a.cfg.MaxCostUSD > 0 && cost >= 0.8*a.cfg.MaxCostUSD
}

// budgetLine is the note appended to the next tool result: what is left of the
// limits that are set, and what to do with it. It is only called when
// budgetClose reported a limit.
func (a *Agent) budgetLine(turns int, cost float64) string {
	var left string
	if a.cfg.MaxTurns >= minBudgetTurns {
		left = fmt.Sprintf("%d turns left of %d turns", a.cfg.MaxTurns-turns, a.cfg.MaxTurns)
	}
	if a.cfg.MaxCostUSD > 0 {
		money := fmt.Sprintf("%s left of %s", usd(a.cfg.MaxCostUSD-cost), usd(a.cfg.MaxCostUSD))
		if left == "" {
			left = money
		} else {
			left += " and " + money
		}
	}
	return "[budget: " + left + "; finish now: leave the work in a verifiable state (build and tests passing) and write your final summary]"
}

// usd formats a dollar amount with two decimals, or four when two would round
// it away (below one cent).
func usd(v float64) string {
	if v < 0.01 {
		return fmt.Sprintf("$%.4f", v)
	}
	return fmt.Sprintf("$%.2f", v)
}

// ErrBusy is returned by Run while another Run is in progress.
var ErrBusy = errors.New("agent: run already in progress")

var errTooManyMalformed = errors.New("agent: too many consecutive malformed tool calls")

// RecordMessage is the record type under which the Agent stores each message.
// It must equal session.TypeMessage.
const RecordMessage = "message"

// RecordCompaction is the record type under which the Agent stores a compaction.
// It must equal session.TypeCompaction.
const RecordCompaction = "compaction"

// RecordUsage is the record type under which the Agent stores the usage of one
// model call. It must equal session.TypeUsage.
const RecordUsage = "usage"

// RecordEnd is the record type under which the Agent stores why a Run stopped.
// It must equal session.TypeEnd.
const RecordEnd = "end"

// Recorder persists complete messages (v is an llm.Message) and returns the ID
// of the stored record. A session satisfies it.
type Recorder interface {
	Append(typ string, v any) (id string, err error)
}

// compactionRecord is the data of a RecordCompaction record. The Agent does not
// import session, so the same JSON is built here; it must stay equal to
// session.Compaction.
type compactionRecord struct {
	Summary   string `json:"summary"`
	KeepsFrom string `json:"keeps_from"`
}

// usageRecord is the data of a RecordUsage record. The Agent does not import
// session, so the same JSON is built here; it must stay equal to session.Usage.
type usageRecord struct {
	Turn         int     `json:"turn"`
	Model        string  `json:"model"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CachedTokens int     `json:"cached_tokens"`
	CostUSD      float64 `json:"cost_usd"`
}

// endRecord is the data of a RecordEnd record. The Agent does not import
// session, so the same JSON is built here; it must stay equal to session.End.
// The usage totals cover the whole Run, summarization calls included.
// ToolErrors counts every tool result that reported a failure; a denied call is
// one of them, and Denials counts that subset.
type endRecord struct {
	Reason       string  `json:"reason"`
	Turns        int     `json:"turns"`
	Model        string  `json:"model"`
	CostUSD      float64 `json:"cost_usd"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CachedTokens int     `json:"cached_tokens"`
	Denials      int     `json:"denials"`
	ToolErrors   int     `json:"tool_errors"`
	Compactions  int     `json:"compactions"`
}

// Config wires an Agent. Before and After are hooks around every tool call
// (permissions plug in here). Before is required: New fails without it, unless
// AllowAllTools opts out; After is optional.
type Config struct {
	Provider  llm.Provider
	Tools     *tool.Registry
	Model     ModelRef   // primary model
	Fallbacks []ModelRef // tried in order when the current model fails; free to paid only with AllowPaidFallback
	System    string
	SessionID string // sent to the provider for prompt caching
	// WorkspaceNote opens the first user message of the session; build it with
	// WorkspaceNote. It is per-session data, so it must not go into System,
	// which the provider caches.
	WorkspaceNote string
	MaxRetries    int // retries per model call on transient errors and rate limits
	MaxTurns      int // model calls per Run; 0 means DefaultMaxTurns

	// MaxCostUSD is the dollar budget of a Run; 0 means unlimited. It is checked
	// only before each model call, so tool calls always get their results and
	// the last model call may overrun the budget.
	MaxCostUSD float64

	// AllowPaidFallback lets a free model fall back to a paid one priced at or
	// below MaxFallbackCompletionPrice.
	AllowPaidFallback bool

	// CompactThreshold is the fraction of the model's context window at which
	// the history is summarized. 0 means compact.DefaultThreshold; a negative
	// value disables compaction.
	CompactThreshold float64

	History    []llm.Message // conversation to resume; every tool call must have a result
	HistoryIDs []string      // line ID of each History message; missing or short is padded with ""
	Recorder   Recorder      // optional: persists every complete message

	Before func(ctx context.Context, call llm.ToolCall) (Decision, error)
	After  func(ctx context.Context, call llm.ToolCall, res tool.Result)

	// Warn, when not nil, gets a one-line warning for the user (no prefix, no
	// newline): today only that --max-cost cannot be enforced because the cost of
	// the model is unknown.
	Warn func(msg string)

	// AllowAllTools runs every tool call with no permission check when Before
	// is nil. It exists for tests; a nil Before without it is an error in New.
	AllowAllTools bool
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
	ids      []string // record ID of each history message; "" when not recorded or synthetic
	tracker  compact.Tracker
	chain    []ModelRef // Config.Model then Config.Fallbacks
	cur      int        // index in chain; sticky: once switched, the Agent stays
	recErr   error      // first Recorder failure; recording stops and later Runs fail
	busy     atomic.Bool
	backoff  func(attempt int) time.Duration
	poolWait time.Duration
	// overflowed is set when a context-length rejection was answered with a
	// forced compaction: one per Run, reset by loop.
	overflowed bool
	// costWarned is set when the unknown-cost warning went out: one per Run,
	// reset by loop.
	costWarned bool
}

// New returns an Agent for cfg. HistoryIDs, when given, must not be longer than
// History: a slice that names more lines than there are messages is a caller
// bug and an error. A nil Before is an error too, unless AllowAllTools is set.
func New(cfg Config) (*Agent, error) {
	if cfg.Before == nil && !cfg.AllowAllTools {
		return nil, errors.New("agent: Config.Before is nil; set a permission hook (or AllowAllTools in tests)")
	}
	if len(cfg.HistoryIDs) > len(cfg.History) {
		return nil, fmt.Errorf("agent: %d history ids for %d messages", len(cfg.HistoryIDs), len(cfg.History))
	}
	if cfg.MaxTurns == 0 {
		cfg.MaxTurns = DefaultMaxTurns
	}
	return &Agent{
		cfg:      cfg,
		history:  append([]llm.Message(nil), cfg.History...),
		ids:      seedIDs(cfg.History, cfg.HistoryIDs),
		exec:     executor{tools: cfg.Tools, before: cfg.Before, after: cfg.After},
		backoff:  backoff.Delay,
		poolWait: poolRetryWait,
		chain:    append([]ModelRef{cfg.Model}, cfg.Fallbacks...),
	}, nil
}

// seedIDs aligns the resumed line IDs with the resumed history: a message the
// session did not record, or a caller that sent no IDs, gets "".
func seedIDs(msgs []llm.Message, ids []string) []string {
	out := make([]string, len(msgs))
	copy(out, ids)
	return out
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
	turns := 0
	var counts runCounts
	end := func(reason string) {
		// A turn cut short must not leave the user message unanswered: the next
		// user message would follow it directly.
		if (reason == ReasonCancelled || reason == ReasonError) && len(a.history) > 0 && a.history[len(a.history)-1].Role == llm.RoleUser {
			_, _ = a.add(llm.Message{Role: llm.RoleAssistant, Content: llm.InterruptedText})
		}
		a.recordEnd(endRecord{
			Reason: reason, Turns: turns,
			Model:   a.model().ID,
			CostUSD: total.CostUSD, InputTokens: total.InputTokens,
			OutputTokens: total.OutputTokens, CachedTokens: total.CachedTokens,
			Denials: counts.denials, ToolErrors: counts.toolErrors,
			Compactions: counts.compactions,
		})
		emit(TurnEnd{Usage: total, Reason: reason, Metrics: counts.report()})
	}
	_, err := a.add(llm.Message{Role: llm.RoleUser, Content: input})
	if err != nil {
		emit(TurnStart{})
		emit(Error{err})
		end(ReasonError)
		return
	}
	emit(TurnStart{})
	malformed := 0
	truncations := 0
	var loop loopTracker
	var denied deniedTracker
	var note budgetNote
	compactFailed := false
	a.overflowed = false
	a.costWarned = false
	for turn := 1; turn <= a.cfg.MaxTurns; turn++ {
		turns = turn
		if a.cfg.MaxCostUSD > 0 && total.CostUSD >= a.cfg.MaxCostUSD {
			end(ReasonMaxCost)
			return
		}
		// forcedCompact is what call runs when the provider rejects a request the
		// estimate thought would fit: the same path as the threshold compaction,
		// with the threshold ignored. It lives here because compaction happens in
		// the loop and nowhere else.
		forcedCompact := func(ctx context.Context) (bool, error) {
			ok, err := a.maybeCompact(ctx, turn, &total, emit, &compactFailed, true)
			if ok {
				counts.compactions++
			}
			return ok, err
		}
		// Compaction happens here and nowhere else: never mid-stream, never
		// between a tool call and its results, and never as a turn of its own.
		if ok, err := a.maybeCompact(ctx, turn, &total, emit, &compactFailed, false); err != nil {
			// A cancelled summarization ends the Run like a cancelled model
			// call: no Error event, no turn of its own.
			if ctx.Err() != nil {
				end(ReasonCancelled)
				return
			}
			emit(Error{err})
			end(ReasonError)
			return
		} else if ok {
			counts.compactions++
		}
		resp, err := a.call(ctx, emit, forcedCompact, &counts)
		addUsage(&total, resp.usage)
		a.recordUsage(turn, modelOf(resp, a.model()), resp.usage)
		if err != nil {
			if ctx.Err() != nil {
				end(ReasonCancelled)
				return
			}
			emit(Error{err})
			end(ReasonError)
			return
		}
		// The estimate is anchored on the request that was just answered: the
		// whole history, before the response is appended to it. resp.last is
		// that one attempt, not the sum of the retries the call may have paid for.
		a.tracker.Observe(resp.last, a.history)
		emit(UsageUpdate{resp.usage})
		// A turn cut off at the output token limit is recoverable: the partial
		// text stays in the history, a call whose arguments did not finish is
		// dropped before the message is persisted (never run, no result owed),
		// and the model is asked to send the work again in smaller pieces.
		truncated := resp.finish == llm.FinishLength
		dropped := 0
		if truncated {
			before := len(resp.msg.ToolCalls)
			resp.msg.ToolCalls = completeCalls(resp.msg.ToolCalls)
			dropped = before - len(resp.msg.ToolCalls)
		} else {
			truncations = 0
		}
		if _, err := a.add(resp.msg); err != nil {
			emit(Error{err})
			a.fill(resp.msg.ToolCalls, "not run: session write failed", nil)
			end(ReasonError)
			return
		}
		if !truncated && len(resp.msg.ToolCalls) == 0 {
			if resp.finish == "" {
				resp.finish = llm.FinishStop
			}
			end(resp.finish)
			return
		}
		// The budget note is armed once per Run, when the turn just used or the
		// cost just paid reach 80% of a limit: the next tool result carries it,
		// and no message of its own does. A Run that ends here sends nothing.
		if a.budgetClose(turn, total.CostUSD) {
			note.arm(a.budgetLine(turn, total.CostUSD))
		}
		if reason := a.runTools(ctx, resp.msg.ToolCalls, &malformed, &loop, &denied, &note, &counts, emit); reason != "" {
			end(reason)
			return
		}
		if truncated {
			// Complete calls of the turn ran; the rest of the work is the model's
			// to send again. The second consecutive truncation is fatal: the Run
			// ends as it did before this recovery existed.
			truncations++
			if truncations >= maxTruncatedTurns {
				end(llm.FinishLength)
				return
			}
			emit(Truncated{Dropped: dropped})
			if _, err := a.add(llm.Message{Role: llm.RoleUser, Content: truncatedNote}); err != nil {
				emit(Error{err})
				end(ReasonError)
				return
			}
		}
	}
	end(ReasonMaxTurns)
}

// maybeCompact replaces the older part of the history with a model summary when
// the next request would come close to the current model's context window.
// force skips that measurement: the provider already rejected the request as too
// long. turn is the model call the summary is billed to: the summary is paid
// before that request goes out. It reports whether the history was replaced,
// which is what tells the caller of a rejected request to send it again.
//
// A failed summarization is logged and ignored: the Run continues with the
// history it already has, without an Error event and without ending the turn.
// failed remembers that failure, so the remaining turns of the Run do not pay
// for the same summarization again; a forced compaction after such a failure
// compacts nothing and the rejected call is not repeated. A cancelled context is
// returned as it is, and the caller ends the Run as it does for a cancelled
// model call. The other error returned is a Recorder failure, which takes the
// same path as any other recording failure and stops the Run.
func (a *Agent) maybeCompact(ctx context.Context, turn int, total *llm.Usage, emit func(Event), failed *bool, force bool) (bool, error) {
	// A negative threshold turns compaction off, forced or not: without it a
	// rejected request ends the Run.
	if *failed || a.cfg.CompactThreshold < 0 {
		return false, nil
	}
	threshold := a.cfg.CompactThreshold
	if threshold == 0 {
		threshold = compact.DefaultThreshold
	}
	ref := a.model()
	specs := a.cfg.Tools.Specs()
	tokens := a.tracker.Tokens(a.history, a.cfg.System, specs)
	if !force && !compact.ShouldCompact(tokens, ref.Info.ContextWindow, threshold) {
		return false, nil
	}
	older, recent := compact.Split(a.history, compact.KeepTokens)
	if older == nil {
		return false, nil
	}
	// Replace puts a synthetic assistant message between a summary and a user
	// message. When the cut would keep that bridge, it goes with the older part
	// instead: it carries no record ID, so a compaction line naming it as
	// keeps_from could not be replayed.
	cut := len(a.history) - len(recent)
	if cut+1 < len(a.history) && a.ids[cut] == "" &&
		recent[0].Role == llm.RoleAssistant && len(recent[0].ToolCalls) == 0 {
		cut++
		older, recent = a.history[:cut], a.history[cut:]
	}
	summary, usage, err := compact.Summarize(ctx, a.cfg.Provider, ref.ID, older)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		// The failed attempt was billed too, and the same history would fail
		// again: no retry for the rest of this Run.
		addUsage(total, usage)
		a.recordUsage(turn, ref.ID, usage)
		*failed = true
		slog.Warn("compaction failed", "model", ref.ID, "tokens", tokens, "err", err)
		return false, nil
	}
	// The summary call bills like any other, but it is not a turn: it must not
	// consume MaxTurns and the caller sees no UsageUpdate for it.
	addUsage(total, usage)
	a.recordUsage(turn, ref.ID, usage)

	keepsFrom := a.ids[cut] // the first message kept whole
	// The line is stored first: if the session refuses it, nothing in memory
	// may change, or a resume would rebuild a different history.
	if err := a.recordCompaction(summary, keepsFrom); err != nil {
		return false, err
	}
	a.history = compact.Replace(summary, recent)
	// Replace builds the summary message and, when recent opens with a user
	// message, an assistant message between them: both are synthetic, so their
	// ID is empty. Only the kept tail carries record IDs.
	ids := make([]string, len(a.history))
	copy(ids[len(a.history)-len(recent):], a.ids[cut:])
	a.ids = ids
	// The baseline described the history that was just replaced.
	a.tracker = compact.Tracker{}

	emit(Compacted{Before: tokens, After: compact.Estimate(a.history, a.cfg.System, specs)})
	return true, nil
}

// recordCompaction persists a compaction line. Without a Recorder there is
// nothing to persist; without an ID for the first kept message the line could
// not be replayed, so it is skipped with a warning.
func (a *Agent) recordCompaction(summary, keepsFrom string) error {
	if a.cfg.Recorder == nil {
		return nil
	}
	if keepsFrom == "" {
		slog.Warn("not recording compaction: the first kept message has no record ID")
		return nil
	}
	if _, err := a.cfg.Recorder.Append(RecordCompaction, compactionRecord{Summary: summary, KeepsFrom: keepsFrom}); err != nil {
		a.recErr = fmt.Errorf("record compaction: %w", err)
		return a.recErr
	}
	return nil
}

// runTools gives every call a result, in order. It returns a TurnEnd reason
// when the Run must stop, or "" to continue. It tallies the results in counts,
// and note, when armed, is appended to the first tool result it builds.
func (a *Agent) runTools(ctx context.Context, calls []llm.ToolCall, malformed *int, loop *loopTracker, denied *deniedTracker, note *budgetNote, counts *runCounts, emit func(Event)) string {
	for i, c := range calls {
		if ctx.Err() != nil {
			a.fill(calls[i:], "cancelled by user", emit)
			return ReasonCancelled
		}
		emit(ToolCallStart{c})
		started := time.Now()
		out := a.exec.run(ctx, c, emit)
		// Counted before the result is persisted: a call the executor gave a
		// result to is a call the metrics count, also when writing it fails.
		counts.tool(c.Name, time.Since(started), out.res.IsError)
		res := out.res
		// An error result already says why it failed, usually the cancellation itself.
		if ctx.Err() != nil && !res.IsError {
			res.Content += "\n(run cancelled afterwards)"
		}
		noteLine := note.take()
		if noteLine != "" {
			counts.budgetNote = true
		}
		if err := a.addResult(c, res, out.denied, noteLine, emit); err != nil {
			a.fill(calls[i+1:], "not run: session write failed", emit)
			emit(Error{err})
			return ReasonError
		}
		// A denied call is an error result too: it is counted once in
		// toolErrors and again in denials.
		if out.denied {
			counts.denials++
		}
		if out.malformed {
			// A malformed call is a failure too, but the malformed detector
			// below owns it: only well-formed calls can be a loop.
			*malformed++
		} else {
			*malformed = 0
			if loop.observe(c, res) {
				a.fill(calls[i+1:], "skipped: repeated failing tool call", emit)
				slog.Warn("tool call loop detected", "tool", c.Name, "failures", MaxLoopStreak)
				return ReasonLoopDetected
			}
		}
		if *malformed >= maxMalformed {
			a.fill(calls[i+1:], "skipped: too many malformed tool calls", emit)
			emit(Error{errTooManyMalformed})
			return ReasonError
		}
		// A denial that is the cancellation itself (nobody answered the request in
		// time) is not a permission decision: the Run ends as cancelled instead.
		if denied.observe(out.denied && ctx.Err() == nil) {
			a.fill(calls[i+1:], "skipped: too many permission denials", emit)
			slog.Warn("permission denied streak detected", "tool", c.Name, "denials", MaxDeniedStreak)
			return ReasonDeniedStreak
		}
	}
	if ctx.Err() != nil {
		return ReasonCancelled
	}
	return ""
}

// completeCalls returns the calls whose arguments are valid JSON. A turn cut off
// at the output token limit can carry a call the model never finished writing:
// its arguments are not JSON, so it must never run and no result is owed for it.
func completeCalls(calls []llm.ToolCall) []llm.ToolCall {
	var out []llm.ToolCall
	for _, c := range calls {
		if !c.Malformed {
			out = append(out, c)
		}
	}
	return out
}

// fill gives every call an error result. Persistence errors are ignored: the
// caller is already stopping the Run. A nil emit sends no events.
func (a *Agent) fill(calls []llm.ToolCall, msg string, emit func(Event)) {
	for _, c := range calls {
		_ = a.addResult(c, errResult("%s", msg), false, "", emit)
	}
}

// addResult appends the tool message for one call and records it. note, when
// not empty, is appended to the message as a line of its own: it is the budget
// note of the Run, and it belongs to what the model reads, not to the event.
// denied marks a call the permission engine refused, so a resumed or compacted
// history still knows that the failure was a decision, not a tool error.
func (a *Agent) addResult(c llm.ToolCall, res tool.Result, denied bool, note string, emit func(Event)) error {
	content := res.Content
	if note != "" {
		if content == "" {
			content = note
		} else {
			content += "\n" + note
		}
	}
	_, err := a.add(llm.Message{Role: llm.RoleTool, ToolCallID: c.ID, Content: content, IsError: res.IsError, Denied: denied})
	if emit != nil {
		emit(ToolResult{Call: c, Result: res, Denied: denied})
	}
	return err
}

// add appends a complete message to the history and records it. The message
// stays in memory even if recording fails, so the history remains valid; after
// the first failure nothing more is recorded and add keeps returning that error.
func (a *Agent) add(m llm.Message) (id string, err error) {
	a.history = append(a.history, m)
	a.ids = append(a.ids, "")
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
	a.ids[len(a.ids)-1] = id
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

// recordUsage persists what one model call was billed. It is best effort: a
// write failure is logged and the Run continues, because losing a usage line
// must not cost the conversation. A call that returned no usage at all is not
// recorded: nothing was billed and the line would only carry zeros.
func (a *Agent) recordUsage(turn int, model string, u llm.Usage) {
	if a.cfg.Recorder == nil || u == (llm.Usage{}) {
		return
	}
	v := usageRecord{
		Turn: turn, Model: model,
		InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
		CachedTokens: u.CachedTokens, CostUSD: u.CostUSD,
	}
	if _, err := a.cfg.Recorder.Append(RecordUsage, v); err != nil {
		slog.Warn("not recording usage", "turn", turn, "model", model, "err", err)
	}
}

// recordEnd persists what the Run did: why it stopped, after how many model
// calls, what it was billed and how many tool results failed. It is best
// effort, like recordUsage: a write failure is logged and the Run ends with the
// reason it already had.
func (a *Agent) recordEnd(v endRecord) {
	if a.cfg.Recorder == nil || a.recErr != nil {
		return
	}
	if _, err := a.cfg.Recorder.Append(RecordEnd, v); err != nil {
		slog.Warn("not recording end", "reason", v.Reason, "err", err)
	}
}

// modelOf returns the model to bill a call to: the one that produced the
// response, or the current one when the call failed before answering.
func modelOf(resp response, cur ModelRef) string {
	if resp.msg.Model != "" {
		return resp.msg.Model
	}
	return cur.ID
}

func (a *Agent) model() ModelRef { return a.chain[a.cur] }
